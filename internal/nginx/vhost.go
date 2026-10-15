// Package nginx reads vhost files. Line/regex based on purpose: it only understands this
// server's known patterns; anything else is shown raw, never rewritten.
package nginx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Vhost struct {
	File     string // path as found on disk
	Domain   string // first server_name of the TLS block (or first block)
	Names    []string
	Enabled  bool
	Type     string // static | php | proxy | redirect | unknown
	Webroot  string
	CertName string // letsencrypt live dir name, "" if no TLS
	Err      error  // unreadable etc.; other fields are best effort
}

var (
	reName    = regexp.MustCompile(`(?m)^\s*server_name\s+([^;]+);`)
	reRoot    = regexp.MustCompile(`(?m)^\s*root\s+([^;]+);`)
	reCert    = regexp.MustCompile(`(?m)^\s*ssl_certificate\s+/etc/letsencrypt/live/([^/]+)/`)
	reInclude = regexp.MustCompile(`(?m)^\s*include\s+(/etc/nginx/snippets/[^;]+);`)
)

// List parses every *.conf and *.conf.disabled in <root>/etc/nginx/vhosts.d.
// root is "" for the live system, or a fixture dir.
func List(root string) ([]Vhost, error) {
	dir := filepath.Join(root, "/etc/nginx/vhosts.d")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Vhost
	for _, e := range ents {
		n := e.Name()
		enabled := strings.HasSuffix(n, ".conf")
		if !enabled && !strings.HasSuffix(n, ".conf.disabled") {
			continue
		}
		out = append(out, parse(root, filepath.Join(dir, n), enabled))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out, nil
}

func parse(root, path string, enabled bool) Vhost {
	v := Vhost{File: path, Enabled: enabled, Type: "unknown"}
	b, err := os.ReadFile(path)
	if err != nil {
		v.Err = err
		if errors.Is(err, fs.ErrPermission) {
			v.Err = errors.New("needs root to read")
		}
		v.Domain = strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".disabled"), ".conf")
		return v
	}
	s := string(b)
	// Prefer the TLS server block for facts; fall back to the whole file.
	if i := strings.Index(s, "listen 443"); i >= 0 {
		s = s[strings.LastIndex(s[:i], "server {"):]
	}
	if m := reName.FindStringSubmatch(s); m != nil {
		v.Names = strings.Fields(m[1])
		v.Domain = v.Names[0]
		for _, n := range v.Names { // prefer the bare name over www.
			if !strings.HasPrefix(n, "www.") {
				v.Domain = n
				break
			}
		}
	}
	if m := reRoot.FindStringSubmatch(s); m != nil {
		v.Webroot = strings.TrimSpace(m[1])
	}
	if m := reCert.FindStringSubmatch(s); m != nil && v.Domain != "_" { // "_" serves the default cert; probing it is meaningless
		v.CertName = m[1]
	}
	v.Type = classify(root, s)
	return v
}

func classify(root, s string) string {
	// Snippets (e.g. drupal.conf) can carry the fastcgi_pass.
	all := s
	for _, m := range reInclude.FindAllStringSubmatch(s, -1) {
		if b, err := os.ReadFile(filepath.Join(root, m[1])); err == nil {
			all += string(b)
		}
	}
	switch {
	case strings.Contains(all, "proxy_pass"):
		return "proxy"
	case strings.Contains(all, "fastcgi_pass"):
		return "php"
	case !strings.Contains(s, "root ") && strings.Contains(s, "return 301"):
		return "redirect"
	case strings.Contains(s, "root "):
		return "static"
	}
	return "unknown"
}
