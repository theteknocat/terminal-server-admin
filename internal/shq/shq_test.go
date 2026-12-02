package shq

import (
	"os/exec"
	"testing"
)

// Each value must come back from a real sh unchanged, not just look quoted.
func TestQuoteRoundTrip(t *testing.T) {
	for _, in := range []string{"plain", "", "it's", "a b", "$(touch x)", "`id`", "a\nb", `\`, "'; rm -rf / #", "*", "-n"} {
		out, err := exec.Command("sh", "-c", "printf %s "+Quote(in)).Output()
		if err != nil || string(out) != in {
			t.Errorf("Quote(%q): sh gave %q (%v)", in, out, err)
		}
	}
}
