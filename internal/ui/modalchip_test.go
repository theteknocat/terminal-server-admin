package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
)

func TestModalChipFocusCycle(t *testing.T) {
	m := &modal{inputs: []textinput.Model{textinput.New(), textinput.New()}, chip: "My IP", chipAt: 0}
	m.focusInput(0)
	type st struct {
		at        int
		chip, btn bool
	}
	// tab: Address -> chip -> Note -> buttons -> Address
	want := []st{{0, true, false}, {1, false, false}, {1, false, true}, {0, false, false}}
	for i, w := range want {
		m.step(1)
		if (st{m.at, m.onChip, m.onBtn}) != w {
			t.Fatalf("tab %d: at=%d chip=%v btn=%v, want %+v", i, m.at, m.onChip, m.onBtn, w)
		}
	}
	m.step(-1) // shift+tab from Address wraps to the buttons
	if !m.onBtn {
		t.Fatal("back from Address should reach the buttons")
	}
	m.step(-1)
	m.step(-1) // Note -> chip
	if !m.onChip || m.at != 0 {
		t.Fatalf("back to the chip: at=%d chip=%v", m.at, m.onChip)
	}
	m.step(-1) // chip -> Address
	if m.onChip || m.at != 0 {
		t.Fatalf("back to Address: at=%d chip=%v", m.at, m.onChip)
	}
}

func TestModalDisabledButtonTakesNoFocus(t *testing.T) {
	ready := false
	m := &modal{inputs: []textinput.Model{textinput.New()}, buttons: []string{"Allow", "Cancel"}, live: func() ckResult { return ckResult{ready: ready} }}
	m.focusInput(0)
	m.step(1) // Address -> buttons
	if !m.onBtn || m.sel != 1 {
		t.Fatalf("disabled Allow: focus should land on Cancel, got btn=%v sel=%d", m.onBtn, m.sel)
	}
	m.moveSel(-1)
	if m.sel != 1 {
		t.Fatalf("arrows must skip the disabled button, sel=%d", m.sel)
	}
	m.step(1) // back to the address: enter means Allow again
	if m.sel != 0 {
		t.Fatalf("sel should reset to 0 in the fields, got %d", m.sel)
	}
	ready = true
	m.step(1)
	if m.sel != 0 {
		t.Fatalf("enabled Allow is focusable, sel=%d", m.sel)
	}
}
