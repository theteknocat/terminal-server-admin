package ui

import (
	"net/netip"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/certs"
	"tsa/internal/clean"
	"tsa/internal/db"
	"tsa/internal/firewall"
	"tsa/internal/nginx"
	"tsa/internal/sample"
	"tsa/internal/sys"

	"tsa/internal/shq"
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
	secPHP
	secLogs
	secFirewall
	secDatabases
)

var sections = []struct {
	name, icon string
	ready      bool
}{
	{"Overview", "◈", true}, {"Sites", "▤", true}, {"Certificates", "◆", true}, {"PHP Settings", "◇", true}, {"Logs", "▥", true}, {"Firewall", "▦", true}, {"Databases", "▣", true},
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
	at   int // tick when a success was recorded; it fades after okFade ticks
}

// okFade is how long a success marker stays on a row (ticks are 250ms).
const okFade = 20

type job struct {
	title, target string
	ch            <-chan sys.Event
	lines         []string
	running       bool
	progress      bool     // show the progress dialog while it runs, and a confirmation when it has finished
	dismissed     bool     // the confirmation was closed
	sel           int      // the confirmation's highlighted button: 0 details, 1 close
	step          string   // the step now running: the last "▸ " line of the output
	done          []string // the steps before it
	err           error
	okMsg         string
	onOK          func() tea.Cmd
	onFail        func(lines []string)
	afterFail     func() tea.Cmd
	cleanup       func()
}

// jobSpec describes a command to run in the TUI.
type jobSpec struct {
	title, target, script, show, okMsg string
	showLog                            bool
	progress                           bool // a long job on its own: show the progress dialog (steps come from "▸ " lines of the script)
	onOK                               func() tea.Cmd
	onFail                             func(lines []string)
	afterFail                          func() tea.Cmd // runs after a failed job (e.g. to re-read what a half-done change left behind)
	cleanup                            func()
}

type modal struct {
	title   string
	body    []string
	buttons []string
	sel     int
	danger  bool
	pick    func(i int) tea.Cmd
	// optional text fields (a labelled input each): typing goes to the focused one. live, if set, judges them as they
	// are typed: its lines show under the fields and the first button works only while it is ready. corner, if set,
	// draws a small indicator at the top right (a spinner while data loads).
	labels []string
	inputs []textinput.Model
	at     int
	live   func() ckResult
	corner func() string
	// optional chip: a button-like row under input chipAt that fills that input (e.g. "My IP 1.2.3.4"). It is a focus stop
	// between that input and the next one; enter on it calls chipFill.
	chip     string
	chipAt   int
	chipFill func()
	onChip   bool
	onBtn    bool // the focus is on the button row
}

// step moves the focus one stop forward (d=1) or back (d=-1), wrapping around. The stops are the inputs in order, the chip
// right after input chipAt, and finally the button row.
func (m *modal) step(d int) {
	var stops []int // i >= 0: input i; -1: the chip; -2: the buttons
	for i := range m.inputs {
		stops = append(stops, i)
		if m.chip != "" && i == m.chipAt {
			stops = append(stops, -1)
		}
	}
	stops = append(stops, -2)
	cur := m.at
	if m.onChip {
		cur = -1
	} else if m.onBtn {
		cur = -2
	}
	k := 0
	for j, v := range stops {
		if v == cur {
			k = j
		}
	}
	next := stops[(k+d+len(stops))%len(stops)]
	if m.onBtn && next != -2 {
		m.sel = 0 // back in the fields, enter means the first button again
	}
	if next == -2 && m.disabled(m.sel) {
		m.moveSel(1) // a disabled button can't take the focus
	}
	m.onChip, m.onBtn = next == -1, next == -2
	if next >= 0 {
		m.focusInput(next)
		return
	}
	for j := range m.inputs {
		m.inputs[j].Blur()
	}
	if next == -1 {
		m.at = m.chipAt
	}
}

// disabled reports whether button i can't be used yet: the first one, while the live check isn't ready.
func (m *modal) disabled(i int) bool { return i == 0 && m.live != nil && !m.live().ready }

// moveSel moves the highlighted button by d, skipping disabled ones.
func (m *modal) moveSel(d int) {
	n := len(m.buttons)
	for i := 0; i < n; i++ {
		m.sel = (m.sel + d + n) % n
		if !m.disabled(m.sel) {
			return
		}
	}
}

// focusInput moves the typing focus to field i.
func (m *modal) focusInput(i int) {
	m.at = (i + len(m.inputs)) % len(m.inputs)
	m.onChip, m.onBtn = false, false
	for j := range m.inputs {
		if j == m.at {
			m.inputs[j].Focus()
		} else {
			m.inputs[j].Blur()
		}
	}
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
	hv          *healthView       // the big health view, when open
	under       *frozenPanes      // the menu and content panes drawn once while the health view covers them
	sd          *setupDlg         // the setup dialog, when open
	setup       SetupState        // what the server had when last checked
	setupSkip   map[string]bool   // setup items the user declined
	hist        []sample.Row      // recorded health samples, last 24 h
	histFirst   time.Time         // oldest kept sample (zero = none)
	histSar     []sample.SarPoint // sysstat over the same day
	histMax     int               // php-fpm worker limit
	samples     int

	rows         []row
	rowsErr      error
	rowsReady    bool
	siteCur      int
	php          *phpData
	phpLoading   bool
	pf           *phpForm
	dd           *delDlg     // the delete-site dialog
	dbd          *dbDelDlg   // the delete-database dialog
	nerd         bool        // Nerd Font icons in the menu
	zones        map[int]int // content-pane screen line -> row index, from the last render (for clicks)
	dz           map[int]int // the dialog being drawn: its clickable lines
	dlg          *dlg        // where the top-most dialog was drawn
	phpScroll    int
	ovScroll     int // Overview: lines scrolled off the top
	fw           *firewall.Snapshot
	dbs          *db.Snapshot // Databases screen data (nil until loaded)
	dbLoading    bool
	dbCur        int
	dbPane       int // Databases: 0 = the list has the keyboard, 1 = the backups below it
	bkCur        int // selected backup of the selected database
	dbTop, bkTop int // first visible row of each list
	fwScroll     int
	fwCur        int  // selected row of the Bans list
	fwFollow     bool // scroll so the selected ban is visible
	bd           *banDlg
	bdet         *banDetail
	folds        foldState         // which collapsible boxes are open (kept only while the app runs)
	stops        []int             // the focus stops of the current screen, in display order
	allowPend    *firewall.Allowed // an entry being saved: shown faded with a spinner until the new list arrives
	fwAt         time.Time         // when the firewall data last arrived
	fwTop        bool              // after the search changes: scroll the top of the Bans box into view
	fwQuery      string            // the Bans search filter ("" = none)
	fwSearching  bool              // the search line has the keyboard
	fwIn         textinput.Model
	banDel       string // the ban being unblocked (IP|jail): its row shows faded with a spinner
	allowDel     string // an allowed address being removed: its row shows faded with a spinner
	allowCur     int    // selected row of the Allow list
	cfocus       int    // the stop that has the keyboard in the content pane
	stopsSection int    // the section a.stops was worked out for
	fwLoading    bool
	me           netip.Addr // the address this admin is logged in from (unknown = invalid)

	certs        []certs.Cert
	certsErr     error
	certsReady   bool
	certCur      int
	status       map[string]rowStat
	job          *job
	showLog      bool
	follow       bool
	logTop       int
	modal        *modal
	pager        *pager
	editor       *editor
	lg           *logState
	picker       *picker
	form         *form
	selectDomain string
	ns           *newSite // the new-site dialog
	toast        string
	toastTick    int
	servicesRun  bool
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
	samplesMsg  struct {
		rows  []sample.Row
		sar   []sample.SarPoint
		max   int
		first time.Time
	}
	jobMsg   struct{ ev sys.Event }
	editDone struct {
		row       row
		orig, tmp string
		renew     string // cert to renew after the config is applied ("" = none)
		err       error
	}
)

func NewApp(o Opts) *App {
	a := &App{opts: o, src: newSource(o), status: map[string]rowStat{}, services: map[string]string{}}
	a.host, _ = os.Hostname()
	a.setupSkip = map[string]bool{}
	if o.Root == "" && !o.Demo {
		for _, id := range strings.Split(readCfg()["setup_skip"], ",") {
			if id != "" {
				a.setupSkip[id] = true
			}
		}
	}
	a.nerd = loadNerd(o)
	a.refreshCustom()
	setTheme(loadTheme(o))
	if o.Demo {
		a.host = "vps-demo"
		for i := -60; i < 0; i++ {
			a.sample(i)
		}
	}
	a.sample(0)
	a.info = a.src.Info()
	if a.canWrite() {
		a.me = sessionIP()
	}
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
func (a *App) loadSamples() tea.Cmd {
	if a.src.Samples == nil {
		return nil
	}
	return func() tea.Msg {
		since := time.Now().Add(-24 * time.Hour)
		m := samplesMsg{rows: a.src.Samples(since)}
		if a.src.Sar != nil {
			m.sar = a.src.Sar(since, time.Now())
		}
		if a.src.FPMMax != nil {
			m.max = a.src.FPMMax()
		}
		if a.src.FirstSample != nil {
			m.first = a.src.FirstSample()
		}
		return m
	}
}
func (a *App) loadServices() tea.Cmd {
	return func() tea.Msg { return servicesMsg(a.src.Services()) }
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(tickCmd(), a.loadVhosts(), a.loadCerts(), a.loadServices(), a.loadSamples(), setupCheckCmd())
}

// note shows a short, passing message in a floating toast (see toast.go): refusals and plain information.
func (a *App) note(s string) { a.toast, a.toastTick = s, a.tick }

// alert opens a dialog for a message the user has to read: an error or an explanation. Each line is wrapped.
func (a *App) alert(title string, lines ...string) {
	var body []string
	for _, l := range lines {
		body = append(body, wrap(l, 56)...)
	}
	a.modal = &modal{title: title, danger: true, buttons: []string{"OK"}, body: body, pick: func(int) tea.Cmd { return nil }}
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
		if a.editor != nil {
			a.editor.resize(a)
		}
	case tickMsg:
		a.tick++
		for k, st := range a.status {
			if st.kind == statOK && a.tick-st.at >= okFade {
				delete(a.status, k)
			}
		}
		cmds := []tea.Cmd{tickCmd(), a.ensurePHP()} // also reloads after a php.ini save
		if a.tick%8 == 0 {
			a.samples++
			a.sample(a.samples)
		}
		if a.fwStale() {
			cmds = append(cmds, a.loadFirewallQuiet())
		}
		if a.tick%40 == 0 {
			cmds = append(cmds, a.loadServices())
		}
		if a.tick%240 == 0 { // the sampler writes once a minute
			cmds = append(cmds, a.loadSamples())
			if a.hv != nil {
				cmds = append(cmds, a.hv.fetch(a.src))
			}
		}
		if a.lg != nil && a.lg.live && a.section == secLogs && a.tick%logPollEv == 0 {
			cmds = append(cmds, a.pollLogs())
		}
		return a, tea.Batch(cmds...)
	case vhostsMsg:
		a.rows, a.rowsErr, a.rowsReady = m.rows, m.err, true
		if a.lg != nil {
			a.lg.setVhosts(a.rows)
			a.lg.ensureSite()
			a.lg.rebuild()
		}
		a.siteCur = min(a.siteCur, max(0, len(a.rows)-1))
		if a.selectDomain != "" {
			a.siteCur = siteIndex(a.rows, a.selectDomain, a.siteCur)
			a.selectDomain = ""
		}
	case certsMsg:
		a.certs, a.certsErr, a.certsReady = m.list, m.err, true
		a.certCur = min(a.certCur, max(0, len(a.certs)-1))
		return a, a.onFormCerts()
	case setupCheckMsg:
		a.checkSetup(false)
	case servicesMsg:
		a.services = m
	case healthData:
		a.onHealthData(m)
	case phpMsg:
		a.php, a.phpLoading = m.d, false
	case samplesMsg:
		a.hist, a.histSar, a.histMax, a.histFirst = m.rows, m.sar, m.max, m.first
	case healthLogsMsg:
		if a.hv != nil {
			a.toast = ""
			a.pager = &pager{title: m.title, lines: m.lines, raw: true}
		}
	case logsMsg:
		return a, a.onLogs(m)
	case nsSettleMsg:
		if a.ns != nil && m.gen == a.ns.gen {
			a.ns.settle()
		}
		return a, nil
	case jobMsg:
		return a, a.onJob(m.ev)
	case fwMsg:
		a.fwStore(m)
		return a, nil
	case dbMsg:
		a.dbStore(m)
		return a, nil
	case banHistMsg:
		a.onBanDetail(m.ip, func(d *banDetail) { d.recs, d.recsDone = m.recs, true })
		return a, nil
	case banOwnerMsg:
		a.onBanDetail(m.ip, func(d *banDetail) { i := m.info; d.info = &i })
		return a, nil
	case lookupMsg:
		a.onLookup(m)
		return a, nil
	case editDone:
		return a, a.onEdited(m)
	case tea.MouseMsg:
		return a, tea.Batch(a.onMouse(m), a.ensureLogs(), a.ensureFirewall(), a.ensureDatabases(), a.ensurePHP())
	case tea.PasteMsg: // goes the way of typing, under a name no shortcut has
		return a.Update(tea.KeyPressMsg{Code: pasteCode, Text: m.Content})
	case tea.KeyPressMsg:
		if keyName(m) == "f1" && a.modal == nil && a.pager == nil {
			a.openHelp()
			return a, nil
		}
		if md := a.modal; md != nil && len(md.inputs) > 0 {
			switch keyName(m) {
			case "esc", "enter", "tab", "shift+tab", "up", "down", "left", "right", "ctrl+c":
			default: // anything else is typing, unless the buttons have the keyboard or it is a button's alt+letter
				if !md.onBtn && accessKey(keyName(m), md.buttons, false, md.disabled) < 0 {
					md.inputs[md.at], _ = md.inputs[md.at].Update(forInput(m))
					return a, nil
				}
			}
		}
		// the output and progress overlays sit above every dialog (a manual edit keeps its editor open while saving)
		if a.modal == nil && a.pager == nil && !a.showLog && !a.progressUp() && keyName(m) != "ctrl+c" {
			if a.ns != nil {
				return a, a.newSiteKey(m)
			}
			if a.sd != nil {
				return a, a.setupKey(keyName(m))
			}
			if a.hv != nil {
				return a, a.healthKey(keyName(m))
			}
			if a.bd != nil {
				return a, a.bdKey(m)
			}
			if a.dd != nil {
				return a, a.ddKey(m)
			}
			if a.dbd != nil {
				return a, a.dbdKey(m)
			}
			if a.pf != nil {
				return a, a.pfKey(m)
			}
			if a.form != nil {
				return a, a.formKey(m)
			}
			if a.editor != nil {
				return a, a.editorKey(m)
			}
			if a.fwSearching && a.section == secFirewall && a.focus == focusContent {
				return a, a.fwSearchKey(m)
			}
			if a.lg != nil && a.lg.searching && a.section == secLogs && a.focus == focusContent && !a.showLog {
				return a, a.logsSearchKey(m)
			}
		}
		return a, tea.Batch(a.onKey(keyName(m)), a.ensureLogs(), a.ensureFirewall(), a.ensureDatabases(), a.ensurePHP())
	}
	return a, nil
}

// pasteCode marks pasted text travelling as a key press.
const pasteCode rune = 0x10FFFF

// keyName is the key's name for matching shortcuts; pasted text never matches one, whatever it spells.
func keyName(m tea.KeyPressMsg) string {
	if m.Code == pasteCode {
		return "paste"
	}
	return m.String()
}

// forInput is the message a text input should see: pasted text as a paste again.
func forInput(m tea.KeyPressMsg) tea.Msg {
	if m.Code == pasteCode {
		return tea.PasteMsg{Content: m.Text}
	}
	return m
}

func (a *App) busy() bool { return a.job != nil && a.job.running }

func (a *App) canRun() bool   { return a.opts.Demo || a.opts.Root == "" }
func (a *App) canWrite() bool { return a.opts.Demo || (!a.opts.DryRun && a.opts.Root == "") }

// askQuit guards ctrl+c while a job runs; keeping it running is the default.
func (a *App) askQuit() {
	a.modal = &modal{title: "Quit while a job is running?", danger: true, sel: 1, buttons: []string{"Quit anyway", "Keep running"},
		body: []string{
			a.job.title + " hasn't finished.",
			"A config change in progress is rolled back; a database",
			"delete or import carries on unseen. Anything else, such",
			"as certbot, may be left part way.",
		},
		pick: func(i int) tea.Cmd {
			if i == 0 {
				return tea.Quit
			}
			return nil
		}}
}

func (a *App) onKey(k string) tea.Cmd {
	if k == "ctrl+c" {
		if !a.busy() {
			return tea.Quit
		}
		a.askQuit()
		return nil
	}
	if a.modal != nil {
		return a.modalKey(k)
	}
	if a.pager != nil {
		return a.pagerKey(k)
	}
	if a.picker != nil {
		return a.pickerKey(k)
	}
	if a.showLog {
		a.logKey(k)
		return nil
	}
	if a.progressUp() { // the progress dialog says what is going on: its own keys, and the rest do nothing, quietly
		return a.progressKey(k)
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
	case "?":
		a.openHelp()
		return nil
	}
	if a.focus == focusMenu {
		switch k {
		case "up", "k":
			a.section = max(0, a.section-1)
		case "down", "j":
			a.section = min(len(sections)-1, a.section+1)
		case "enter", "right", "l":
			a.focus, a.cfocus = focusContent, 0 // the content pane starts on its first focus stop
		case "I":
			a.openIcons()
		case "T":
			a.openThemes()
		case "S":
			a.checkSetup(true)
		}
		return nil
	}
	if k == "esc" && a.section == secFirewall && a.fwQuery != "" { // esc first drops a Bans filter
		a.clearFwSearch()
		return nil
	}
	if a.section == secDatabases && a.dbPane == 1 && (k == "esc" || k == "left" || k == "h") { // first back to the databases list
		a.dbPane = 0
		return nil
	}
	if k == "esc" || k == "left" || k == "h" {
		a.focus = focusMenu
		return nil
	}
	if a.section == secDatabases && (k == "tab" || k == "shift+tab") { // the Databases screen uses Tab for its two lists
		return a.dbKey(k)
	}
	if k == "tab" || k == "shift+tab" { // between the focus stops of the screen (nothing when it has fewer than two)
		a.cycleStops(k == "shift+tab")
		return nil
	}
	if a.stopArrow(k) { // the arrows also move between the focus stops of the screen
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
		case "space":
			a.askToggle()
		case "enter":
			return a.openForm()
		case "v":
			a.viewConfig()
		case "n":
			return a.openNewSite()
		case "D":
			return a.openDelete()
		case "d":
			a.openDBPicker()
		case "e":
			a.siteExport()
		}
	case secOverview:
		switch k {
		case "enter", "z":
			return a.openHealth()
		case "up", "k":
			a.ovScroll = max(0, a.ovScroll-1)
		case "down", "j":
			a.ovScroll++
		case "pgup", "alt+up":
			a.ovScroll = max(0, a.ovScroll-10)
		case "pgdown", "alt+down":
			a.ovScroll += 10
		case "home", "g", "alt+left":
			a.ovScroll = 0
		case "end", "G", "alt+right":
			a.ovScroll = 100000
		}
	case secCerts:
		return a.certsKey(k)
	case secLogs:
		return a.logsKey(k)
	case secPHP:
		return a.phpKey(k)
	case secFirewall:
		return a.fwKey(k)
	case secDatabases:
		return a.dbKey(k)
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
		return a.run(jobSpec{title: "Dry-run renewal", script: "certbot renew --no-random-sleep-on-renew --dry-run", showLog: true})
	case "t":
		return a.run(jobSpec{title: "Renewal timer", script: "systemctl list-timers certbot-renew.timer --no-pager", showLog: true})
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
	s := "certbot renew --no-random-sleep-on-renew --cert-name " + shq.Quote(name)
	if force {
		s += " --force-renewal"
	}
	s += " && nginx -t && systemctl reload nginx"
	return a.run(jobSpec{title: "Renew " + name, target: name, script: s, okMsg: "Renewed", onOK: func() tea.Cmd { return a.afterRenew(name) }})
}

// afterRenew refreshes cert data (demo has no real certbot, so it patches the fake data instead).
func (a *App) afterRenew(name string) tea.Cmd {
	if a.opts.Demo {
		for i := range a.certs {
			if a.certs[i].Name == name {
				a.certs[i].Days, a.certs[i].Valid = 89, true
				a.certs[i].Expiry = time.Now().AddDate(0, 0, 89).Format("2006-01-02")
			}
		}
		for i := range a.rows {
			if a.rows[i].CertName == name {
				a.rows[i].days = 89
			}
		}
		return nil
	}
	return tea.Batch(a.loadCerts(), a.loadVhosts())
}

func (a *App) run(s jobSpec) tea.Cmd {
	if !a.canRun() {
		a.note("Not available in fixture mode")
		if s.cleanup != nil {
			s.cleanup()
		}
		return nil
	}
	show := s.show
	if show == "" {
		show = s.script
	}
	ch := a.src.Runner.Start(s.script)
	a.job = &job{title: s.title, target: s.target, ch: ch, running: true, lines: []string{"$ " + show, ""}, progress: s.progress, sel: 1, okMsg: s.okMsg, onOK: s.onOK, onFail: s.onFail, afterFail: s.afterFail, cleanup: s.cleanup}
	a.showLog, a.follow = s.showLog, true
	if s.target != "" {
		a.status[s.target] = rowStat{kind: statRunning}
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
		line := clean.Text(ansi.Strip(ev.Line)) // Strip leaves lone control bytes
		j.lines = append(j.lines, line)
		if st, ok := strings.CutPrefix(line, stepMark); ok {
			if j.step != "" {
				j.done = append(j.done, j.step)
			}
			j.step = strings.TrimSpace(st)
		}
		return pump(j.ch)
	}
	j.running, j.err = false, ev.Err
	if ev.Err == nil && j.step != "" {
		j.done, j.step = append(j.done, j.step), ""
	}
	if j.cleanup != nil {
		j.cleanup()
	}
	tail := lastLines(j.lines, 4)
	if ev.Err == nil {
		j.lines = append(j.lines, "", "✔ Finished")
	} else {
		j.lines = append(j.lines, "", "✖ Failed: "+ev.Err.Error())
	}
	if j.target == "" {
		if ev.Err != nil && !a.showLog { // the output is the answer when it is open; otherwise say it failed
			a.alert(j.title+" failed", ev.Err.Error())
		}
		return nil
	}
	if ev.Err == nil {
		a.status[j.target] = rowStat{statOK, j.okMsg + " " + time.Now().Format("15:04"), a.tick}
		if j.onOK != nil {
			return j.onOK()
		}
		return nil
	}
	a.allowPend, a.allowDel, a.banDel = nil, "", "" // a failed save: the faded row goes
	if strings.HasPrefix(j.target, "site:") {
		delete(a.status, j.target) // a failed site change is rolled back: nothing changed, so nothing to show (the dialog says why)
	} else {
		a.status[j.target] = rowStat{statFail, strings.TrimSpace(tail[len(tail)-1]), a.tick}
	}
	if j.onFail != nil {
		j.onFail(j.lines)
	}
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
	if j.afterFail != nil {
		return j.afterFail()
	}
	return nil
}

// ---- site actions ----

func (a *App) askToggle() {
	if len(a.rows) == 0 {
		return
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	r := a.rows[a.siteCur]
	enable := !r.Enabled
	to := nginx.ToggleTarget(r.File, enable)
	verb := map[bool]string{true: "Enable", false: "Disable"}[enable]
	sel := 0
	if !enable {
		sel = 1
	}
	a.modal = &modal{title: verb + " site", danger: !enable, sel: sel, buttons: []string{verb, "Cancel"},
		body: []string{r.Domain, "", "Renames " + nginx.Base(r.File) + " → " + nginx.Base(to), "then tests the nginx config and reloads nginx.", "If the test fails the rename is reverted."},
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			return a.run(jobSpec{title: verb + " " + r.Domain, target: "site:" + r.Domain, okMsg: verb + "d",
				script: nginx.ToggleScript(r.File, enable, nginx.BackupDir),
				show:   "mv " + r.File + " " + to + " && nginx -t && systemctl reload nginx   (backup: " + nginx.BackupDir + ")",
				onOK: func() tea.Cmd {
					if a.opts.Demo {
						for i := range a.rows {
							if a.rows[i].Domain == r.Domain {
								a.rows[i].Enabled, a.rows[i].File = enable, to
							}
						}
						return nil
					}
					return a.loadVhosts()
				}})
		}}
}

func (a *App) viewConfig() {
	if len(a.rows) == 0 {
		return
	}
	r := a.rows[a.siteCur]
	txt, err := a.src.ReadConfig(r.File)
	if err != nil {
		a.alert("Can't open "+nginx.Base(r.File), err.Error())
		return
	}
	a.pager = &pager{title: "Config · " + nginx.Base(r.File), lines: strings.Split(strings.TrimRight(txt, "\n"), "\n"),
		edit: a.startEditor}
}

func (a *App) onEdited(m editDone) tea.Cmd {
	cleanup := func() { os.Remove(m.tmp) }
	if m.err != nil {
		cleanup()
		a.alert("Editor failed", m.err.Error())
		return nil
	}
	b, err := os.ReadFile(m.tmp)
	if err != nil {
		cleanup()
		a.alert("Can't read the edited file", err.Error())
		return nil
	}
	if string(b) == m.orig {
		cleanup()
		a.note("No changes")
		return nil
	}
	r, name := m.row, nginx.Base(m.row.File)
	a.pager = &pager{title: "Review changes · " + name, lines: unifiedDiff(m.orig, string(b), name), diff: true,
		buttons: []string{"Apply", "Discard"}, cancel: cleanup,
		pick: func(i int) tea.Cmd {
			if i != 0 {
				cleanup() // back to the editor (if that's where we came from)
				return nil
			}
			a.form = nil // the editor (if any) stays open until the save succeeds
			script := nginx.ApplyScript(r.File, m.tmp, nginx.BackupDir)
			show := "write " + r.File + " && nginx -t && systemctl reload nginx   (backup: " + nginx.BackupDir + ")"
			if m.renew != "" {
				script += "certbot renew --no-random-sleep-on-renew --cert-name " + shq.Quote(m.renew) + " && nginx -t && systemctl reload nginx\n"
				show += "\n$ certbot renew --no-random-sleep-on-renew --cert-name " + m.renew + " && nginx -t && systemctl reload nginx"
			}
			return a.run(jobSpec{title: "Save " + name, target: "site:" + r.Domain, progress: true, okMsg: "Saved", cleanup: cleanup, script: script, show: show,
				onFail: func(lines []string) {
					if a.editor != nil {
						a.editor.fail(lines)
					}
				},
				onOK: func() tea.Cmd {
					a.editor = nil
					if m.renew != "" {
						return tea.Batch(a.afterRenew(m.renew), a.loadVhosts())
					}
					return a.loadVhosts()
				}})
		}}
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
	if i := accessKey(k, m.buttons, len(m.inputs) == 0 || m.onBtn, m.disabled); i >= 0 { // a button's shortcut letter
		m.sel = i
		a.modal = nil
		return m.pick(i)
	}
	if len(m.inputs) > 0 { // a dialog with fields: the arrows move between fields, the buttons are enter and the mouse
		switch k {
		case "tab", "down":
			m.step(1)
			return nil
		case "shift+tab", "up":
			m.step(-1)
			return nil
		case "left", "right":
			if m.onBtn { // on the buttons the arrows choose between them
				m.moveSel(map[string]int{"left": -1, "right": 1}[k])
			}
			return nil
		case "enter":
			if m.onChip {
				m.chipFill()
				m.onChip = false
				m.focusInput(m.chipAt)
				return nil
			}
			if m.live != nil && m.sel == 0 && !m.live().ready {
				return nil
			}
		}
	}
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

// baseRows is how many body rows a full-screen overlay (output, pager, editor) has before its hint lines are counted.
func (a *App) baseRows() int { return max(3, a.h-chrome-3) }

func (a *App) logRows() int { return a.baseRows() }

// outputHints are the navigation keys of the command output overlay (its Close button is on the right).
func (a *App) outputHints() []hint {
	h := hs("1:↑/↓ scroll", "2:PgUp/PgDn page", "3:g top", "2:G follow")
	if !a.follow {
		h = append(h, hs("1:(paused)")...)
	}
	return h
}

func (a *App) logKey(k string) {
	max0 := max(0, len(a.job.lines)-a.logRows())
	cur := a.logTop
	if a.follow {
		cur = max0
	}
	switch k {
	case "enter", "esc", "o", "q", "c": // enter: Close is drawn focused; c: its letter
		a.showLog = false
		return
	case "up", "k":
		cur--
	case "down", "j":
		cur++
	case "pgup", "alt+up":
		cur -= a.logRows()
	case "pgdown", "space", "alt+down":
		cur += a.logRows()
	case "g", "home", "alt+left":
		cur = 0
	case "G", "end", "alt+right":
		cur = max0
	default:
		return
	}
	cur = min(max(0, cur), max0)
	a.logTop, a.follow = cur, cur == max0
}
