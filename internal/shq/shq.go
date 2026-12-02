// Package shq quotes values for the shell scripts tsa builds and runs as root.
package shq

import "strings"

// Quote wraps s in single quotes for sh, so it is one literal word whatever it contains.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
