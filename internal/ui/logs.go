package ui

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/logs"
	"tsa/internal/nginx"
)

// The Logs screen: nginx's access and error logs merged into one list, newest first (scroll down to go back
// in time), two lines per entry, always filtered to one site, with source/status/text filters, live
// following and a detail view.

const logGap = 2 // spaces between the list's columns

var logSep = strings.Repeat(" ", logGap)

const (
	logPage   = 200   // entries fetched at a time; more load as you scroll down
	logAhead  = 20    // start fetching when the cursor is this close to the end of what's loaded
	logKeep   = 50000 // entries kept in memory while following
	logPollEv = 8     // ticks (250ms) between live polls
	nginxConf = "/etc/nginx/nginx.conf"
	siteNone  = "(no site)"     // access lines from before log_format recorded the host
	siteOther = "(other hosts)" // hosts that are neither a vhost's names nor under one of its domains
	siteIdle  = "0.0.0.0"       // nginx's catch-all default server: never the default pick
)

type lrow struct {
	logs.Entry
	id int
}

type logState struct {
	all  []lrow
	next int
	view []int // indexes into all that pass the filters
	cur  int   // position in view
	top  int
	vis  int // entries that fit on screen (set by the renderer)
	// curID follows the selected entry across reloads and filter changes
	curID int

	ready, busy bool
	err         error
	gen         int          // bumped when a different site is opened: answers for an older one are dropped
	more        bool         // older entries are still on disk
	paging      bool         // a page of older entries is being fetched
	tally       *logs.Tally  // all of the site\'s entries by kind, once counted
	genA        atomic.Int64 // gen, readable from other goroutines
	feedMu      sync.Mutex   // one request at a time reads the feed: see read
	keepAt      *logs.Entry  // the entry to return to after a reload
	stall       bool         // the last page added nothing visible: don't keep fetching until the reader moves again
	low         int          // ids for entries added at the old end count down from here
	hosts       []logs.Seen  // sites and hosts spotted in the recent logs, before anything is loaded
	live        bool
	updated     time.Time

	showAcc, showErr bool
	show444          bool               // nginx's 444: the connection was dropped on purpose (probes)
	own              []string           // the vhosts' main domains, longest first
	cls              [4]bool            // 2xx 3xx 4xx 5xx
	site             string             // a group key: a vhost's main domain, or a host no vhost defines
	seen             map[[2]string]bool // (per-site log, hostname) pairs present in all
	grp              map[string]string  // host -> its vhost's main domain
	search           string
	searching        bool
	in               textinput.Model
}

type logsMsg struct {
	tally logs.Tally
	kind  string // "hosts", "open", "more", "poll" or "count"
	es    []logs.Entry
	more  bool
	err   error
	gen   int
	hosts []logs.Seen
}

func newLogState() *logState {
	in := textinput.New()
	in.Prompt, in.Placeholder, in.CharLimit, in.Width = "", "type to filter", 80, 28
	in.Cursor.SetMode(cursor.CursorStatic)
	in.TextStyle, in.PlaceholderStyle = fg(cText), fg(cMute)
	return &logState{showAcc: true, showErr: true, cls: [4]bool{true, true, true, true}, in: in, vis: 8, show444: true, seen: map[[2]string]bool{}}
}

// ensureLogs starts the first load when the Logs section comes on screen, and fetches the next page when the
// reader nears the end of what is loaded.
func (a *App) ensureLogs() tea.Cmd {
	if a.section != secLogs || a.src.Logs == nil {
		return nil
	}
	if a.lg == nil {
		a.lg = newLogState()
		return a.loadHosts()
	}
	lg := a.lg
	if lg.ready && lg.more && !lg.busy && !lg.stall && lg.cur >= len(lg.view)-logAhead {
		return a.loadMore()
	}
	return nil
}

// loadHosts takes a quick look at which sites and hosts the logs hold; the first site opens when it answers.
func (a *App) loadHosts() tea.Cmd {
	lg := a.lg
	lg.busy = true
	feed := a.src.Logs
	return func() tea.Msg {
		h, err := feed.Hosts()
		return logsMsg{kind: "hosts", hosts: h, err: err}
	}
}

// openQuery describes the selected site for the feed: its own files in full, and the matching lines of the main logs.
func (lg *logState) openQuery() logs.Query {
	gr := grouper{lg.grp, lg.own} // the maps are replaced, never edited, so this snapshot is safe off the UI goroutine
	site := lg.site
	if k := kindOf(site); k != "" { // a server-wide log: read whole, no site to cut it down to
		return logs.Query{Kind: k}
	}
	q := logs.Query{Match: func(e logs.Entry) bool {
		g := gr.group(e)
		if site == siteNone {
			return g == ""
		}
		return g == site
	}}
	if site != siteNone && site != siteOther {
		q.Needle = site
		if !isIdle(site) {
			q.Site = site // a real site: it may have its own log files
		}
	}
	return q
}

// read runs fn, a request made for load gen, with the feed to itself (a feed isn't safe for concurrent use). A request
// whose load has been replaced meanwhile does nothing, so it can't take lines from the new one.
func (lg *logState) read(gen int, kind string, fn func() logsMsg) tea.Msg {
	lg.feedMu.Lock()
	defer lg.feedMu.Unlock()
	if lg.genA.Load() != int64(gen) {
		return logsMsg{kind: kind, gen: gen}
	}
	return fn()
}

// openSite loads the first page of the selected site.
func (a *App) openSite() tea.Cmd {
	lg := a.lg
	if lg == nil {
		return nil
	}
	lg.gen++
	lg.genA.Store(int64(lg.gen))
	lg.tally = nil
	lg.busy, lg.paging, lg.stall = true, false, false
	gen, q, feed := lg.gen, lg.openQuery(), a.src.Logs
	return func() tea.Msg {
		return lg.read(gen, "open", func() logsMsg {
			if err := feed.Open(q); err != nil {
				return logsMsg{kind: "open", err: err, gen: gen}
			}
			es, more, err := feed.Next(logPage)
			return logsMsg{kind: "open", es: es, more: more, err: err, gen: gen}
		})
	}
}

// loadMore fetches the next page of older entries of the open site.
func (a *App) loadMore() tea.Cmd {
	lg := a.lg
	if lg == nil || lg.busy || !lg.more {
		return nil
	}
	lg.busy, lg.paging = true, true
	gen, feed := lg.gen, a.src.Logs
	return func() tea.Msg {
		return lg.read(gen, "more", func() logsMsg {
			es, more, err := feed.Next(logPage)
			return logsMsg{kind: "more", es: es, more: more, err: err, gen: gen}
		})
	}
}

func (a *App) pollLogs() tea.Cmd {
	lg := a.lg
	if lg == nil || lg.busy || !lg.ready {
		return nil
	}
	lg.busy = true
	gen, feed := lg.gen, a.src.Logs
	return func() tea.Msg {
		return lg.read(gen, "poll", func() logsMsg {
			es, err := feed.Poll()
			return logsMsg{kind: "poll", es: es, err: err, gen: gen}
		})
	}
}

// countCmd counts all the site's entries in the background; the header shows the total when it arrives.
func (a *App) countCmd() tea.Cmd {
	lg := a.lg
	gen, q, feed := lg.gen, lg.openQuery(), a.src.Logs
	cancelled := func() bool { return lg.genA.Load() != int64(gen) }
	return func() tea.Msg {
		t, err := feed.Count(q, cancelled)
		return logsMsg{kind: "count", tally: t, err: err, gen: gen}
	}
}

func (a *App) onLogs(m logsMsg) tea.Cmd {
	lg := a.lg
	if lg == nil {
		return nil
	}
	if m.kind == "count" {
		if m.gen == lg.gen && m.err == nil {
			t := m.tally
			lg.tally = &t
		}
		return nil
	}
	if m.kind != "hosts" && m.gen != lg.gen {
		return nil // an answer for a load that has been replaced; busy belongs to the new one
	}
	lg.busy = false
	if m.err != nil {
		lg.err, lg.ready, lg.paging = m.err, true, false
		return nil
	}
	lg.err, lg.updated = nil, time.Now()
	switch m.kind {
	case "hosts":
		lg.hosts = m.hosts
		for _, h := range m.hosts {
			lg.seen[[2]string{h.Log, h.Host}] = true
		}
		lg.setVhosts(a.rows)
		lg.ensureSite()
		return a.openSite()
	case "open":
		lg.all, lg.next, lg.low = nil, 0, 0
		lg.ready, lg.more = true, m.more
		for i := len(m.es) - 1; i >= 0; i-- { // pages come newest first; the list is oldest first
			lg.add(m.es[i])
		}
		lg.setVhosts(a.rows)
		lg.cur, lg.top, lg.curID = 0, 0, 0
		if n := len(lg.all); n > 0 {
			lg.curID = lg.all[n-1].id // the newest
		}
		if w := lg.keepAt; w != nil { // a reload: stay on the entry the reader was on, if it is still there
			for _, r := range lg.all {
				if r.Time.Equal(w.Time) && r.Raw == w.Raw {
					lg.curID = r.id
					break
				}
			}
			lg.keepAt = nil
		}
		lg.rebuild()
		return a.countCmd()
	case "more":
		lg.paging, lg.more = false, m.more
		before := len(lg.view)
		older := make([]lrow, 0, len(m.es))
		for _, e := range m.es { // newest first: each is older than the last, so its id counts down
			lg.low--
			lg.seen[[2]string{e.Log, e.Site}] = true
			older = append(older, lrow{e, lg.low})
		}
		for i, j := 0, len(older)-1; i < j; i, j = i+1, j-1 {
			older[i], older[j] = older[j], older[i]
		}
		lg.all = append(older, lg.all...)
		lg.rebuild()
		lg.stall = len(lg.view) == before
	case "poll":
		atNewest := lg.cur <= 0
		off := lg.cur - lg.top // where the selected row sits on screen: kept when new entries push it down
		for _, e := range m.es {
			lg.add(e)
			if lg.tally != nil {
				lg.tally.Add(e)
			}
		}
		sort.SliceStable(lg.all, func(i, j int) bool { return lg.all[i].Time.Before(lg.all[j].Time) })
		if n := len(lg.all) - logKeep; n > 0 {
			lg.all = lg.all[n:]
		}
		lg.rebuild()
		if atNewest && len(lg.view) > 0 { // following: stay on the newest entry
			lg.cur, lg.top = 0, 0
			lg.curID = lg.all[lg.view[0]].id
		} else {
			lg.top = max(0, lg.cur-off)
		}
	}
	return nil
}

// add appends an entry at the new end of the list.
func (lg *logState) add(e logs.Entry) {
	lg.next++
	lg.seen[[2]string{e.Log, e.Site}] = true
	lg.all = append(lg.all, lrow{e, lg.next})
}

// ensureSite makes sure one site is always selected: the first alphabetically (not the catch-all 0.0.0.0),
// or "(no site)" when no entry records a host.
func (lg *logState) ensureSite() {
	ss := lg.sites()
	if lg.site != "" {
		for _, s := range ss {
			if s == lg.site {
				return
			}
		}
		if lg.site == siteNone && lg.hasNoSite() {
			return
		}
	}
	// prefer a site the logs actually mention; a vhost with no traffic yet comes last
	act := lg.active()
	if len(act) == 0 && lg.hasNoSite() {
		lg.site = siteNone // old logs from before the host was recorded
		return
	}
	for _, list := range [][]string{act, ss} {
		for _, s := range list {
			if !isIdle(s) {
				lg.site = s
				return
			}
		}
		if len(list) > 0 && len(act) > 0 {
			lg.site = list[0]
			return
		}
	}
	lg.site = siteNone
}

// active lists the sites that appear in the logs (not merely vhosts), alphabetically.
func (lg *logState) active() []string {
	seen := map[string]bool{}
	var out []string
	add := func(e logs.Entry) {
		if k := lg.group(e); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, h := range lg.hosts {
		add(logs.Entry{Log: h.Log, Site: h.Host})
	}
	for _, r := range lg.all {
		add(r.Entry)
	}
	sort.Strings(out)
	return out
}

// kindOf is the server-wide log a picker name stands for ("(php-fpm)", "(certbot)"), or "".
func kindOf(site string) string {
	for _, k := range []string{logs.KindFPM, logs.KindCertbot} {
		if site == logs.KindSite(k) {
			return k
		}
	}
	return ""
}

// noiseName is what the d toggle hides in that kind of view.
func noiseName(site string) string {
	switch kindOf(site) {
	case logs.KindFPM:
		return "notices"
	case logs.KindCertbot:
		return "debug"
	}
	return "444"
}

// isIdle reports a "host" that is not a site: a listen address ("0.0.0.0:443", "[::]:443") that nginx logs
// when a connection fails before any vhost matched, "_" (the catch-all's name, logged for requests too
// malformed to carry a Host), or a bare IP (someone reaching the server by address).
func isIdle(s string) bool {
	return kindOf(s) != "" || s == "_" || s == siteOther || strings.HasPrefix(s, siteIdle) || strings.HasPrefix(s, "[::]") || net.ParseIP(s) != nil
}

// setVhosts learns which hostnames belong together: every server_name of a vhost maps to that vhost's main
// domain (without a leading www). Hosts no vhost defines (mail.example.com probes, typos) stay separate, which is the point.
func (lg *logState) setVhosts(rows []row) {
	lg.grp, lg.own = map[string]string{}, nil
	for _, r := range rows {
		if r.Default || r.Domain == "" {
			continue
		}
		dom := strings.TrimPrefix(r.Domain, "www.")
		lg.own = append(lg.own, dom)
		for _, n := range r.Names {
			if n != "_" && !strings.ContainsAny(n, "*~") {
				lg.grp[n] = dom
			}
		}
	}
	sort.Slice(lg.own, func(i, j int) bool { return len(lg.own[i]) > len(lg.own[j]) }) // longest suffix wins
}

// key is the filter group a host belongs to: a vhost's name -> its main domain; any other subdomain of a main
// domain -> that domain (probes like remote.example.com); everything else -> siteOther.
// Addresses and "_" stay as they are.
func (g grouper) key(host string) string {
	if gr, ok := g.grp[host]; ok {
		return gr
	}
	if host == "" || isIdle(host) {
		return host
	}
	for _, d := range g.own {
		if strings.HasSuffix(host, "."+d) {
			return d
		}
	}
	return siteOther
}

// group is the site an entry belongs to: the per-site log file it came from (so a renamed site keeps its
// history), else the group of its hostname. "" = no site recorded.
func (g grouper) group(e logs.Entry) string {
	if e.Log != "" {
		return e.Log
	}
	if e.Site == "" {
		return ""
	}
	return g.key(e.Site)
}

// grouper maps hosts to sites; a copy of it can be used off the UI goroutine.
type grouper struct {
	grp map[string]string
	own []string
}

func (lg *logState) group(e logs.Entry) string { return grouper{lg.grp, lg.own}.group(e) }
func (lg *logState) key(host string) string    { return grouper{lg.grp, lg.own}.key(host) }

// prefix is what precedes the group's domain in a host: "-" for the domain itself, "www", "api", …;
// a name that isn't under the domain (an old name before a rename) shows whole.
func prefix(host, group string) string {
	switch {
	case host == group:
		return "-"
	case group != siteOther && strings.HasSuffix(host, "."+group):
		return strings.TrimSuffix(host, "."+group)
	}
	return host
}

// prefixW is the width of the host-prefix column: nonzero only when the selected site has several hostnames.
func (lg *logState) prefixW() int {
	w, n := 0, 0
	for k := range lg.seen {
		if k[1] != "" && lg.group(logs.Entry{Log: k[0], Site: k[1]}) == lg.site {
			n++
			w = max(w, len([]rune(prefix(k[1], lg.site))))
		}
	}
	if lg.site == siteOther {
		return min(w, 26) // full hostnames
	}
	if n < 2 {
		return 0
	}
	return min(w, 12)
}

func (lg *logState) hasNoSite() bool {
	for _, h := range lg.hosts {
		if lg.group(logs.Entry{Log: h.Log, Site: h.Host}) == "" {
			return true
		}
	}
	for _, r := range lg.all {
		if lg.group(r.Entry) == "" {
			return true
		}
	}
	return false
}

func (lg *logState) keep(r lrow, q string) bool {
	if kindOf(lg.site) != "" { // php-fpm / certbot: levels, not status codes; d hides the chatty ones
		if r.Src != kindOf(lg.site) || r.Noisy() && !lg.show444 {
			return false
		}
		return q == "" || strings.Contains(strings.ToLower(r.Raw), q)
	}
	if r.Src == "access" && !lg.showAcc || r.Src == "error" && !lg.showErr {
		return false
	}
	if r.Src == "access" {
		if c := r.Status/100 - 2; c >= 0 && c < 4 && !lg.cls[c] {
			return false
		}
	}
	if r.Src == "access" && r.Status == 444 && !lg.show444 {
		return false
	}
	if g := lg.group(r.Entry); lg.site == siteNone && g != "" || lg.site != siteNone && g != lg.site {
		return false
	}
	return q == "" || strings.Contains(strings.ToLower(r.Raw), q)
}

// rebuild recomputes the filtered view and keeps the cursor on the same entry (or its neighbour).
func (lg *logState) rebuild() {
	q := strings.ToLower(lg.search)
	lg.view = lg.view[:0]
	for i := len(lg.all) - 1; i >= 0; i-- { // newest first
		if lg.keep(lg.all[i], q) {
			lg.view = append(lg.view, i)
		}
	}
	pos := -1
	for p, i := range lg.view {
		if lg.all[i].id == lg.curID {
			pos = p
			break
		}
	}
	if pos < 0 { // the entry was filtered out: land on the next older one that's still shown
		pos = len(lg.view) - 1
		for p, i := range lg.view {
			if lg.all[i].id < lg.curID {
				pos = p
				break
			}
		}
	}
	lg.cur = max(0, pos)
	if len(lg.view) > 0 {
		lg.curID = lg.all[lg.view[lg.cur]].id
	}
}

func (lg *logState) move(to int) {
	if len(lg.view) == 0 {
		return
	}
	lg.cur = min(max(0, to), len(lg.view)-1)
	lg.curID = lg.all[lg.view[lg.cur]].id
}

// sites lists what can be selected: every vhost, the sites and hosts spotted in the recent logs, and what is loaded.
func (lg *logState) sites() []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, d := range lg.own {
		add(d)
	}
	for _, h := range lg.hosts {
		add(lg.group(logs.Entry{Log: h.Log, Site: h.Host}))
	}
	for _, r := range lg.all {
		add(lg.group(r.Entry))
	}
	sort.Strings(out)
	return out
}

func (lg *logState) hasSites() bool {
	for _, h := range lg.hosts {
		if lg.group(logs.Entry{Log: h.Log, Site: h.Host}) != "" {
			return true
		}
	}
	for _, r := range lg.all {
		if lg.group(r.Entry) != "" {
			return true
		}
	}
	return false
}

func (a *App) logsKey(k string) tea.Cmd {
	lg := a.lg
	if lg == nil || !lg.ready {
		if k == "r" {
			return a.openSite()
		}
		return nil
	}
	vis := max(1, lg.vis)
	switch k {
	case "up", "k":
		lg.move(lg.cur - 1)
	case "down", "j":
		lg.move(lg.cur + 1)
	case "pgup", "alt+up":
		lg.move(lg.cur - vis)
	case "pgdown", " ", "alt+down":
		lg.move(lg.cur + vis)
	case "g", "home", "alt+left":
		lg.move(0)
	case "G", "end", "alt+right":
		lg.move(len(lg.view) - 1)
	case "enter":
		if len(lg.view) > 0 {
			a.openLogDetail(lg.all[lg.view[lg.cur]])
		}
	case "B":
		if len(lg.view) > 0 {
			return a.banFromLog(lg.all[lg.view[lg.cur]].Entry)
		}
	case "r":
		if len(lg.view) > 0 {
			e := lg.all[lg.view[lg.cur]].Entry
			lg.keepAt = &e
		}
		return a.openSite()
	case "L":
		lg.live = !lg.live
		if lg.live {
			lg.move(0) // follow from the newest entry
			return a.pollLogs()
		}
	case "a":
		lg.showAcc = !lg.showAcc
		lg.rebuild()
	case "e":
		lg.showErr = !lg.showErr
		lg.rebuild()
	case "d":
		lg.show444 = !lg.show444
		lg.rebuild()
	case "2", "3", "4", "5":
		lg.cls[int(k[0]-'2')] = !lg.cls[int(k[0]-'2')]
		lg.rebuild()
	case "l":
		a.openSitePicker()
	case "/":
		lg.searching = true
		lg.in.SetValue(lg.search)
		return lg.in.Focus()
	case "c":
		lg.showAcc, lg.showErr, lg.show444, lg.cls, lg.search = true, true, true, [4]bool{true, true, true, true}, "" // the site stays: one is always chosen
		lg.rebuild()
	case "S": // the same setup list as the menu key
		a.checkSetup(true)
	}
	return nil
}

// logsSearchKey handles typing in the search box: enter keeps the filter, esc clears it.
func (a *App) logsSearchKey(m tea.KeyMsg) tea.Cmd {
	lg := a.lg
	switch m.String() {
	case "enter":
		lg.searching = false
		lg.in.Blur()
		return nil
	case "esc":
		lg.searching, lg.search = false, ""
		lg.in.Blur()
		lg.rebuild()
		return nil
	}
	var cmd tea.Cmd
	lg.in, cmd = lg.in.Update(m)
	if v := lg.in.Value(); v != lg.search {
		lg.search = v
		lg.rebuild()
	}
	return cmd
}

// ---- rendering ----------------------------------------------------------------------------

type logCols struct {
	client, msg int // widths; 0 = column hidden (the site is always one, shown in the filter bar)
	prefix      int // width of everything left of the message
}

// logTimeW is the width of the time column: a full date and time, with the year.
const logTimeW = 19

func logLayout(w, host int, noClient bool) logCols {
	base := 2 + logTimeW + logGap + 3 + logGap + 6 + logGap // marker, time, src, status, each followed by a gap
	if host > 0 {
		base += host + logGap
	}
	c := logCols{client: 15}
	if noClient { // php-fpm and certbot lines have no client
		c.client = 0
	}
	c.msg = w - base - c.client - logGap
	if c.msg < 34 && c.client > 0 {
		c.client = 0
		c.msg = w - base
	}
	c.prefix = w - c.msg
	return c
}

// twoLines wraps s into at most two lines of w columns; anything beyond that is cut with an ellipsis.
func twoLines(s string, w int) (string, string) {
	s = strings.Join(strings.Fields(s), " ")
	cut := func(r []rune) (string, []rune) {
		if len(r) <= w {
			return string(r), nil
		}
		at := w
		for i := w; i > w/2; i-- { // prefer to break on a space
			if r[i] == ' ' {
				at = i
				break
			}
		}
		return string(r[:at]), []rune(strings.TrimLeft(string(r[at:]), " "))
	}
	l1, rest := cut([]rune(s))
	if rest == nil {
		return l1, ""
	}
	return l1, trunc(string(rest), w)
}

func logStatusCell(e lrow) string {
	if e.Src != "access" {
		c := cMute
		switch e.Level {
		case "emerg", "alert", "crit", "critical", "error":
			c = cRed
		case "warn", "warning":
			c = cAmber
		case "info":
			c = cCyan
		}
		lvl := map[string]string{"warning": "warn", "critical": "crit"}[e.Level] // keep to the 6-column status field
		if lvl == "" {
			lvl = e.Level
		}
		return fg(c).Render(pad(trunc(lvl, 6), 6))
	}
	c := cGreen
	switch {
	case e.Status >= 500:
		c = cRed
	case e.Status >= 400:
		c = cAmber
	case e.Status >= 300:
		c = cCyan
	}
	return fg(c).Render(pad(fmt.Sprintf("%d", e.Status), 6))
}

// logLines is the entry's two display lines at width w: errors wrap their message; access entries show the
// request, then (if it left room) the referer and user agent.
func logLines(e lrow, w int) (string, string) {
	if e.Src == logs.KindFPM || e.Src == logs.KindCertbot {
		return twoLines(e.Msg, w)
	}
	if e.Src == "error" {
		t := e.Msg
		if e.Request != "" {
			t += "  ·  " + e.Request
		}
		return twoLines(t, w)
	}
	req := e.Path
	if e.Method != "" {
		req = e.Method + " " + e.Path
	}
	if l1, l2 := twoLines(req, w); l2 != "" {
		return l1, l2
	}
	var extra []string
	if e.Referer != "" {
		extra = append(extra, "from "+e.Referer)
	}
	if e.Agent != "" {
		extra = append(extra, e.Agent)
	}
	return trunc(req, w), trunc(strings.Join(extra, "  ·  "), w)
}

// total is how many entries the site has that pass the source and status filters, or -1 when that isn't known:
// before the count arrives, and while a text search (which only the loaded entries can answer) is active.
func (lg *logState) total() int {
	t := lg.tally
	if t == nil || lg.search != "" {
		return -1
	}
	if kindOf(lg.site) != "" {
		if lg.show444 {
			return max(t.Error, len(lg.view))
		}
		return max(t.Error-t.Noise, len(lg.view))
	}
	n := 0
	if lg.showErr {
		n += t.Error
	}
	if lg.showAcc {
		for c := 0; c < 4; c++ {
			if lg.cls[c] {
				n += t.Class[c]
			}
		}
		if !lg.show444 && lg.cls[2] {
			n -= t.N444
		}
		n += t.Other
	}
	return max(n, len(lg.view))
}

// rangeText is "40-52 of 18,204": the entries on screen out of everything the site has.
func (lg *logState) rangeText(rows int) string {
	if len(lg.view) == 0 {
		return "0 of 0"
	}
	first, last := lg.top+1, min(len(lg.view), lg.top+rows)
	of := count(len(lg.view))
	switch tot := lg.total(); {
	case tot >= 0:
		of = count(tot)
	case lg.more:
		of = count(len(lg.view)) + "+"
	}
	return fmt.Sprintf("%s-%s of %s", count(first), count(last), of)
}

func chip(key, name string, on bool) string {
	dot := fg(cDim).Render("○")
	if on {
		dot = fg(cGreen).Render("●")
	}
	return fg(cAccent).Bold(true).Render(key) + " " + fg(cText).Render(name) + " " + dot
}

func (a *App) logsLines(w, h int) []string {
	lg := a.lg
	switch {
	case a.src.Logs == nil:
		return []string{"", fg(cMute).Render("  No log source available.")}
	case lg == nil || !lg.ready:
		return []string{"", fg(cMute).Render("  loading…")}
	case lg.err != nil:
		return []string{"", fg(cRed).Render("  " + lg.err.Error()), "", fg(cMute).Render("  r to retry")}
	}
	live := chip("L", "live", lg.live)
	l := []string{
		chip("a", "access", lg.showAcc) + "  " + chip("e", "error", lg.showErr) + "    " +
			chip("d", "444", lg.show444) + " " + chip("2", "2xx", lg.cls[0]) + " " + chip("3", "3xx", lg.cls[1]) + " " + chip("4", "4xx", lg.cls[2]) + " " + chip("5", "5xx", lg.cls[3]) + "    " + live,
	}
	if kindOf(lg.site) != "" {
		l[0] = chip("d", noiseName(lg.site), lg.show444) + "    " + live
	}
	site := siteLabel(lg.site)
	search := fg(cMute).Render("none")
	switch {
	case lg.searching:
		search = lg.in.View()
	case lg.search != "":
		search = fg(cAmber).Render(lg.search)
	}
	l = append(l, fg(cAccent).Bold(true).Render("l")+" "+fg(cText).Render("log: ")+fg(cAmber).Render(site)+"    "+
		fg(cAccent).Bold(true).Render("/")+" "+fg(cText).Render("search: ")+search+"    "+
		"")

	hw := lg.prefixW()
	c := logLayout(w, hw, kindOf(lg.site) != "")
	head := "  " + pad("TIME", logTimeW) + logSep + pad("SRC", 3) + logSep + pad("STATUS", 6) + logSep
	if c.client > 0 {
		head += pad("CLIENT", c.client) + logSep
	}
	if hw > 0 {
		head += pad("HOST", hw) + logSep
	}
	l = append(l, fg(cMute).Bold(true).Render(head+"MESSAGE"))

	capL := max(2, h-4) // lines for entries: the filter bar x2, the header and the status line are taken
	n := len(lg.view)
	hgt := func(p int) int { // an entry takes a second line only when it has something to put there
		if _, m2 := logLines(lg.all[lg.view[p]], c.msg); m2 == "" {
			return 1
		}
		return 2
	}
	if lg.cur < lg.top {
		lg.top = lg.cur
	}
	if lg.cur >= lg.top+capL { // each entry takes at least a line: start from there, then tighten
		lg.top = lg.cur - capL + 1
	}
	for lg.top < lg.cur { // scroll until the selected entry fits
		used := 0
		for p := lg.top; p <= lg.cur && used <= capL; p++ {
			used += hgt(p)
		}
		if used <= capL {
			break
		}
		lg.top++
	}
	if n > 0 { // no blank space under the last entry when the list ends
		used, minTop := 0, n
		for p := n - 1; p >= 0; p-- {
			hh := hgt(p)
			if used+hh > capL {
				break
			}
			used += hh
			minTop = p
		}
		lg.top = min(lg.top, minTop)
	}
	lg.top = max(0, min(lg.top, n-1))
	if n == 0 {
		l = append(l, "", fg(cMute).Render("  No entries match these filters (c clears them)."))
	}
	used, drawn := 0, 0
	for p := lg.top; p < n; p++ {
		r := lg.all[lg.view[p]]
		m1, m2 := logLines(r, c.msg)
		hh := 1
		if m2 != "" {
			hh = 2
		}
		if used+hh > capL && drawn > 0 {
			break
		}
		src := fg(cAccent).Render("acc")
		switch r.Src {
		case "error":
			src = fg(cPurple).Render("err")
		case logs.KindFPM:
			src = fg(cPurple).Render("fpm")
		case logs.KindCertbot:
			src = fg(cCyan).Render("cb ")
		}
		pre := a.mark(p, lg.cur) + fg(cFaint).Render(pad(r.Time.Local().Format("2006-01-02 15:04:05"), logTimeW)) + logSep + src + logSep + logStatusCell(r) + logSep
		if c.client > 0 {
			pre += fg(cMute).Render(pad(trunc(orDash(r.Client), c.client), c.client)) + logSep
		}
		if hw > 0 { // amber when no vhost defines this hostname
			col := fg(cAccent)
			if _, ok := lg.grp[r.Site]; !ok {
				col = fg(cAmber)
			}
			pre += col.Render(pad(trunc(prefix(r.Site, lg.site), hw), hw)) + logSep
		}
		l = append(l, a.selRow(pre+fg(cText).Render(m1), p, lg.cur, w))
		if hh == 2 {
			l = append(l, a.selRow(a.mark(p, lg.cur)+strings.Repeat(" ", c.prefix-2)+fg(cFaint).Render(m2), p, lg.cur, w))
		}
		used += hh
		drawn++
	}
	lg.vis = max(1, drawn)
	rt := lg.rangeText(lg.vis)
	l[1] += strings.Repeat(" ", max(2, w-lipgloss.Width(l[1])-lipgloss.Width(rt))) + fg(cMute).Render(rt) // right-aligned
	for len(l) < h-1 {
		l = append(l, "")
	}
	foot := fg(cMute).Render("updated " + lg.updated.Format("15:04:05"))
	if lg.live {
		foot = fg(cGreen).Render(a.spinner()+" following") + fg(cMute).Render("  "+lg.updated.Format("15:04:05"))
	}
	switch {
	case lg.paging:
		foot += "   " + fg(cAccent).Render(a.spinner()+" loading older entries…")
	case !lg.more && len(lg.view) > 0:
		foot += "   " + fg(cMute).Render("· start of the logs")
	}
	if !lg.hasSites() && len(lg.all) > 0 {
		foot += fg(cAmber).Render("   access lines have no site yet: S sets up nginx's log_format")
	}
	return append(l[:h-1], foot)
}

func count(n int) string {
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ---- detail view ---------------------------------------------------------------------------

func wrapRunes(s string, w int) []string {
	var out []string
	r := []rune(s)
	for len(r) > w && w > 0 {
		at := w
		for i := w; i > w/2; i-- {
			if r[i] == ' ' {
				at = i
				break
			}
		}
		out = append(out, string(r[:at]))
		r = []rune(strings.TrimLeft(string(r[at:]), " "))
	}
	return append(out, string(r))
}

func (a *App) openLogDetail(e lrow) {
	const kw = 14
	vw := max(20, a.w-12-kw)
	var l []string
	add := func(k, v string) {
		if v == "" {
			return
		}
		first := true
		for _, para := range strings.Split(strings.TrimSpace(v), "\n") { // PHP exceptions arrive as several lines
			for _, part := range wrapRunes(strings.TrimSpace(para), vw) {
				if first {
					l = append(l, kv(k, fg(cText).Render(part), kw))
					first = false
				} else {
					l = append(l, strings.Repeat(" ", kw)+fg(cText).Render(part))
				}
			}
		}
	}
	add("Time", e.Time.Format("2006-01-02 15:04:05 -0700 (Mon)"))
	if e.Src == "access" {
		add("Log", "access")
		add("Site", e.Site)
		add("Client", e.Client)
		add("Forwarded for", e.Forwarded)
		add("Method", e.Method)
		add("Path", e.Path)
		add("Protocol", e.Proto)
		st := fmt.Sprintf("%d", e.Status)
		if t := http.StatusText(e.Status); t != "" {
			st += " " + t
		}
		l = append(l, kv("Status", statusColor(e.Status).Render(st), kw))
		add("Bytes sent", count(int(e.Bytes)))
		if e.HasTimes {
			add("Request time", fmt.Sprintf("%.3f s", e.ReqTime))
			if e.UpTime > 0 {
				add("Upstream time", fmt.Sprintf("%.3f s (php-fpm or the proxied app)", e.UpTime))
			}
		}
		add("Referer", e.Referer)
		add("User agent", e.Agent)
	} else if e.Src == logs.KindFPM || e.Src == logs.KindCertbot {
		add("Log", e.Src)
		add("Level", e.Level)
		add("Source", e.Host)
		add("Message", e.Msg)
	} else {
		add("Log", "error")
		add("Level", e.Level)
		add("Site", e.Site)
		add("Client", e.Client)
		add("Request", e.Request)
		add("Host", e.Host)
		add("Upstream", e.Upstream)
		add("Referer", e.Referer)
		add("Message", e.Msg)
	}
	l = append(l, "", fg(cMute).Render("Raw line"))
	for _, para := range strings.Split(e.Raw, "\n") {
		for _, p := range wrapRunes(para, a.w-12) {
			l = append(l, fg(cFaint).Render(p))
		}
	}
	a.pager = &pager{title: "Log entry · " + e.Src, lines: l, raw: true}
	if e.Src == "access" || e.Src == "error" {
		a.pager.extra = map[string]func() tea.Cmd{"B": func() tea.Cmd { return a.banFromLog(e.Entry) }}
		a.pager.more = []string{"1:B block this client"}
	}
}

func statusColor(s int) lipgloss.Style {
	switch {
	case s >= 500:
		return fg(cRed)
	case s >= 400:
		return fg(cAmber)
	case s >= 300:
		return fg(cCyan)
	}
	return fg(cGreen)
}

// ---- adding $host to the access log format ----------------------------------------------------------

// askLogFormat shows the change to nginx.conf's log_format (the site and request timings, whichever are missing) as a diff;
// Apply writes it through the usual safe pipeline.
func (a *App) askLogFormat() tea.Cmd {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	conf, err := a.src.ReadConfig(nginxConf)
	if err != nil {
		a.alert("Can't open nginx.conf", err.Error())
		return nil
	}
	f0 := nginx.ParseLogFormat(conf)
	if f0.Host && f0.Times {
		a.note("The log format already records the site and request times")
		return nil
	}
	next, ok := nginx.AddToLogFormat(conf, !f0.Host, !f0.Times)
	if !ok {
		a.alert("Can't change the log format", "No single-quoted `log_format main` in nginx.conf that can be extended: edit it by hand.")
		return nil
	}
	tmp, err := writeTemp(next)
	if err != nil {
		a.alert("Error", err.Error())
		return nil
	}
	cleanup := func() { os.Remove(tmp) }
	a.pager = &pager{title: "Review changes · nginx.conf (log_format)", lines: unifiedDiff(conf, next, "nginx.conf"), diff: true,
		buttons: []string{"Apply", "Discard"}, cancel: cleanup,
		pick: func(i int) tea.Cmd {
			if i != 0 {
				cleanup()
				a.setupSkip["logformat"] = true // discarding the diff is declining it
				a.saveSkip()
				return nil
			}
			return a.run(jobSpec{title: "Update log format", target: "conf:nginx.conf", okMsg: "Updated", cleanup: cleanup,
				onOK:   func() tea.Cmd { a.setup = a.src.Setup(); return nil },
				script: nginx.ApplyScript(nginxConf, tmp, nginx.BackupDir),
				show:   "write " + nginxConf + " && nginx -t && systemctl reload nginx   (backup: " + nginx.BackupDir + ")"})
		}}
	return nil
}

// ---- site picker ---------------------------------------------------------------------------------

// picker is a small centred list dialog (used to choose the log site).
type picker struct {
	title    string
	items    []string
	sel, top int
	pick     func(i int) tea.Cmd
	moved    func(i int) // optional: called when the highlight moves (live preview)
	onEsc    func()      // optional: called when dismissed with esc
	enter    string      // optional: what enter does, for the hint (default "select")
	lead     string      // optional: a line above the items, e.g. "Select site for"; name follows it
	name     string      // the name lead refers to: on the same line if it fits, else its own line, cut with … to fit
}

func (a *App) openSitePicker() {
	lg := a.lg
	var names, items []string
	for _, s := range lg.sites() { // alphabetical, the catch-all after the real sites
		if !isIdle(s) {
			names = append(names, s)
		}
	}
	for _, s := range lg.sites() {
		if isIdle(s) && kindOf(s) == "" {
			names = append(names, s)
		}
	}
	if lg.hasNoSite() {
		names = append(names, siteNone)
	}
	for _, s := range lg.sites() { // the server-wide logs last
		if kindOf(s) != "" {
			names = append(names, s)
		}
	}
	sel := 0
	for i, s := range names {
		items = append(items, siteLabel(s))
		if s == lg.site {
			sel = i
		}
	}
	a.picker = &picker{title: "Choose a log", items: items, sel: sel, pick: func(i int) tea.Cmd {
		if names[i] == lg.site {
			return nil
		}
		lg.site = names[i]
		lg.show444 = kindOf(lg.site) != logs.KindCertbot // certbot's debug lines are most of its log: start without them
		lg.all, lg.view, lg.more = nil, nil, false
		lg.cur, lg.top, lg.curID = 0, 0, 0
		return a.openSite()
	}}
}

func (a *App) pickerKey(k string) tea.Cmd {
	p := a.picker
	n, was := len(p.items), p.sel
	switch k {
	case "up", "k":
		p.sel = max(0, p.sel-1)
	case "down", "j":
		p.sel = min(n-1, p.sel+1)
	case "pgup", "alt+up":
		p.sel = max(0, p.sel-5)
	case "pgdown", "alt+down":
		p.sel = min(n-1, p.sel+5)
	case "g", "home", "alt+left":
		p.sel = 0
	case "G", "end", "alt+right":
		p.sel = n - 1
	case "esc", "q":
		a.picker = nil
		if p.onEsc != nil {
			p.onEsc()
		}
	case "enter":
		a.picker = nil
		if n > 0 {
			return p.pick(p.sel)
		}
	}
	if p.moved != nil && p.sel != was {
		p.moved(p.sel)
	}
	return nil
}

func (a *App) pickerView() string {
	p := a.picker
	introRows := 0
	if p.lead != "" {
		introRows = 3 // at most lead + name + blank
	}
	rows := max(3, min(len(p.items), a.h-12-introRows))
	if p.sel < p.top {
		p.top = p.sel
	}
	if p.sel >= p.top+rows {
		p.top = p.sel - rows + 1
	}
	w := 20
	for _, it := range p.items {
		w = max(w, lipgloss.Width(it))
	}
	enter := p.enter
	if enter == "" {
		enter = "select"
	}
	hints := hs("0:enter "+enter, "0:esc cancel") // priority 0: hint rows under 50 wide keep only those (the arrows are obvious)
	w = max(w+8, 40, lipgloss.Width(p.title)+8)   // at least 40 wide, and as wide as the title; the selection bar fills it
	w = min(w, max(24, a.w-4))                    // but never wider than the screen
	var l []string
	if p.lead != "" {
		in := w - 4
		if line := p.lead + " " + p.name; lipgloss.Width(line) <= in {
			l = append(l, fg(cMute).Render(p.lead)+" "+fg(cText).Bold(true).Render(p.name))
		} else {
			l = append(l, fg(cMute).Render(p.lead), fg(cText).Bold(true).Render(trunc(p.name, in)))
		}
		l = append(l, "")
	}
	for i := p.top; i < min(len(p.items), p.top+rows); i++ {
		it := trunc(p.items[i], w-6)
		line := "  " + fg(cText).Render(it)
		if i == p.sel {
			line = onBg(fg(cText).Bold(true).Render("▌ "+it), w-4, cSelBg)
		}
		l = append(l, tag(i)+line)
	}
	l = append(l, "")
	l = append(l, hintLines(hints, w-4, "")...)
	l, a.dz = harvest(l)
	return frame(p.title, l, w, len(l)+2, cAccent, cAccent)
}

// siteLabel is how a site is shown; the stored value stays the raw address.
func siteLabel(s string) string {
	switch {
	case kindOf(s) != "":
		return s
	case s == siteOther:
		return s
	case s == "_":
		return "(malformed requests)"
	case strings.HasPrefix(s, siteIdle) || strings.HasPrefix(s, "[::]"):
		return "(no vhost) " + s
	case isIdle(s):
		return "(by IP) " + s
	}
	return s
}
