package ui

import (
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/certs"
	"tsa/internal/sys"
)

type Opts struct {
	Root   string
	DryRun bool
	Demo   bool
}

type focus int

const (
	focusMenu focus = iota
	focusContent
)

const (
	secOverview = iota
	secSites
	secCerts
)

var sections = []struct {
	name, icon string
	ready      bool
}{
	{"Overview", "◈", true}, {"Sites", "▤", true}, {"Certificates", "◆", true}, {"PHP Settings", "⚙", false}, {"Logs", "≣", false},
}

type statKind int

const (
	statNone statKind = iota
	statRunning
	statOK
	statFail
)

type rowStat struct {
	kind statKind
	msg  string
}

type job struct {
	title, target string
	ch            <-chan sys.Event
	lines         []string
	running       bool
	err           error
}

type modal struct {
	title   string
	body    []string
	buttons []string
	sel     int
	danger  bool
	pick    func(i int) tea.Cmd
}

type App struct {
	opts Opts
	src  Source
	host string
	w, h int

	section int
	focus   focus
	tick    int

	services    map[string]string
	metrics     sys.Metrics
	info        [][2]string
	loadH, memH []float64
	samples     int

	rows      []row
	rowsErr   error
	rowsReady bool
	siteCur   int

	certs       []certs.Cert
	certsErr    error
	certsReady  bool
	certCur     int
	status      map[string]rowStat
	job         *job
	showLog     bool
	follow      bool
	logTop      int
	modal       *modal
	toast       string
	toastTick   int
	servicesRun bool
}

type (
	tickMsg   time.Time
	vhostsMsg struct {
		rows []row
		err  error
	}
	certsMsg struct {
		list []certs.Cert
		err  error
	}
	servicesMsg map[string]string
	jobMsg      struct{ ev sys.Event }
)

func NewApp(o Opts) *App {
	a := &App{opts: o, src: newSource(o), status: map[string]rowStat{}, services: map[string]string{}}
	a.host, _ = os.Hostname()
	if o.Demo {
		a.host = "vps-demo"
		for i := -60; i < 0; i++ {
			a.sample(i)
		}
	}
	a.sample(0)
	a.info = a.src.Info()
	return a
}

func (a *App) sample(n int) {
	a.metrics = a.src.Metrics(n)
	a.loadH = append(a.loadH, a.metrics.Load[0])
	if a.metrics.MemTotal > 0 {
		a.memH = append(a.memH, float64(a.metrics.MemUsed)/float64(a.metrics.MemTotal))
	}
	if len(a.loadH) > 200 {
		a.loadH, a.memH = a.loadH[1:], a.memH[1:]
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (a *App) loadVhosts() tea.Cmd {
	return func() tea.Msg { r, err := a.src.Vhosts(); return vhostsMsg{r, err} }
}
func (a *App) loadCerts() tea.Cmd {
	return func() tea.Msg { l, err := a.src.Certs(); return certsMsg{l, err} }
}
func (a *App) loadServices() tea.Cmd {
	return func() tea.Msg { return servicesMsg(a.src.Services()) }
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(tickCmd(), a.loadVhosts(), a.loadCerts(), a.loadServices())
}

func (a *App) note(s string) { a.toast, a.toastTick = s, a.tick }

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
	case tickMsg:
		a.tick++
		cmds := []tea.Cmd{tickCmd()}
		if a.tick%8 == 0 {
			a.samples++
			a.sample(a.samples)
		}
		if a.tick%40 == 0 {
			cmds = append(cmds, a.loadServices())
		}
		return a, tea.Batch(cmds...)
	case vhostsMsg:
		a.rows, a.rowsErr, a.rowsReady = m.rows, m.err, true
		a.siteCur = min(a.siteCur, max(0, len(a.rows)-1))
	case certsMsg:
		a.certs, a.certsErr, a.certsReady = m.list, m.err, true
		a.certCur = min(a.certCur, max(0, len(a.certs)-1))
	case servicesMsg:
		a.services = m
	case jobMsg:
		return a, a.onJob(m.ev)
	case tea.KeyMsg:
		return a, a.onKey(m.String())
	}
	return a, nil
}

func (a *App) busy() bool { return a.job != nil && a.job.running }

func (a *App) canRun() bool   { return a.opts.Demo || a.opts.Root == "" }
func (a *App) canWrite() bool { return a.opts.Demo || (!a.opts.DryRun && a.opts.Root == "") }

func (a *App) onKey(k string) tea.Cmd {
	if k == "ctrl+c" {
		return tea.Quit
	}
	if a.modal != nil {
		return a.modalKey(k)
	}
	if a.showLog {
		a.logKey(k)
		return nil
	}
	if k == "o" && a.job != nil {
		a.showLog, a.follow = true, true
		return nil
	}
	if a.busy() {
		a.note("Busy: " + a.job.title + " — press o to watch the output")
		return nil
	}
	switch k {
	case "q":
		return tea.Quit
	case "tab":
		a.focus = 1 - a.focus
		return nil
	}
	if a.focus == focusMenu {
		switch k {
		case "up", "k":
			a.section = max(0, a.section-1)
		case "down", "j":
			a.section = min(len(sections)-1, a.section+1)
		case "enter", "right", "l":
			a.focus = focusContent
		}
		return nil
	}
	if k == "esc" || k == "left" || k == "h" {
		a.focus = focusMenu
		return nil
	}
	switch a.section {
	case secSites:
		switch k {
		case "up", "k":
			a.siteCur = max(0, a.siteCur-1)
		case "down", "j":
			a.siteCur = min(max(0, len(a.rows)-1), a.siteCur+1)
		case "r":
			a.rowsReady = false
			return a.loadVhosts()
		}
	case secCerts:
		return a.certsKey(k)
	}
	return nil
}

func (a *App) certsKey(k string) tea.Cmd {
	n := len(a.certs)
	switch k {
	case "up", "k":
		a.certCur = max(0, a.certCur-1)
	case "down", "j":
		a.certCur = min(max(0, n-1), a.certCur+1)
	case "r":
		a.certsReady = false
		return a.loadCerts()
	case "enter", "R":
		if n > 0 {
			a.askRenew()
		}
	case "F":
		if n > 0 {
			a.askForce()
		}
	case "d":
		return a.run("Dry-run renewal", "", "certbot renew --dry-run", true)
	case "t":
		return a.run("Renewal timer", "", "systemctl list-timers certbot-renew.timer --no-pager", true)
	}
	return nil
}

func (a *App) askRenew() {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	name := a.certs[a.certCur].Name
	a.modal = &modal{title: "Renew certificate", buttons: []string{"Renew", "Force renew", "Cancel"},
		body: []string{name, "", "Renews the certificate, then tests the nginx config", "and reloads nginx only if the test passes."},
		pick: func(i int) tea.Cmd {
			switch i {
			case 0:
				return a.startRenew(name, false)
			case 1:
				a.askForce()
			}
			return nil
		}}
}

func (a *App) askForce() {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	name := a.certs[a.certCur].Name
	a.modal = &modal{title: "Force renewal", danger: true, sel: 1, buttons: []string{"Force renew", "Cancel"},
		body: []string{name, "", "Forcing renewal counts against Let's Encrypt rate limits", "(5 duplicate certificates per week). Only do this if needed."},
		pick: func(i int) tea.Cmd {
			if i == 0 {
				return a.startRenew(name, true)
			}
			return nil
		}}
}

// startRenew chains renew -> nginx -t -> reload; && stops at the first failure so a bad config is never reloaded.
func (a *App) startRenew(name string, force bool) tea.Cmd {
	s := "certbot renew --cert-name " + name
	if force {
		s += " --force-renewal"
	}
	return a.run("Renew "+name, name, s+" && nginx -t && systemctl reload nginx", false)
}

func (a *App) run(title, target, script string, showLog bool) tea.Cmd {
	if !a.canRun() {
		a.note("Not available in fixture mode")
		return nil
	}
	ch := a.src.Runner.Start(script)
	a.job = &job{title: title, target: target, ch: ch, running: true, lines: []string{"$ " + script, ""}}
	a.showLog, a.follow = showLog, true
	if target != "" {
		a.status[target] = rowStat{kind: statRunning}
	}
	return pump(ch)
}

func pump(ch <-chan sys.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			ev = sys.Event{Done: true}
		}
		return jobMsg{ev}
	}
}

func (a *App) onJob(ev sys.Event) tea.Cmd {
	j := a.job
	if !ev.Done {
		j.lines = append(j.lines, ansi.Strip(ev.Line))
		return pump(j.ch)
	}
	j.running, j.err = false, ev.Err
	tail := lastLines(j.lines, 4)
	if ev.Err == nil {
		j.lines = append(j.lines, "", "✔ Finished")
	} else {
		j.lines = append(j.lines, "", "✖ Failed: "+ev.Err.Error())
	}
	if j.target == "" {
		a.note(j.title + ": " + map[bool]string{true: "finished", false: "failed"}[ev.Err == nil])
		return nil
	}
	if ev.Err == nil {
		a.status[j.target] = rowStat{statOK, "Renewed " + time.Now().Format("15:04")}
		a.note("✔ " + j.title + " succeeded")
		if a.opts.Demo { // no real certbot to re-read, so patch the fake data
			for i := range a.certs {
				if a.certs[i].Name == j.target {
					a.certs[i].Days, a.certs[i].Valid = 89, true
					a.certs[i].Expiry = time.Now().AddDate(0, 0, 89).Format("2006-01-02")
				}
			}
			for i := range a.rows {
				if a.rows[i].CertName == j.target {
					a.rows[i].days = 89
				}
			}
			return nil
		}
		return tea.Batch(a.loadCerts(), a.loadVhosts())
	}
	a.status[j.target] = rowStat{statFail, strings.TrimSpace(tail[len(tail)-1])}
	if !a.showLog {
		a.modal = &modal{title: j.title + " failed", danger: true, buttons: []string{"View output", "Close"},
			body: append([]string{ev.Err.Error(), ""}, tail...),
			pick: func(i int) tea.Cmd {
				if i == 0 {
					a.showLog, a.follow = true, true
				}
				return nil
			}}
	}
	return nil
}

// lastLines returns up to n trailing non-empty lines (never empty slice).
func lastLines(ls []string, n int) []string {
	var out []string
	for i := len(ls) - 1; i >= 0 && len(out) < n; i-- {
		if t := strings.TrimSpace(ls[i]); t != "" && !strings.HasPrefix(t, "$ ") {
			out = append([]string{trunc(t, 80)}, out...)
		}
	}
	if len(out) == 0 {
		out = []string{"(no output)"}
	}
	return out
}

func (a *App) modalKey(k string) tea.Cmd {
	m := a.modal
	n := len(m.buttons)
	switch k {
	case "left", "h", "shift+tab":
		m.sel = (m.sel + n - 1) % n
	case "right", "l", "tab":
		m.sel = (m.sel + 1) % n
	case "esc":
		a.modal = nil
	case "enter":
		a.modal = nil
		return m.pick(m.sel)
	}
	return nil
}

func (a *App) logRows() int { return max(3, a.h-4-3) }

func (a *App) logKey(k string) {
	max0 := max(0, len(a.job.lines)-a.logRows())
	cur := a.logTop
	if a.follow {
		cur = max0
	}
	switch k {
	case "esc", "o", "q":
		a.showLog = false
		return
	case "up", "k":
		cur--
	case "down", "j":
		cur++
	case "pgup":
		cur -= a.logRows()
	case "pgdown", " ":
		cur += a.logRows()
	case "g", "home":
		cur = 0
	case "G", "end":
		cur = max0
	default:
		return
	}
	cur = min(max(0, cur), max0)
	a.logTop, a.follow = cur, cur == max0
}
