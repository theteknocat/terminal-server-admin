package ui

import (
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// nerdIcons are Nerd Font glyphs for the menu sections, in the order of `sections`: dashboard, globe, lock, PHP, list, shield.
var nerdIcons = []string{"", "", "", "", "", ""}

// iconsPath is where the choice is kept (one admin, one server: not per user).
const iconsPath = "/etc/tsa/config"

// persists reports whether settings may be written: not in demo or fixture mode.
func (a *App) persists() bool { return !a.opts.Demo && a.opts.Root == "" }

func loadNerd(o Opts) bool {
	if o.Demo || o.Root != "" {
		return false
	}
	b, err := os.ReadFile(iconsPath)
	return err == nil && strings.Contains(string(b), "icons=nerd")
}

func (a *App) icon(i int) string {
	if a.nerd {
		return nerdIcons[i]
	}
	return sections[i].icon
}

func (a *App) saveNerd() {
	if !a.persists() {
		return
	}
	v := "plain"
	if a.nerd {
		v = "nerd"
	}
	if err := os.MkdirAll(filepath.Dir(iconsPath), 0o755); err == nil {
		err = os.WriteFile(iconsPath, []byte("icons="+v+"\n"), 0o644)
		if err != nil {
			a.note("Could not save the icon choice: " + err.Error())
		}
	}
}

// openIcons asks which icon set to use, previewing both.
func (a *App) openIcons() {
	row := func(name string, glyph func(i int) string) string {
		s := name
		for i := range sections {
			s += "  " + glyph(i)
		}
		return s
	}
	sel := 0
	if a.nerd {
		sel = 1
	}
	a.modal = &modal{title: "Icons", sel: sel, buttons: []string{"Conventional", "Nerd Font", "Cancel"},
		body: []string{
			row("Conventional  ", func(i int) string { return sections[i].icon }),
			row("Nerd Font     ", func(i int) string { return nerdIcons[i] }),
			"",
			"If the Nerd Font row shows boxes or question marks,",
			"your terminal font doesn't have them: keep Conventional.",
		},
		pick: func(i int) tea.Cmd {
			if i < 2 {
				a.nerd = i == 1
				a.saveNerd()
			}
			return nil
		}}
}

// Nerd Font versions of the status marks, used wherever the text has the conventional ones.
var nerdMarks = strings.NewReplacer("✔", "\uf00c", "✖", "\uf00d", "⚠", "\uf071")

// nm swaps the conventional status marks for Nerd Font ones when those are enabled.
func (a *App) nm(s string) string {
	if a.nerd {
		return nerdMarks.Replace(s)
	}
	return s
}

var nerdServices = map[string]string{"nginx": "\uf233", "php-fpm": "\ue73d", "mariadb": "\uf1c0", "docker": "\uf1b3", "fail2ban": "\uf132", "certbot-renew.timer": "\uf021"}

// tabIcons are the site form's tabs: Site, PHP, Certificate.
var tabIcons = []string{"\uf0ac", "\ue73d", "\uf023"}

// svcMark is a service's status marker: its own icon (coloured by state) with Nerd Fonts, else the plain dot.
func (a *App) svcMark(unit, plain string) string {
	if i, ok := nerdServices[unit]; ok && a.nerd {
		return i
	}
	return plain
}
