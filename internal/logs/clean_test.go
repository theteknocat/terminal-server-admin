package logs

import (
	"strings"
	"testing"
)

// Every parser must hand the screen text with no escape bytes, whichever field a client put them in.
func TestParsersStripControlBytes(t *testing.T) {
	evil := "\x1b]52;c;aGk=\x07"
	for name, c := range map[string]struct {
		parse func(string) (Entry, bool)
		line  string
	}{
		"access":  {ParseAccess, `203.0.113.9 - - [02/Nov/2026:22:29:43 -0600] "GET /` + evil + ` HTTP/2.0" 404 5 "` + evil + `" "` + evil + `"`},
		"error":   {ParseError, `2026/11/02 22:29:42 [error] 1#1: *1 open() "/` + evil + `" failed, client: 203.0.113.9, server: example.com, request: "GET /` + evil + ` HTTP/1.1", referrer: "` + evil + `"`},
		"fpm":     {ParseFPM, "[01-Nov-2026 00:00:00] WARNING: " + evil},
		"certbot": {ParseCertbot, "2026-11-01 04:16:52,541:DEBUG:certbot.main:" + evil},
	} {
		e, ok := c.parse(c.line)
		if !ok {
			t.Fatalf("%s: not parsed", name)
		}
		if all := strings.Join([]string{e.Raw, e.Path, e.Msg, e.Request, e.Referer, e.Agent}, " "); strings.ContainsAny(all, "\x1b\x07") {
			t.Errorf("%s: control bytes survived: %q", name, all)
		}
	}
}
