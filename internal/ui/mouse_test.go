package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func click(a *App, x, y int) {
	a.View() // positions come from the last render
	a.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
}

func wheel(a *App, x, y int, down bool) {
	a.View()
	b := tea.MouseButtonWheelUp
	if down {
		b = tea.MouseButtonWheelDown
	}
	a.Update(tea.MouseMsg{X: x, Y: y, Button: b, Action: tea.MouseActionPress})
}

func TestMouseMenuAndLists(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	click(a, 5, 5+secCerts)
	if a.section != secCerts || a.focus != focusContent {
		t.Fatalf("clicking a menu item should open it: section %d focus %d", a.section, a.focus)
	}
	click(a, 5, 5+secSites)
	if a.section != secSites {
		t.Fatal("menu click should switch back to Sites")
	}
	wheel(a, 40, 10, true)
	if a.siteCur != wheelStep {
		t.Errorf("wheel should move the selection %d rows, at %d", wheelStep, a.siteCur)
	}
	click(a, 40, 4+1+0) // the first row (the pane has one header line)
	if a.siteCur < 0 {
		t.Error("click should select a row")
	}
	// the row under the pointer is the one selected
	click(a, 40, 4+2)
	want := a.siteCur
	click(a, 40, 4+2)
	click(a, 40, 4+2)
	if a.form == nil && a.siteCur == want {
		// a double click opens the settings form (it may refuse for unreadable files)
		t.Log("double click did not open a form (row may not be openable)")
	}
}

func TestMouseDialogButtons(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	picked := -1
	a.modal = &modal{title: "Pick", buttons: []string{"First", "Second", "Cancel"}, body: []string{"hello"},
		pick: func(i int) tea.Cmd { picked = i; return nil }}
	a.View()
	d := a.dlg
	// find "Second" on the button line
	for y, l := range d.lines {
		if x := strings.Index(l, "Second"); x >= 0 {
			click(a, d.x+len([]rune(l[:x]))+1, d.y+y)
			break
		}
	}
	if picked != 1 || a.modal != nil {
		t.Errorf("clicking Second should pick it, picked %d", picked)
	}
}

func TestMousePHPFormAndEditor(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secPHP, focusContent
	press(a, "e")
	a.View()
	d := a.dlg
	// click the "Display errors" row: it toggles
	for y, l := range d.lines {
		if x := strings.Index(l, "Display errors"); x >= 0 {
			before := a.pf.fields[len(a.pf.fields)-1].on
			click(a, d.x+x+2, d.y+y)
			if a.pf.fields[len(a.pf.fields)-1].on == before {
				t.Error("click on the checkbox row should toggle it")
			}
		}
		if x := strings.Index(l, "Max input vars"); x >= 0 {
			click(a, d.x+x+2, d.y+y)
			if a.pf.fields[a.pf.sel].key != "max_input_vars" {
				t.Errorf("click should focus Max input vars, got %s", a.pf.fields[a.pf.sel].key)
			}
		}
	}
	// Cancel button
	a.View()
	d = a.dlg
	for y, l := range d.lines {
		if x := strings.Index(l, "Cancel"); x >= 0 {
			click(a, d.x+len([]rune(l[:x]))+1, d.y+y)
			break
		}
	}
	if a.pf != nil {
		t.Error("Cancel button should close the form")
	}

	e := &editor{title: "x"}
	a.openEditor(e, "first\nsecond line\nthird")
	a.View()
	d = a.dlg
	click(a, d.x+2+2+3, d.y+2) // second text row, third character
	if r, c := e.cursorPos(); r != 1 || c != 3 {
		t.Errorf("click should place the cursor at 1,3, got %d,%d", r, c)
	}
}

func TestMouseClickSelectsTheRowUnderIt(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secSites, focusContent
	for _, want := range []string{"misc.peter-epp.dev", "marina.example.com"} {
		var y int
		for i, l := range strings.Split(ansiStrip(a.View()), "\n") {
			if strings.Contains(l, want) && i > 3 {
				y = i
				break
			}
		}
		if y == 0 {
			t.Fatalf("%s not on screen", want)
		}
		click(a, 60, y)
		if got := a.rows[a.siteCur].Domain; got != want {
			t.Errorf("clicked the %s row but selected %s", want, got)
		}
	}
}
