package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCustom(t *testing.T) {
	d := t.TempDir()
	w := func(name, body string) { os.WriteFile(filepath.Join(d, name), []byte(body), 0o644) }
	w("ok.json", `{"name":"Mine","colors":{"accent":"#112233"}}`)
	w("badhex.json", `{"name":"Bad","colors":{"accent":"red"}}`)
	w("badkey.json", `{"name":"Key","colors":{"nope":"#112233"}}`)
	w("clash.json", `{"name":"nord"}`)
	w("syntax.json", `{`)
	found, problems := loadCustom(d)
	if len(found) != 1 || found[0].name != "Mine" || found[0].accent != "#112233" || found[0].text != themes[0].text {
		t.Fatalf("found %+v", found)
	}
	if len(problems) != 4 {
		t.Fatalf("problems %v", problems)
	}
}
