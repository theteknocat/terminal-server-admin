package ui

import (
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/nginx"
)

// Clickable rows carry an invisible tag (id between control characters) in front of their text. The view that built
// the lines calls harvest to strip the tags and learn which screen line holds which id, so a click can be mapped back.
func tag(id int) string { return "\x00" + strconv.Itoa(id) + "\x01" }

func harvest(lines []string) ([]string, map[int]int) {
	z := map[int]int{}
	out := make([]string, len(lines))
	for i, l := range lines {
		if strings.HasPrefix(l, "\x00") {
			if j := strings.Index(l, "\x01"); j > 0 {
				if id, err := strconv.Atoi(l[1:j]); err == nil {
					z[i] = id
				}
				l = l[j+1:]
			}
		}
		out[i] = l
	}
	return out, z
}

// dlg remembers where the top-most dialog was drawn: its screen position, plain text and tagged rows.
type dlg struct {
	x, y  int
	lines []string // plain text of each screen line
	zones map[int]int
}

// labelAt finds which of labels (in order, left to right on one line) lies under column x.
func labelAt(line string, x int, labels []string) int {
	r := []rune(line)
	from := 0
	for i, lb := range labels {
		lr := []rune(strings.TrimSpace(lb))
		at := -1
		for s := from; s+len(lr) <= len(r); s++ {
			if string(r[s:s+len(lr)]) == string(lr) {
				at = s
				break
			}
		}
		if at < 0 {
			return -1
		}
		if x >= at-2 && x < at+len(lr)+2 {
			return i
		}
		from = at + len(lr)
	}
	return -1
}

const wheelStep = 3

var lastClick struct {
	t    time.Time
	x, y int
}

func doubleClick(m tea.MouseMsg) bool {
	d := time.Since(lastClick.t) < 450*time.Millisecond && lastClick.x == m.X && lastClick.y == m.Y
	lastClick.t, lastClick.x, lastClick.y = time.Now(), m.X, m.Y
	if d {
		lastClick.t = time.Time{}
	}
	return d
}

func (a *App) onMouse(m tea.MouseMsg) tea.Cmd {
	wheel := 0
	switch {
	case m.Button == tea.MouseButtonWheelUp && m.Action == tea.MouseActionPress:
		wheel = -1
	case m.Button == tea.MouseButtonWheelDown && m.Action == tea.MouseActionPress:
		wheel = 1
	case (m.Button == tea.MouseButtonWheelLeft || m.Button == tea.MouseButtonWheelRight) && m.Action == tea.MouseActionPress && a.hv != nil:
		// horizontal scrolling (trackpads, tilt wheels, and Shift+wheel on macOS) pans the health view
		return a.healthPan(m.Button == tea.MouseButtonWheelLeft)
	case m.Button == tea.MouseButtonLeft && m.Action == tea.MouseActionPress:
	default:
		return nil
	}
	key := func(up string, down string, n int) tea.Cmd { // wheel as repeated arrow keys
		var cmds []tea.Cmd
		for i := 0; i < n; i++ {
			if wheel < 0 {
				cmds = append(cmds, a.onKey(up))
			} else {
				cmds = append(cmds, a.onKey(down))
			}
		}
		return tea.Batch(cmds...)
	}
	d := a.dlg
	var lx, ly int
	if d != nil {
		lx, ly = m.X-d.x, m.Y-d.y
	}
	inDlg := d != nil && ly >= 0 && ly < len(d.lines) && lx >= 0
	switch {
	case a.modal != nil:
		if wheel == 0 && inDlg {
			if i := labelAt(d.lines[ly], lx, a.modal.buttons); i >= 0 {
				a.modal.sel = i
				return a.modalKey("enter")
			}
		}
		return nil
	case a.picker != nil:
		if wheel != 0 {
			return key("up", "down", 1)
		}
		if inDlg {
			if i, ok := d.zones[ly-1]; ok {
				a.picker.sel = i
				return a.pickerKey("enter")
			}
		}
		return nil
	case a.pager != nil:
		if wheel != 0 {
			var cmd tea.Cmd
			for i := 0; i < wheelStep; i++ {
				if wheel < 0 {
					cmd = a.pagerKey("up")
				} else {
					cmd = a.pagerKey("down")
				}
			}
			return cmd
		}
		if inDlg {
			if i := labelAt(d.lines[ly], lx, a.pagerLabels()); i >= 0 && ly == len(d.lines)-2 {
				a.pager.sel, a.pager.selSet = i, true
				return a.pagerKey("enter")
			}
		}
		return nil
	case a.showLog:
		if inDlg && wheel == 0 && ly == len(d.lines)-2 && labelAt(d.lines[ly], lx, []string{"Close"}) == 0 {
			a.logKey("esc")
			return nil
		}
		if wheel != 0 {
			for i := 0; i < wheelStep; i++ {
				if wheel < 0 {
					a.logKey("up")
				} else {
					a.logKey("down")
				}
			}
		}
		return nil
	case a.progressUp(): // keys only; a click must not reach what is underneath
		return nil
	case a.sd != nil:
		if wheel == 0 && inDlg && ly == len(d.lines)-2 {
			switch labelAt(d.lines[ly], lx, []string{"Apply", "Later", "Skip all"}) {
			case 0:
				return a.setupKey("enter")
			case 1:
				return a.setupKey("esc")
			case 2:
				return a.setupKey("skipall")
			}
		}
		return nil
	case a.hv != nil: // the wheel zooms, with any modifier it pans; the buttons click; the rest does nothing (and does not reach the screen below)
		// over the time axis (marker, dates, cursor info rows; ly counts the frame's top border) it pans: works in every
		// terminal. Elsewhere a modifier pans, when the terminal passes one on (Konsole sends none).
		if r := ly - 1 - a.hv.axisRow; wheel != 0 && inDlg && r >= 0 && r <= 2 || wheel != 0 && (m.Alt || m.Shift || m.Ctrl) {
			return a.healthPan(wheel < 0)
		}
		if wheel < 0 {
			return a.healthKey("+")
		} else if wheel > 0 {
			return a.healthKey("-")
		}
		if inDlg && ly == len(d.lines)-2 {
			switch labelAt(d.lines[ly], lx, hvButtons) {
			case 0:
				return a.healthKey("enter")
			case 1:
				return a.healthKey("t")
			case 2:
				return a.healthKey("c")
			}
		}
		return nil
	case a.editor != nil:
		return a.editorMouse(m, wheel, lx, ly, inDlg)
	case a.ns != nil:
		return a.newSiteMouse(wheel, lx, ly, inDlg)
	case a.bd != nil:
		return a.bdMouse(wheel, lx, ly, inDlg)
	case a.dd != nil:
		return a.ddMouse(wheel, lx, ly, inDlg)
	case a.dbd != nil:
		return a.dbdMouse(wheel, lx, ly, inDlg)
	case a.pf != nil:
		return a.pfMouse(wheel, lx, ly, inDlg)
	case a.form != nil:
		return a.formMouse(wheel, lx, ly, inDlg)
	}
	return a.mainMouse(m, wheel, key)
}

// mainMouse handles the menu and the content pane.
func (a *App) mainMouse(m tea.MouseMsg, wheel int, key func(string, string, int) tea.Cmd) tea.Cmd {
	if m.X < sidebarW { // menu: items sit on screen rows 5..
		if wheel == 0 {
			if i := m.Y - 5; i >= 0 && i < len(sections) && sections[i].ready {
				a.section, a.focus, a.cfocus = i, focusContent, 0
			}
		}
		return nil
	}
	if m.Y < 4 || m.Y >= a.h-footerRows {
		return nil
	}
	if wheel != 0 {
		if a.focus != focusContent {
			a.cfocus = 0
		}
		a.focus = focusContent
		switch a.section {
		case secOverview, secSites, secCerts, secLogs, secPHP, secFirewall, secDatabases:
			if i, ok := a.zones[m.Y-4]; ok && a.section == secDatabases { // the wheel scrolls the list under the pointer
				a.dbPane = 0
				if i >= dbBkTag {
					a.dbPane = 1
				}
			}
			return key("up", "down", wheelStep)
		}
		return nil
	}
	if a.focus != focusContent {
		a.cfocus = 0
	}
	a.focus = focusContent
	i, ok := a.zones[m.Y-4]
	if !ok {
		return nil
	}
	if i < 0 { // the title line of a collapsible box
		if a.section == secFirewall || a.section == secPHP {
			a.cfocus = i
			a.toggleFold(i)
		}
		return nil
	}
	switch a.section {
	case secSites:
		a.siteCur = i
	case secCerts:
		a.certCur = i
	case secDatabases:
		if i >= dbBkTag {
			a.bkCur, a.dbPane = i-dbBkTag, 1
		} else {
			a.dbCur, a.bkCur, a.dbPane = i, 0, 0
		}
	case secLogs:
		if a.lg != nil {
			a.lg.cur = i
		}
	case secFirewall:
		if i >= allowTag {
			a.allowCur, a.cfocus = i-allowTag, stopAllow
			return nil
		}
		a.fwCur, a.cfocus = i, stopBans
	default:
		return nil
	}
	if doubleClick(m) {
		return a.onKey("enter")
	}
	return nil
}

// editorMouse: the wheel moves the cursor, a click puts it under the pointer.
func (a *App) editorMouse(m tea.MouseMsg, wheel, lx, ly int, inDlg bool) tea.Cmd {
	e := a.editor
	b := &e.b
	if wheel != 0 {
		b.vert(wheel * wheelStep)
		return nil
	}
	if inDlg && ly == len(a.dlg.lines)-2 { // the footer's buttons
		labels, _ := editorButtons(a.w - 8)
		keys := map[string]tea.KeyMsg{"Review & save": {Type: tea.KeyCtrlS}, "Find": {Type: tea.KeyCtrlF}, "Replace": {Type: tea.KeyCtrlR}, "Close": {Type: tea.KeyEsc}}
		if i := labelAt(a.dlg.lines[ly], lx, labels); i >= 0 {
			return a.editorKey(keys[labels[i]])
		}
		return nil
	}
	if !inDlg || ly < 1 || ly > e.rows() {
		return nil
	}
	row := b.top + ly - 1
	if row >= len(b.lines) {
		row = len(b.lines) - 1
	}
	numW := len(strconv.Itoa(len(b.lines)))
	vx := lx - 2 - (numW + 1) + b.left // screen column in the text
	r := []rune(b.lines[row])
	col, v := 0, 0
	for col < len(r) {
		w := 1
		if r[col] == '\t' {
			w = tabW - v%tabW
		}
		if v+w > vx {
			break
		}
		v += w
		col++
	}
	b.moveTo(row, col)
	return nil
}

// plain strips a dialog's styling into per-line text.
func plainLines(top string) []string {
	ls := strings.Split(top, "\n")
	for i := range ls {
		ls[i] = ansi.Strip(ls[i])
	}
	return ls
}

func isToggle(s stop) bool {
	return (s >= stopType0 && s < stopType0+stop(len(nginx.Types))) || s == stopCanon0 || s == stopCanon1 || s == stopCanon2 || s == stopRenew
}

var spaceKey = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
var enterKey = tea.KeyMsg{Type: tea.KeyEnter}

func (a *App) formMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	f, d := a.form, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(d.lines[ly], lx, formButtons); i >= 0 && strings.Contains(d.lines[ly], formButtons[0]) {
		f.btn = i
		f.focus = len(f.order) - 1 // the buttons are the last stop
		return a.formKey(enterKey)
	}
	if ly == 1 { // the tab bar
		if i := labelAt(d.lines[ly], lx, tabNames); i >= 0 {
			f.setTab(i)
		}
		return nil
	}
	if id, ok := d.zones[ly-1]; ok {
		for i, s := range f.order {
			if s == stop(id) {
				f.focus = i
				f.syncFocus()
				if isToggle(s) {
					return a.formKey(spaceKey)
				}
			}
		}
	}
	return nil
}

func (a *App) newSiteMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	n, d := a.ns, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(d.lines[ly], lx, newButtons); i >= 0 && strings.Contains(d.lines[ly], newButtons[0]) {
		n.btn = i
		n.focus = len(n.order) - 1
		return a.newSiteKey(enterKey)
	}
	if id, ok := d.zones[ly-1]; ok {
		for i, s := range n.order {
			if s == stop(id) {
				n.focus = i
				n.syncFocus()
				if isToggle(s) {
					return a.newSiteKey(spaceKey)
				}
			}
		}
	}
	return nil
}

func (a *App) pfMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	f, d := a.pf, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(d.lines[ly], lx, phpButtons); i >= 0 && strings.Contains(d.lines[ly], phpButtons[0]) {
		f.sel, f.btn = len(f.fields), i
		return a.pfKey(enterKey)
	}
	if i, ok := d.zones[ly-1]; ok && i < len(f.fields) {
		f.sel = i
		f.focus()
		if f.fields[i].kind == 2 {
			return a.pfKey(spaceKey)
		}
	}
	return nil
}

// healthPan moves the health view's cursor three cells per wheel notch, scrolling the window at its edges (as ←/→ do).
func (a *App) healthPan(back bool) tea.Cmd {
	k := "right"
	if back {
		k = "left"
	}
	for i := 0; i < 3; i++ {
		a.healthKey(k)
	}
	return nil
}
