package ui

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/nginx"
)

// phpData is what the PHP Settings screen shows.
type phpData struct {
	version string
	exts    []string
	vals    map[string]string
	files   int // ini files read besides php.ini
}

type phpKey struct{ key, def string }

// phpGroups are the php.ini values worth seeing at a glance; def is PHP's own default for a key no ini file sets.
var phpGroups = []struct {
	name string
	keys []phpKey
}{
	{"Limits", []phpKey{{"memory_limit", "128M"}, {"upload_max_filesize", "2M"}, {"post_max_size", "8M"}, {"max_file_uploads", "20"},
		{"max_execution_time", "30"}, {"max_input_time", "-1"}, {"max_input_vars", "1000"}}},
	{"Errors and logging", []phpKey{{"error_reporting", "E_ALL"}, {"display_errors", "1"}, {"log_errors", "1"}, {"error_log", "none"}}},
	{"Behaviour", []phpKey{{"date.timezone", "UTC"}, {"default_charset", "UTF-8"}, {"short_open_tag", "1"}, {"expose_php", "1"},
		{"allow_url_fopen", "1"}, {"file_uploads", "1"}}},
	{"Sessions", []phpKey{{"session.save_handler", "files"}, {"session.save_path", "none"}, {"session.gc_maxlifetime", "1440"}}},
	{"OPcache", []phpKey{{"opcache.enable", "1"}, {"opcache.memory_consumption", "128"}, {"opcache.validate_timestamps", "1"}, {"opcache.revalidate_freq", "2"}}},
}

func (a *App) loadPHP() { a.php = readPHP(a.src) }

type phpMsg struct{ d *phpData }

// ensurePHP starts reading PHP's settings off the UI thread (it runs php twice) when the screen needs them.
func (a *App) ensurePHP() tea.Cmd {
	if a.section != secPHP || a.php != nil || a.phpLoading {
		return nil
	}
	a.phpLoading = true
	src := a.src
	return func() tea.Msg { return phpMsg{readPHP(src)} }
}

func readPHP(src Source) *phpData {
	d := &phpData{}
	if src.PHPInfo != nil {
		d.version, d.exts = src.PHPInfo()
	}
	if src.PHPFiles != nil {
		texts := src.PHPFiles()
		d.vals = nginx.ParseIniValues(texts...)
		d.files = max(0, len(texts)-1)
	}
	return d
}

func (a *App) phpLines(w, h int) []string {
	d := a.php
	if d == nil {
		l := make([]string, max(1, h))
		msg := fg(cAccent).Render(a.spinner()) + fg(cText).Render("  Reading PHP settings…")
		l[len(l)/2] = strings.Repeat(" ", max(0, (w-lipgloss.Width(msg))/2)) + msg
		return l
	}
	ver := "PHP not found"
	if d.version != "" {
		ver = "PHP " + d.version
	}
	cs := []card{{"PHP", true, func(int) []string {
		return []string{fg(cAccent).Bold(true).Render(ver) + fg(cMute).Render(fmt.Sprintf("   php-fpm · /etc/php.ini + %d in /etc/php.d", d.files))}
	}}}
	for _, g := range phpGroups {
		g := g
		cs = append(cs, card{g.name, false, func(in int) []string {
			var l []string
			for _, k := range g.keys {
				v, ok := d.vals[k.key]
				val := fg(cText).Render(v)
				if !ok {
					val = fg(cMute).Render(k.def + "  (default)")
				} else if v == "" {
					val = fg(cMute).Render("(empty)")
				}
				l = append(l, fg(cFaint).Render(pad(k.key, 29))+val)
			}
			return l
		}})
	}
	cs = append(cs, card{fmt.Sprintf("Extensions (%d)", len(d.exts)), false, func(in int) []string {
		return a.pills(d.exts, in)
	}})
	l := a.layoutBoxes(w, cs)
	if over := len(l) - h; over > 0 {
		a.phpScroll = min(a.phpScroll, over)
		return l[a.phpScroll : a.phpScroll+h]
	}
	a.phpScroll = 0
	return l
}

func (a *App) phpKey(k string) tea.Cmd {
	switch k {
	case "up", "k":
		a.phpScroll = max(0, a.phpScroll-1)
	case "down", "j":
		a.phpScroll++
	case "pgup", "alt+up":
		a.phpScroll = max(0, a.phpScroll-10)
	case "pgdown", "alt+down":
		a.phpScroll += 10
	case "home", "g", "alt+left":
		a.phpScroll = 0
	case "end", "G", "alt+right":
		a.phpScroll = 100000
	case "enter", " ":
		a.toggleFold(-2)
	case "r":
		a.php = nil
	case "e":
		return a.openPHPForm()
	}
	return nil
}

// sortedExts normalises `php -m` output into a sorted, de-duplicated list of module names.
func sortedExts(out string) []string {
	seen := map[string]bool{}
	var r []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "[") || seen[l] {
			continue
		}
		seen[l] = true
		r = append(r, l)
	}
	sort.Slice(r, func(i, j int) bool { return strings.ToLower(r[i]) < strings.ToLower(r[j]) })
	return r
}

// pills draws names as rounded tags, several to a line. With Nerd Fonts the ends are real half circles (powerline
// glyphs); without them the tags are plain shaded blocks.
func (a *App) pills(names []string, w int) []string {
	var l []string
	line, lw := "", 0
	for _, n := range names {
		var p string
		pw := len([]rune(n)) + 2
		body := lipgloss.NewStyle().Background(cPill).Foreground(cPillFg).Render(" " + n + " ")
		if a.nerd {
			end := lipgloss.NewStyle().Foreground(cPill)
			p = end.Render("\ue0b6") + lipgloss.NewStyle().Background(cPill).Foreground(cPillFg).Render(n) + end.Render("\ue0b4")
		} else {
			p = body
		}
		if line != "" && lw+1+pw > w {
			l = append(l, line)
			line, lw = "", 0
		}
		if line != "" {
			line, lw = line+" ", lw+1
		}
		line, lw = line+p, lw+pw
	}
	if line != "" {
		l = append(l, line)
	}
	return l
}
