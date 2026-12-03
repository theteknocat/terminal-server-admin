package nginx

import (
	"errors"
	"fmt"
	"strings"

	"tsa/internal/shq"
)

// NewSpec is what the new-site wizard collects. Everything else comes from the same conventions as
// add-site.sh and the settings form: port-80 ACME block, HTTPS block with the shared ssl snippet and HSTS,
// the site type as a fenced snippet include, and the canonical redirect as a separate fenced server block.
type NewSpec struct {
	Domain    string
	Docroot   string // absolute
	Type      string // one of Types
	Canonical string // "both", "apex" or "www"; only used for a two-label domain ("" = apex, add-site.sh's default)
	MaxUpload string // "" = nginx default
}

// NewPlan is a new site ready to be written.
type NewPlan struct {
	File, Docroot, Acme string
	CertName            string
	Names               []string // certbot -d list
	Stage, Final        string   // HTTP-only vhost, then the full vhost
	Snippet             string   // snippet to create from a template ("" = none needed)
	SnippetBody         string
	DefaultsBody        string // content for DefaultsPath when a PHP site needs nginx's default body limit file ("" = none)
}

// BuildNewSite produces the vhost for a new site. The final config is a plain skeleton run through Apply,
// so it is exactly what the settings form would produce and later edit (fences, header comment, redirect block).
// vhostsDir is the directory the vhost file goes in; exists reports whether a snippet file exists (nil = assume so).
func BuildNewSite(s NewSpec, vhostsDir string, exists func(path string) bool) (NewPlan, error) {
	if !reDomain.MatchString(s.Domain) {
		return NewPlan{}, fmt.Errorf("domain %q: use lowercase letters, digits, dots and hyphens, e.g. example.com", s.Domain)
	}
	if !reDocroot.MatchString(s.Docroot) || strings.Contains(s.Docroot, "..") || len(s.Docroot) < 2 {
		return NewPlan{}, fmt.Errorf("docroot %q: use an absolute path with letters, digits and _ . / - only", s.Docroot)
	}
	if !has(Types, s.Type) {
		return NewPlan{}, fmt.Errorf("unknown site type %q", s.Type)
	}
	st := Settings{Type: s.Type, MaxUpload: s.MaxUpload, Logs: true}
	if PHPType(s.Type) { // a PHP site keeps its limits in the php fence, and nginx's body limit follows them
		st.PHP = &PHPValues{Upload: SizeToMB(s.MaxUpload)}
		st.MaxUpload = ""
	}
	if err := validate(st); err != nil {
		return NewPlan{}, err
	}
	names := []string{s.Domain}
	if strings.Count(s.Domain, ".") == 1 { // www only for a two-label domain, as in the form
		names = append(names, "www."+s.Domain)
		st.Canonical = s.Canonical
		if st.Canonical == "" {
			st.Canonical = "apex"
		}
	} else if s.Canonical != "" && s.Canonical != "both" {
		return NewPlan{}, errors.New("a subdomain has no www name to redirect")
	}
	p := NewPlan{File: strings.TrimRight(vhostsDir, "/") + "/" + s.Domain + ".conf", Docroot: s.Docroot, CertName: s.Domain, Names: names, Acme: s.Docroot + "/acme-challenge"}
	n := strings.Join(names, " ")
	port80 := "server {\n    listen 80;\n    server_name " + n + ";\n\n" +
		"    location ^~ /.well-known/acme-challenge/ {\n        root " + p.Acme + ";\n        allow all;\n    }\n\n" +
		"    location / {\n        return 301 https://$host$request_uri;\n    }\n}\n"
	p.Stage = port80
	live := "/etc/letsencrypt/live/" + s.Domain + "/"
	skel := port80 + "\nserver {\n    listen 443 ssl http2;\n    server_name " + n + ";\n    root " + s.Docroot + ";\n\n" +
		"    ssl_certificate         " + live + "fullchain.pem;\n    ssl_certificate_key     " + live + "privkey.pem;\n    ssl_trusted_certificate " + live + "chain.pem;\n\n" +
		"    include " + SnippetsDir + "/ssl.conf;\n\n" +
		"    add_header Strict-Transport-Security \"max-age=31536000; includeSubDomains\" always;\n}\n"
	final, err := Apply(skel, st)
	if err != nil {
		return NewPlan{}, err
	}
	p.Final = final
	if exists != nil && !exists(SnippetPath(s.Type)) {
		body := SnippetTemplate(s.Type)
		if body == "" {
			return NewPlan{}, fmt.Errorf("snippet %s doesn't exist on this server and there is no template for it", SnippetPath(s.Type))
		}
		p.Snippet, p.SnippetBody = SnippetPath(s.Type), body
	}
	return p, nil
}

// NewSiteScript creates the site as one transaction, after add-site.sh:
//
//	create the webroot (+ acme-challenge, only if missing) -> HTTP-only vhost -> nginx -t -> reload
//	-> certbot dry run -> certbot issue -> snippet (if missing) -> full vhost -> nginx -t -> reload
//
// Any failure removes the new vhost (and a snippet this run created), reloads if the remaining config is valid,
// and exits non-zero. Directories it created are left in place: they are empty and harmless.
func NewSiteScript(p NewPlan, finalTmp, stageTmp, snippetTmp string) string {
	var b strings.Builder
	b.WriteString("set -e\nF=" + shq.Quote(p.File) + "\nR=" + shq.Quote(p.Docroot) + "\nA=" + shq.Quote(p.Acme) + "\nS=" + shq.Quote(stageTmp) + "\nN=" + shq.Quote(finalTmp) + "\n")
	b.WriteString("SN=" + shq.Quote(p.Snippet) + "\nSNT=" + shq.Quote(snippetTmp) + "\nCREATED=\nB=" + shq.Quote(BackupDir) + "\nDF=" + shq.Quote(DefaultsPath) + "\nDFNEW=\nDFBK=\n")
	d := ""
	for _, n := range p.Names {
		d += " -d " + shq.Quote(n)
	}
	cb := "certbot certonly --non-interactive --webroot -w " + shq.Quote(p.Acme) + " --cert-name " + shq.Quote(p.CertName) + d
	b.WriteString(`if [ -e "$F" ] || [ -e "$F.disabled" ]; then echo "refusing: $F (or its .disabled twin) already exists"; exit 1; fi
echo "▸ Creating the site folders"
if [ ! -d "$R" ]; then install -d -m 755 -o webuser -g webuser "$R"; echo "Created $R"; fi
if [ ! -d "$A" ]; then install -d -m 755 -o webuser -g webuser "$A"; echo "Created $A"; fi
echo "▸ Setting up the HTTP site"
` + guard(`  echo "Removing the new vhost"
  rm -f "$F"
  if [ -n "$CREATED" ]; then rm -f "$SN"; fi
  if [ -n "$DFNEW" ]; then rm -f "$DF"; elif [ -n "$DFBK" ]; then cp -p "$DFBK" "$DF"; fi
  if nginx -t; then systemctl reload nginx; fi
  echo "Cleaned up (webroot directories, if any were created, are left in place)"`) + `install -m 644 "$S" "$F"
echo "Wrote the HTTP-only vhost $F"
if nginx -t; then systemctl reload nginx && echo "nginx reloaded"; else echo "nginx -t failed"; restore; exit 1; fi
echo "▸ Checking the certificate (dry run)"
if ! ` + cb + ` --dry-run; then echo "Dry run failed: no certificate was issued"; restore; exit 1; fi
echo "▸ Issuing the certificate"
if ! ` + cb + `; then echo "Certificate issuance failed"; restore; exit 1; fi
if [ -n "$SN" ] && [ ! -e "$SN" ]; then CREATED=1; cat "$SNT" > "$SN"; chmod 644 "$SN"; echo "Created snippet $SN"; fi
echo "▸ Writing the HTTPS site"
` + extrasScript(p.DefaultsBody, "") + `cat "$N" > "$F"
echo "Wrote the full vhost $F"
echo "▸ Testing and reloading nginx"
if ! nginx -t; then echo "nginx -t failed"; restore; exit 1; fi
systemctl reload nginx
ARMED=
echo "nginx reloaded"
`)
	return b.String()
}
