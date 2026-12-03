package clean

import "testing"

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"plain é ✔\ttab\nline": "plain é ✔\ttab\nline",
		"\x1b]52;c;aGk=\x07":   "\uFFFD]52;c;aGk=\uFFFD",
		"a\rb\x00c\x7f":        "a\uFFFDb\uFFFDc\uFFFD",
		"\u009b31m":            "\uFFFD31m", // C1 CSI, encoded
		"\x9b31m":              "\uFFFD31m", // and as a bare byte
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}
