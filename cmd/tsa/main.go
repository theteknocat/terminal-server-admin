package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tsa/internal/ui"
)

// version is shown by --version and at the foot of the menu; set at build time with -ldflags "-X main.version=..." if wanted.
var version = "0.3.0"

func main() {
	root := flag.String("root", "", "use a fixture dir instead of the live system")
	demo := flag.Bool("demo", false, "fake data and fake command output, for judging the UI")
	dry := flag.Bool("dry-run", false, "never write anything")
	color := flag.String("color", "auto", "auto | truecolor | 256")
	ver := flag.Bool("version", false, "print version")
	flag.Parse()
	applyColor(*color)
	ui.Version = version
	if *ver {
		fmt.Println("tsa", version)
		return
	}
	if os.Geteuid() != 0 && *root == "" && !*dry && !*demo {
		fmt.Fprintln(os.Stderr, "tsa must run as root (sudo tsa), or use --dry-run / --root DIR / --demo")
		os.Exit(1)
	}
	if _, err := tea.NewProgram(ui.NewApp(ui.Opts{Root: *root, DryRun: *dry, Demo: *demo}), tea.WithAltScreen(), tea.WithMouseCellMotion()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// applyColor picks the colour depth. SSH rarely forwards COLORTERM, so auto-detection under-reports
// truecolor and the palette gets crushed into 256 colours; xterm-256color-class terminals are
// treated as truecolor unless told otherwise.
func applyColor(mode string) {
	switch mode {
	case "truecolor":
		lipgloss.SetColorProfile(termenv.TrueColor)
	case "256":
		lipgloss.SetColorProfile(termenv.ANSI256)
	default:
		t := os.Getenv("TERM")
		ct := os.Getenv("COLORTERM")
		if ct == "truecolor" || ct == "24bit" || t == "xterm-256color" || t == "xterm-kitty" || t == "alacritty" ||
			strings.HasSuffix(t, "-direct") || strings.HasPrefix(t, "foot") || strings.HasPrefix(t, "wezterm") {
			lipgloss.SetColorProfile(termenv.TrueColor)
		}
	}
}
