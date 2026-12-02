package sys

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
)

// Event is one line of output, or the final Done event carrying the exit error.
type Event struct {
	Line string
	Done bool
	Err  error
}

// Runner starts a shell script and streams its merged stdout/stderr. The channel closes after Done.
type Runner interface {
	Start(script string) <-chan Event
}

// Exec runs scripts for real. The app itself runs as root, so no sudo is involved.
type Exec struct{}

func (Exec) Start(script string) <-chan Event {
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		pr, pw, err := os.Pipe()
		if err != nil {
			ch <- Event{Done: true, Err: err}
			return
		}
		cmd := exec.Command("sh", "-c", script)
		cmd.Stdout, cmd.Stderr = pw, pw
		cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1") // certbot is Python: without this its output arrives only at exit
		if err := cmd.Start(); err != nil {
			pw.Close()
			pr.Close()
			ch <- Event{Done: true, Err: err}
			return
		}
		pw.Close() // child holds its own copy; reader sees EOF when it exits
		r := bufio.NewReaderSize(pr, 64*1024)
		for {
			b, more, err := r.ReadLine()
			if err != nil {
				break
			}
			l := string(b)
			for more && err == nil { // keep the first 64 KB of an over-long line, drop the rest, keep the script running
				_, more, err = r.ReadLine()
			}
			if i := strings.LastIndex(l, "\r"); i >= 0 { // progress lines overwrite themselves
				l = l[i+1:]
			}
			ch <- Event{Line: l}
		}
		pr.Close()
		ch <- Event{Done: true, Err: cmd.Wait()}
	}()
	return ch
}
