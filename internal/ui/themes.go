package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"

	tea "github.com/charmbracelet/bubbletea"
)

// palette is one colour scheme: every colour the UI uses, in the order of the c* variables in theme.go.
type palette struct {
	name                                                                                string
	accent, green, amber, red, purple, cyan, mute, text, selBg, panel, track, dark, dim string
	pill, pillFg, faint, errBg                                                          string
}

// themes are the built-in schemes (all dark); the first is the default.
var themes = []palette{
	{"Tokyo Night", "#7aa2f7", "#9ece6a", "#e0af68", "#f7768e", "#bb9af7", "#7dcfff", "#565f89", "#c0caf5", "#283457", "#1f2335", "#2a2f45", "#1a1b26", "#3b4261", "#3b4261", "#a9b1d6", "#8089b0", "#4a2a3a"},
	{"Gruvbox", "#83a598", "#b8bb26", "#fabd2f", "#fb4934", "#d3869b", "#8ec07c", "#928374", "#ebdbb2", "#504945", "#32302f", "#3c3836", "#282828", "#665c54", "#665c54", "#d5c4a1", "#a89984", "#5a2a2a"},
	{"Nord", "#88c0d0", "#a3be8c", "#ebcb8b", "#bf616a", "#b48ead", "#8fbcbb", "#616e88", "#d8dee9", "#434c5e", "#3b4252", "#3b4252", "#2e3440", "#4c566a", "#4c566a", "#d8dee9", "#8f9bb3", "#4a3040"},
	{"Solarized", "#268bd2", "#859900", "#b58900", "#dc322f", "#6c71c4", "#2aa198", "#657b83", "#93a1a1", "#0f4c5c", "#073642", "#0b3b47", "#002b36", "#586e75", "#586e75", "#eee8d5", "#839496", "#4a2a2f"},
	{"Dracula", "#bd93f9", "#50fa7b", "#f1fa8c", "#ff5555", "#ff79c6", "#8be9fd", "#6272a4", "#f8f8f2", "#44475a", "#303341", "#383a4a", "#282a36", "#4d5170", "#44475a", "#d6d6e0", "#a0a4c0", "#5a2a3a"},
	{"Everforest", "#7fbbb3", "#a7c080", "#dbbc7f", "#e67e80", "#d699b6", "#83c092", "#859289", "#d3c6aa", "#475258", "#343f44", "#3d484d", "#2d353b", "#4f585e", "#4f585e", "#d3c6aa", "#9da9a0", "#4c3743"},
	{"GitHub Dark", "#58a6ff", "#3fb950", "#d29922", "#f85149", "#bc8cff", "#39c5cf", "#6e7681", "#c9d1d9", "#1b2a40", "#161b22", "#21262d", "#0d1117", "#30363d", "#30363d", "#c9d1d9", "#8b949e", "#4a1e22"},
	{"Monokai", "#66d9ef", "#a6e22e", "#e6db74", "#f92672", "#ae81ff", "#a1efe4", "#75715e", "#f8f8f2", "#49483e", "#31322c", "#3e3d32", "#272822", "#5b5a4e", "#5b5a4e", "#d6d6c8", "#a6a58f", "#4d2336"},
	{"One Dark", "#61afef", "#98c379", "#e5c07b", "#e06c75", "#c678dd", "#56b6c2", "#5c6370", "#abb2bf", "#3e4451", "#2c313a", "#353b45", "#282c34", "#4b5263", "#4b5263", "#c8ccd4", "#828997", "#4a2d33"},
	{"Twilight", "#7587a6", "#8f9d6a", "#cda869", "#cf6a4c", "#9b859d", "#afc4db", "#5f5a60", "#e6e1dc", "#313131", "#1c1c1d", "#262626", "#141414", "#403d40", "#403d40", "#c9c3bd", "#8a8587", "#3d2420"},
	{"Catppuccin", "#89b4fa", "#a6e3a1", "#f9e2af", "#f38ba8", "#cba6f7", "#89dceb", "#6c7086", "#cdd6f4", "#3b3d52", "#252536", "#313244", "#1e1e2e", "#45475a", "#45475a", "#bac2de", "#9399b2", "#4a2a3a"},
}

// themesDir holds custom schemes, one JSON file each: {"name": "My scheme", "colors": {"accent": "#7aa2f7", ...}}.
// Colours left out fall back to Tokyo Night. Keys: accent green amber red purple cyan mute text selbg panel track dark dim pill pillfg faint errbg.
const themesDir = "/etc/tsa/themes"

// custom are the schemes found in themesDir (read at start-up and whenever the picker opens).
var custom []palette

// field is the colour a key names in the palette, nil for an unknown key.
func (p *palette) field(key string) *string {
	return map[string]*string{"accent": &p.accent, "green": &p.green, "amber": &p.amber, "red": &p.red, "purple": &p.purple,
		"cyan": &p.cyan, "mute": &p.mute, "text": &p.text, "selbg": &p.selBg, "panel": &p.panel, "track": &p.track, "dark": &p.dark,
		"dim": &p.dim, "pill": &p.pill, "pillfg": &p.pillFg, "faint": &p.faint, "errbg": &p.errBg}[strings.ToLower(key)]
}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// loadCustom reads every *.json in dir. A bad file is skipped and described in problems, so one typo never hides the rest.
func loadCustom(dir string) (found []palette, problems []string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		base := filepath.Base(f)
		b, err := os.ReadFile(f)
		var in struct {
			Name   string            `json:"name"`
			Colors map[string]string `json:"colors"`
		}
		if err == nil {
			err = json.Unmarshal(b, &in)
		}
		p := themes[0]
		p.name = strings.TrimSpace(in.Name)
		switch {
		case err != nil:
			problems = append(problems, base+": "+err.Error())
			continue
		case p.name == "":
			problems = append(problems, base+`: missing "name"`)
			continue
		case slices.ContainsFunc(themes, func(t palette) bool { return strings.EqualFold(t.name, p.name) }):
			problems = append(problems, base+": the name "+p.name+" is built in")
			continue
		}
		ok := true
		for k, v := range in.Colors {
			if c := p.field(k); c == nil {
				problems, ok = append(problems, base+": unknown colour "+k), false
			} else if !hexColour.MatchString(v) {
				problems, ok = append(problems, fmt.Sprintf("%s: %s must look like #rrggbb, not %q", base, k, v)), false
			} else {
				*c = v
			}
		}
		if ok {
			found = append(found, p)
		}
	}
	return found, problems
}

// refreshCustom rereads the custom schemes; fixture and demo runs have none.
func (a *App) refreshCustom() (problems []string) {
	custom = nil
	if a.persists() {
		custom, problems = loadCustom(themesDir)
	}
	return problems
}

// curTheme is the name of the scheme in use.
var curTheme = themes[0].name

// setTheme points the colour variables at the named scheme; an unknown name leaves the default.
func setTheme(name string) {
	p := themes[0]
	for _, t := range append(slices.Clone(themes), custom...) {
		if t.name == name {
			p = t
		}
	}
	curTheme = p.name
	c := func(s string) lipgloss.Color { return lipgloss.Color(s) }
	cAccent, cGreen, cAmber, cRed, cPurple, cCyan = c(p.accent), c(p.green), c(p.amber), c(p.red), c(p.purple), c(p.cyan)
	cMute, cText, cSelBg, cPanel, cTrack, cDark, cDim = c(p.mute), c(p.text), c(p.selBg), c(p.panel), c(p.track), c(p.dark), c(p.dim)
	cPill, cPillFg, cFaint, cErrBg = c(p.pill), c(p.pillFg), c(p.faint), c(p.errBg)
}

// readCfg reads the key=value lines of the settings file (missing file: empty).
func readCfg() map[string]string {
	m := map[string]string{}
	b, _ := os.ReadFile(configPath)
	for _, ln := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(ln), "="); ok {
			m[k] = v
		}
	}
	return m
}

// saveCfg sets one key in the settings file, keeping the others.
func (a *App) saveCfg(key, val, what string) {
	if !a.persists() {
		return
	}
	m := readCfg()
	m[key] = val
	var s string
	for _, k := range []string{"icons", "theme"} {
		if v, ok := m[k]; ok {
			s += k + "=" + v + "\n"
		}
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err == nil {
		err = os.WriteFile(configPath, []byte(s), 0o644)
		if err != nil {
			a.note("Could not save the " + what + " choice: " + err.Error())
		}
	}
}

func loadTheme(o Opts) string {
	if o.Demo || o.Root != "" {
		return themes[0].name
	}
	return readCfg()["theme"]
}

// openThemes asks which colour scheme to use; moving over a name shows it at once, esc puts the old one back.
func (a *App) openThemes() {
	old := curTheme
	if problems := a.refreshCustom(); len(problems) > 0 {
		a.note("Custom themes skipped: " + strings.Join(problems, "; "))
	}
	names := make([]string, 0, len(themes)+len(custom))
	for _, t := range append(slices.Clone(themes), custom...) {
		names = append(names, t.name)
	}
	sort.Strings(names) // listed alphabetically; themes[0] stays the default
	sel := slices.Index(names, old)
	a.picker = &picker{title: "Colour scheme", items: names, sel: max(sel, 0),
		moved: func(i int) { setTheme(names[i]) },
		onEsc: func() { setTheme(old) },
		pick: func(i int) tea.Cmd {
			setTheme(names[i])
			a.saveCfg("theme", names[i], "colour scheme")
			return nil
		}}
}
