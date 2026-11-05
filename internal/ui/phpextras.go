package ui

import (
	"regexp"
	"strings"

	"tsa/internal/nginx"
)

// phpIni returns the server-wide PHP values (php.ini), the defaults a site falls back to.
func (a *App) phpIni() nginx.PHPIni {
	if a.src.PHPIni == nil {
		return nginx.ParsePHPIni()
	}
	return a.src.PHPIni()
}

// phpExtras adds what saving a PHP site may need beyond its vhost: the managed defaults file (nginx's body limit follows
// php.ini) and the PHP_VALUE line in the snippet its type includes. The snippet is shared, so it waits until every other
// vhost that includes it defines the variable (otherwise nginx -t fails for them).
func (a *App) phpExtras(f *form, p *nginx.Plan) {
	if !f.phpSite() {
		return
	}
	cur, err := a.src.ReadFile(nginx.DefaultsPath)
	p.NeedDefaults(cur, err == nil, a.phpIni().PostMB())

	final := nginx.ParseSettings(p.Final)
	typ := final.Type
	if typ == "" {
		typ = final.HandType
	}
	if !nginx.PHPType(typ) {
		return
	}
	path := nginx.SnippetPath(typ)
	body, err := a.src.ReadFile(path)
	if err != nil || !nginx.LacksPHPParam(body) {
		return
	}
	inc := regexp.MustCompile(`(?m)^\s*include\s+` + regexp.QuoteMeta(path) + `\s*;`)
	var waiting []string
	for _, r := range a.rows {
		if r.File == f.row.File {
			continue
		}
		if c, err := a.src.ReadConfig(r.File); err == nil && inc.MatchString(c) && !nginx.ParseSettings(c).PHPFence {
			waiting = append(waiting, r.Domain)
		}
	}
	if len(waiting) > 0 {
		p.EditDeferred = nginx.Base(path) + ": " + strings.Join(waiting, ", ")
		return
	}
	p.NeedSnippetEdit(path, body)
}
