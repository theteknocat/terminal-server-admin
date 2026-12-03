package sample

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Linux niceness belongs to a thread, so it has to hold across the sleeps and thread hops of the work that follows.
func TestLowerPriorityReachesLaterCommands(t *testing.T) {
	nice := func() string {
		out, err := exec.Command("nice").Output()
		if err != nil {
			t.Skip("no nice command")
		}
		return strings.TrimSpace(string(out))
	}
	if nice() != "0" {
		t.Skip("the tests are already niced")
	}
	bad := make(chan int)
	go func() { // its own goroutine: the lowered thread goes away with it
		n := 0
		lowerPriority(5)
		stop := make(chan struct{})
		for i := 0; i < 8; i++ { // other work, so the scheduler has reasons to move us
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
				}
			}()
		}
		for i := 0; i < 40; i++ {
			time.Sleep(time.Millisecond)
			if nice() != "5" {
				n++
			}
		}
		close(stop)
		bad <- n
	}()
	if n := <-bad; n > 0 {
		t.Errorf("%d of 40 commands ran at normal priority", n)
	}
}
