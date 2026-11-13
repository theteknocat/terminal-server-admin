package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/nginx"
	"tsa/internal/sample"
)

// Setup: things tsa uses that the server may not have yet (the health recorder, a persistent journal, request timings and
// the site in the access log). After the first screen is drawn, anything missing is listed in one dialog; ticked items are
// applied, the rest are remembered as declined (setup_skip in /etc/tsa/config) and the menu key S brings them back.
// Nothing here is required: every screen copes with an item being absent.

// SetupState is what the server has now.
type SetupState struct {
	Journal   bool            // the journal lives only in RAM and nobody chose that
	Timer     string          // sample.TimerState: ok, missing, stale, off
	Installed bool            // this copy is /usr/local/bin/tsa, which the timer runs
	Format    nginx.LogFormat // the access log format in nginx.conf
}

type setupItem struct {
	id, title string
	body      []string
	act       bool // can be ticked; otherwise it is only information
	declined  bool // declined earlier (shown only when the menu key asked for everything)
}

type setupDlg struct {
	items  []setupItem
	on     map[string]bool
	cur    int  // index into items (always an actionable one)
	review bool // opened by the menu key, not at launch
	onBtn  bool // the keyboard is on the buttons
	btn    int  // which one
}

type setupCheckMsg struct{}

func setupCheckCmd() tea.Cmd {
	return tea.Tick(700*time.Millisecond, func(time.Time) tea.Msg { return setupCheckMsg{} }) // after the first screen is up
}

func realSetup(root string) SetupState {
	exe, _ := os.Executable()
	conf, _ := os.ReadFile(filepath.Join(root, nginxConf))
	return SetupState{Journal: sample.JournalNeeded(root), Timer: sample.TimerState(root), Installed: sample.Installed(exe), Format: nginx.ParseLogFormat(string(conf))}
}

// setupItems lists what is missing. Declined items are left out unless all is set.
func (a *App) setupItems(st SetupState, all bool) []setupItem {
	var out []setupItem
	add := func(it setupItem) {
		if it.act && a.setupSkip[it.id] {
			if !all {
				return
			}
			it.declined = true
		}
		out = append(out, it)
	}
	if st.Journal {
		add(setupItem{id: "journal", act: true, title: "Keep the system log across reboots",
			body: []string{"Makes the systemd journal persistent (200 MB, 30 days) through /etc/systemd/journald.conf.d/tsa.conf, then restarts journald.",
				"Without it a reboot or crash erases the kernel and service log, including OOM kills."}})
	}
	switch {
	case st.Timer == "missing" && st.Installed:
		add(setupItem{id: "timer", act: true, title: "Record server health every minute",
			body: []string{"Installs a systemd timer that runs tsa --sample: load, memory, php-fpm, web traffic, MariaDB, and a snapshot when something goes wrong.",
				"Without it the Health card and its history stay empty."}})
	case st.Timer == "stale" && st.Installed:
		add(setupItem{id: "timer", act: true, title: "Update the health recording timer",
			body: []string{"The timer's unit files differ from this version's; they are rewritten and the timer restarted.", "Samples already taken are kept."}})
	case st.Timer == "missing":
		out = append(out, setupItem{id: "timer-info", title: "Health recording needs the installed copy",
			body: []string{"This is not /usr/local/bin/tsa, which the timer runs. Install this build there and start tsa from it to set the recorder up."}})
	}
	f := st.Format
	switch {
	case f.Found && !f.Known:
		out = append(out, setupItem{id: "logformat-info", title: "The nginx access log format is custom",
			body: []string{"tsa reads nginx's standard format, so it cannot add the site and request time itself. Add \"$host\" $request_time $upstream_response_time to the end of log_format main by hand if you want them."}})
	case f.Found && f.Known && !f.Host && f.Times:
		out = append(out, setupItem{id: "logformat-info", title: "The access log has timings but no site",
			body: []string{"tsa cannot add \"$host\" after them; put \"$host\" before $request_time in log_format main by hand."}})
	case f.Found && f.Known && (!f.Host || !f.Times):
		var parts []string
		if !f.Host {
			parts = append(parts, `"$host" (which site a request was for)`)
		}
		if !f.Times {
			parts = append(parts, "$request_time $upstream_response_time (how long it took)")
		}
		add(setupItem{id: "logformat", act: true, title: "Record more in the nginx access log",
			body: []string{"Appends " + strings.Join(parts, " and ") + " to log_format main in " + nginxConf + ". You see the diff first; nginx is tested and reloaded, and the old file is backed up.",
				"Without them shared logs lack site names and slow requests can't be told from fast ones. Older log lines stay readable."}})
	}
	return out
}

func actionable(items []setupItem) (n int) {
	for _, it := range items {
		if it.act {
			n++
		}
	}
	return
}

// checkSetup looks at the server once the UI is up. It always keeps the state (screens show "not set up" notes from it)
// and opens the dialog when something can be set up, nothing else is in the way and writing is allowed.
func (a *App) checkSetup(review bool) {
	if a.src.Setup == nil {
		return
	}
	st := a.src.Setup()
	a.setup = st
	items := a.setupItems(st, review)
	if review {
		if len(items) == 0 {
			a.note("Everything tsa uses is in place")
			return
		}
	} else if actionable(items) == 0 || !a.canWrite() || a.overlayUp() {
		return
	}
	d := &setupDlg{items: items, on: map[string]bool{}, review: review}
	for _, it := range items {
		if it.act && !it.declined {
			d.on[it.id] = true
		}
	}
	d.cur = -1
	for i, it := range items {
		if it.act {
			d.cur = i
			break
		}
	}
	a.sd = d
}

// overlayUp is true while something is open over the screen or a job runs.
func (a *App) overlayUp() bool {
	return a.modal != nil || a.pager != nil || a.picker != nil || a.hv != nil || a.sd != nil || a.editor != nil || a.form != nil ||
		a.pf != nil || a.dd != nil || a.dbd != nil || a.bd != nil || a.ns != nil || a.showLog || a.progressUp() || a.busy()
}

func (a *App) setupKey(k string) tea.Cmd {
	d := a.sd
	labels := []string{"Apply", "Later", "Skip all"}
	if d.review {
		labels = []string{"Apply", "Close", "Skip all"}
	}
	move := func(dir int) {
		for i := d.cur + dir; i >= 0 && i < len(d.items); i += dir {
			if d.items[i].act {
				d.cur = i
				return
			}
		}
	}
	if i := accessKey(k, labels, true, nil); i >= 0 {
		k = [...]string{"enter", "esc", "skipall"}[i]
		d.onBtn = false
	}
	last := d.cur
	for i, it := range d.items {
		if it.act {
			last = i
		}
	}
	act := [...]string{"enter", "esc", "skipall"}
	switch {
	case d.onBtn && (k == "enter" || k == " "):
		k = act[d.btn]
	case d.onBtn && (k == "left" || k == "h" || k == "shift+tab"):
		if d.btn == 0 && k == "shift+tab" {
			d.onBtn = false
		} else {
			d.btn = (d.btn + len(labels) - 1) % len(labels)
		}
		return nil
	case d.onBtn && (k == "right" || k == "l" || k == "tab"):
		d.btn = (d.btn + 1) % len(labels)
		return nil
	case d.onBtn && (k == "up" || k == "k"):
		d.onBtn = false
		return nil
	case !d.onBtn && (k == "tab" || k == "down" && d.cur == last || k == "j" && d.cur == last):
		d.onBtn, d.btn = true, 0
		return nil
	case !d.onBtn && k == "shift+tab":
		d.onBtn, d.btn = true, len(labels)-1
		return nil
	}
	switch k {
	case "up", "k":
		move(-1)
	case "down", "j":
		move(1)
	case " ", "x":
		if d.cur >= 0 {
			id := d.items[d.cur].id
			d.on[id] = !d.on[id]
		}
	case "esc", "q":
		a.sd = nil
	case "skipall":
		a.sd = nil
		for _, it := range d.items {
			if it.act {
				a.setupSkip[it.id] = true
			}
		}
		a.saveSkip()
		a.note("Skipped. Press S in the menu to set these up later")
	case "enter":
		return a.setupApply(d)
	}
	return nil
}

func (a *App) saveSkip() {
	var ids []string
	for id, v := range a.setupSkip {
		if v {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	a.saveCfg("setup_skip", strings.Join(ids, ","), "setup choice")
}

func (a *App) setupApply(d *setupDlg) tea.Cmd {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	var steps []string
	self, _ := os.Executable()
	q := "'" + strings.ReplaceAll(self, "'", `'\''`) + "'"
	for _, it := range d.items {
		if !it.act {
			continue
		}
		a.setupSkip[it.id] = !d.on[it.id] // unticked = declined; ticked clears an earlier decline
		if !d.on[it.id] {
			continue
		}
		switch it.id {
		case "journal":
			steps = append(steps, "echo '"+stepMark+"Persistent journal'; "+q+" --setup-journal")
		case "timer":
			steps = append(steps, "echo '"+stepMark+"Health recording timer'; "+q+" --install-sample")
		}
	}
	a.saveSkip()
	a.sd = nil
	formatNext := func() tea.Cmd {
		a.setup = a.src.Setup() // refresh what screens know
		return nil
	}
	if d.on["logformat"] {
		formatNext = func() tea.Cmd {
			a.setup = a.src.Setup()
			if a.job != nil && a.job.progress { // the diff is the next thing to look at; the steps above are done
				a.job.dismissed = true
				a.note("Done. Now the log format:")
			}
			return a.askLogFormat()
		}
	}
	if len(steps) == 0 {
		return formatNext()
	}
	return a.run(jobSpec{title: "Set up tsa", target: "setup", okMsg: "Set up", progress: true,
		script: "set -e\n" + strings.Join(steps, "\n"),
		show:   "set up " + fmt.Sprint(len(steps)) + " item(s)",
		onOK:   formatNext})
}

func (a *App) setupView() string {
	d := a.sd
	ow := min(a.w-8, 92)
	oh := a.h - chrome
	iw := ow - 4
	title := "Set up tsa"
	var intro string
	if d.review {
		intro = "Everything tsa can set up. Declined items are unticked."
	} else {
		intro = "Some things tsa uses are not in place yet. Tick what to set up; unticked items are remembered as declined (press S in the menu to review them)."
	}
	var head []string
	head = append(head, "")
	for _, l := range wrap(intro, iw-2) {
		head = append(head, " "+fg(cText).Render(l))
	}
	head = append(head, "")
	build := func(full bool) []string {
		l := append([]string(nil), head...)
		for i, it := range d.items {
			box, tc := "  ", fg(cMute)
			switch {
			case it.act:
				mark := "[ ]"
				if d.on[it.id] {
					mark = "[x]"
				}
				box, tc = mark, fg(cText).Bold(true)
				if i == d.cur {
					box, tc = fg(cAccent).Render(mark), fg(cAccent).Bold(true)
				}
			default:
				box = fg(cMute).Render("ℹ ")
			}
			t := it.title
			if it.declined {
				t += "  (declined)"
			}
			sel := " "
			if i == d.cur {
				sel = fg(cAccent).Render("▸")
			}
			l = append(l, sel+box+" "+tc.Render(t))
			if full || i == d.cur || !it.act {
				for _, b := range it.body {
					for _, w := range wrap(b, iw-8) {
						l = append(l, "      "+fg(cMute).Render(w))
					}
				}
			}
			l = append(l, "")
		}
		return l
	}
	lines := build(true)
	if len(lines) > oh-3 { // too tall: only the item under the cursor keeps its text
		lines = build(false)
	}
	labels := []string{"Apply", "Later", "Skip all"}
	if d.review {
		labels[1] = "Close"
	}
	for len(lines) < oh-3 {
		lines = append(lines, "")
	}
	sel := -1
	hints := hs("1:↑/↓ choose", "1:space tick", "1:tab buttons")
	if d.onBtn {
		sel = d.btn
		hints = hs("1:←/→ choose", "1:enter press", "1:tab next")
	}
	lines = append(lines[:min(len(lines), oh-3)], footerRow(iw, hints, buttonRow(labels, nil, sel, nil, nil)))
	for i, l := range lines {
		lines[i] = fitW(l, iw)
	}
	h := min(oh, len(lines)+2)
	return frame(title, lines, ow, h, cAccent, cAccent)
}
