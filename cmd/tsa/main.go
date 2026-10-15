package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/ui"
)

const version = "0.1.0"

func main() {
	root := flag.String("root", "", "use a fixture dir instead of the live system")
	demo := flag.Bool("demo", false, "fake data and fake command output, for judging the UI")
	dry := flag.Bool("dry-run", false, "never write anything")
	ver := flag.Bool("version", false, "print version")
	flag.Parse()
	if *ver {
		fmt.Println("tsa", version)
		return
	}
	if os.Geteuid() != 0 && *root == "" && !*dry && !*demo {
		fmt.Fprintln(os.Stderr, "tsa must run as root (sudo tsa), or use --dry-run / --root DIR / --demo")
		os.Exit(1)
	}
	if _, err := tea.NewProgram(ui.NewApp(ui.Opts{Root: *root, DryRun: *dry, Demo: *demo}), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
