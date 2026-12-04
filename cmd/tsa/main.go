package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"tsa/internal/db"
	"tsa/internal/nginx"
	"tsa/internal/sample"
	"tsa/internal/ui"
)

// version is shown by --version and at the foot of the menu; set at build time with -ldflags "-X main.version=..." if wanted.
var version = "0.10.0"

func main() {
	root := flag.String("root", "", "use a fixture dir instead of the live system")
	demo := flag.Bool("demo", false, "fake data and fake command output, for judging the UI")
	dry := flag.Bool("dry-run", false, "never write anything")
	color := flag.String("color", "auto", "auto | truecolor | 256")
	ver := flag.Bool("version", false, "print version")
	smp := flag.Bool("sample", false, "record one health sample (for the systemd timer) and exit")
	snap := flag.Bool("snapshot", false, "write a health snapshot now (processes, 5xx, logs) and print its path")
	setupJ := flag.Bool("setup-journal", false, "make the system journal persistent now (200 MB, 30 days) so crashes and OOM kills survive a reboot")
	instSmp := flag.Bool("install-sample", false, "install and start the systemd timer that runs --sample every minute")
	rmSmp := flag.Bool("remove-sample", false, "stop and remove that timer (collected samples stay)")
	flag.Parse()
	opts := applyColor(*color)
	ui.Version = version
	if *ver {
		fmt.Println("tsa", version)
		return
	}
	// these commands exist to write, so there is no honest dry or fake run of them
	if (*dry || *demo) && (*smp || *snap || *setupJ || *instSmp || *rmSmp) {
		fmt.Fprintln(os.Stderr, "tsa: --sample, --snapshot, --setup-journal, --install-sample and --remove-sample write to the system; they can't be combined with --dry-run or --demo")
		os.Exit(2)
	}
	if *smp {
		db.Sweep(filepath.Join(*root, "/var/backups/db"), time.Now())         // tsa's own dumps live 24 h
		nginx.PruneBackups(filepath.Join(*root, nginx.BackupDir), time.Now()) // config backups 30 d (newest kept), deleted vhosts 90 d
		if *root == "" {
			db.SweepDownloads(db.DownloadDirsFile, time.Now()) // and so do the copies staged for download
		}
		if _, err := sample.Run(sample.Default(*root), time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "tsa --sample:", err)
			os.Exit(1)
		}
		return
	}
	if os.Geteuid() != 0 && *root == "" && !*dry && !*demo {
		// re-exec through sudo: same tty, sudo prompts for the password itself, tsa never sees it
		self, err := os.Executable()
		sudo, err2 := exec.LookPath("sudo")
		if err != nil || err2 != nil {
			fmt.Fprintln(os.Stderr, "tsa must run as root (sudo tsa), or use --dry-run / --root DIR / --demo")
			os.Exit(1)
		}
		acc := lipgloss.NewStyle().Foreground(lipgloss.Color("#7aa2f7")).Bold(true)
		dim := lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89"))
		fmt.Fprintf(os.Stderr, "\n  %s %s  %s\n  %s\n\n", acc.Render("tsa"), dim.Render("v"+version), dim.Render("terminal server admin"),
			lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68")).Render("🔒 root needed: sudo will ask for your password"))
		err = syscall.Exec(sudo, append([]string{"sudo", self}, os.Args[1:]...), os.Environ())
		fmt.Fprintln(os.Stderr, "sudo failed:", err)
		os.Exit(1)
	}
	if *snap {
		if os.Geteuid() != 0 && *root == "" {
			fmt.Fprintln(os.Stderr, "tsa --snapshot needs root (sudo tsa --snapshot)")
			os.Exit(1)
		}
		p, err := sample.TakeNow(sample.Default(*root), time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, "tsa --snapshot:", err)
			os.Exit(1)
		}
		fmt.Println(p)
		return
	}
	if *setupJ {
		if os.Geteuid() != 0 && *root == "" {
			fmt.Fprintln(os.Stderr, "tsa --setup-journal needs root (sudo tsa --setup-journal)")
			os.Exit(1)
		}
		did, err := sample.SetupJournal(*root, os.Stdout)
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "tsa:", err)
			os.Exit(1)
		case !did:
			fmt.Println("nothing to do: the journal is already persistent, set up by hand, or switched off (/etc/tsa/journal-off)")
		}
		return
	}
	if *instSmp || *rmSmp {
		fn := sample.Install
		if *rmSmp {
			fn = sample.Remove
		}
		if err := fn(*root, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "tsa:", err)
			os.Exit(1)
		}
		return
	}
	if _, err := tea.NewProgram(ui.NewApp(ui.Opts{Root: *root, DryRun: *dry, Demo: *demo}), opts...).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// applyColor picks the colour depth. SSH rarely forwards COLORTERM, so auto-detection under-reports
// truecolor and the palette gets crushed into 256 colours; xterm-256color-class terminals are
// treated as truecolor unless told otherwise.
func applyColor(mode string) []tea.ProgramOption {
	force := func(p colorprofile.Profile) []tea.ProgramOption { return []tea.ProgramOption{tea.WithColorProfile(p)} }
	switch mode {
	case "truecolor":
		return force(colorprofile.TrueColor)
	case "256":
		return force(colorprofile.ANSI256)
	}
	t := os.Getenv("TERM")
	ct := os.Getenv("COLORTERM")
	if ct == "truecolor" || ct == "24bit" || t == "xterm-256color" || t == "xterm-kitty" || t == "alacritty" ||
		strings.HasSuffix(t, "-direct") || strings.HasPrefix(t, "foot") || strings.HasPrefix(t, "wezterm") {
		return force(colorprofile.TrueColor)
	}
	return nil
}
