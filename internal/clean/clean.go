// Package clean makes text from outside tsa safe to draw in a terminal.
package clean

import "strings"

// Text replaces control characters, so a log line or a registry record can't send escape sequences to the terminal.
// Tabs and newlines stay; bytes that aren't valid UTF-8 become U+FFFD.
func Text(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && r != '\n' && (r < 0x20 || r >= 0x7f && r <= 0x9f) {
			return '\uFFFD'
		}
		return r
	}, s)
}
