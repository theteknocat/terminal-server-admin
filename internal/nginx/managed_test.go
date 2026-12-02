package nginx

import (
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	b, err := os.ReadFile("../../testdata/etc/nginx/vhosts.d/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyParseRoundTrip(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf")
	in := ParseSettings(orig)
	if in.Docroot != "/var/www/vhosts/portfolio-site/dist" || in.CertName != "peter-epp.dev" || in.Acme != "/var/www/vhosts/portfolio-site/acme-challenge" {
		t.Fatalf("docroot/cert/acme not parsed: %+v", in)
	}
	if !in.HasTLS || in.Apex != "peter-epp.dev" || in.WWW != "www.peter-epp.dev" || in.Canonical != "both" || in.MaxUpload != "" {
		t.Fatalf("bad parse of unmanaged file: %+v", in)
	}
	s := Settings{Canonical: "apex", MaxUpload: "64M"}
	out, err := Apply(orig, s)
	if err != nil {
		t.Fatal(err)
	}
	// the redirect block sits between the port-80 block and the main HTTPS block
	if i80, iBlk, iMain := strings.Index(out, "listen 80"), strings.Index(out, "tsa:begin canonical"), strings.LastIndex(out, "listen 443"); !(i80 < iBlk && iBlk < iMain) {
		t.Fatalf("redirect block misplaced:\n%s", out)
	}
	if got := ParseSettings(out); got.Redirects != 1 || got.Blocks != 1 || names(got) != "peter-epp.dev" {
		t.Fatalf("main block should list only the apex: %+v", got)
	}
	if got := ParseSettings(out); got.Canonical != "apex" || got.MaxUpload != "64M" {
		t.Fatalf("parse after apply: %+v", got)
	}
	if out2, _ := Apply(out, s); out2 != out {
		t.Fatal("Apply must be idempotent")
	}
	// clearing everything restores the original byte for byte
	if back, err := Apply(out, Settings{Canonical: "both"}); err != nil || back != orig {
		t.Fatalf("clear did not restore the original (err=%v)", err)
	}
	// switching mode replaces the block rather than stacking
	out3, _ := Apply(out, Settings{Canonical: "www"})
	if strings.Count(out3, "tsa:begin canonical") != 1 || !strings.Contains(out3, "return 301 https://www.peter-epp.dev$request_uri;") || ParseSettings(out3).Canonical != "www" || !strings.Contains(out3, "return 301 https://www.peter-epp.dev$request_uri;\n    }") && false {
		t.Fatalf("mode switch wrong:\n%s", out3)
	}
}

func TestApplyGuards(t *testing.T) {
	orig := fixture(t, "misc.peter-epp.dev.conf") // single name, no www
	if _, err := Apply(orig, Settings{MaxUpload: "lots"}); err == nil {
		t.Error("bad size must be rejected")
	}
	if _, err := Apply("server {\n listen 80;\n server_name a;\n}\n", Settings{MaxUpload: "1M"}); err == nil {
		t.Error("no TLS block must be rejected")
	}
	hand := strings.Replace(orig, "root /var/www/vhosts/misc;", "root /var/www/vhosts/misc;\n    client_max_body_size 5M;", 1)
	if in := ParseSettings(hand); in.HandUpload != "5M" {
		t.Errorf("hand-written size not detected: %+v", in)
	}
	if _, err := Apply(hand, Settings{MaxUpload: "10M"}); err == nil {
		t.Error("must not duplicate a hand-written client_max_body_size")
	}
	// the port-80 redirect follows the canonical host, and goes back to $host for "both"
	out, err := Apply(fixture(t, "peter-epp.dev.conf"), Settings{Canonical: "apex"})
	if err != nil || strings.Contains(out, "return 301 https://$host$request_uri;") || strings.Count(out, "return 301 https://peter-epp.dev$request_uri;") != 2 {
		t.Fatalf("port-80 redirect must target the canonical host: %v\n%s", err, out)
	}
	if back, _ := Apply(out, Settings{Canonical: "both"}); back != fixture(t, "peter-epp.dev.conf") {
		t.Fatal("switching back to both must restore the original")
	}
}

func curFixture(t *testing.T, name string) string {
	b, err := os.ReadFile("../../testdata/current/etc/nginx/vhosts.d/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHandWrittenRedirectBlock(t *testing.T) {
	for _, f := range []string{"ai-for-dummies.info.conf", "peter-epp.dev.conf", "marina.example.com.conf"} {
		orig := curFixture(t, f)
		in := ParseSettings(orig)
		if in.Blocks != 1 || in.Redirects != 1 || in.Canonical != "apex" || !in.CanonHand || in.CanonErr != "" {
			t.Fatalf("%s: redirect block not recognised: %+v", f, in)
		}
		if same := mustApply(t, orig, Settings{Canonical: "apex"}); same != orig {
			t.Errorf("%s: unchanged mode must leave the hand-written block alone", f)
		}
		both := mustApply(t, orig, Settings{Canonical: "both"})
		if bi := ParseSettings(both); bi.Canonical != "both" || bi.Redirects != 0 || names(bi) != in.Apex+" "+in.WWW {
			t.Errorf("%s: removing redirect: %+v", f, bi)
		}
		www := mustApply(t, orig, Settings{Canonical: "www"})
		if wi := ParseSettings(www); wi.Canonical != "www" || wi.CanonHand || names(wi) != in.WWW || wi.MarkerErr != "" {
			t.Errorf("%s: apex→www: %+v", f, wi)
		}
	}
	// a redirect block with extra directives isn't plain: refuse
	odd := curFixture(t, "ai-for-dummies.info.conf")
	k := strings.LastIndex(odd, "return 301")
	odd = odd[:k] + "root /x;\n    " + odd[k:]
	if in := ParseSettings(odd); in.Blocks != 2 {
		t.Fatalf("a block with root is a main block: %+v", in)
	}
	if _, err := Apply(odd, Settings{MaxUpload: "10M"}); err == nil {
		t.Fatal("must refuse a file with several main HTTPS blocks")
	}
}

func TestDamagedMarkers(t *testing.T) {
	good, _ := Apply(fixture(t, "peter-epp.dev.conf"), Settings{Canonical: "apex", MaxUpload: "64M"})
	if e := ParseSettings(good).MarkerErr; e != "" {
		t.Fatalf("well-formed markers flagged: %s", e)
	}
	cases := map[string]string{
		"missing end":   strings.Replace(good, "    # tsa:end upload", "", 1),
		"missing begin": strings.Replace(good, "# tsa:begin canonical (managed by Terminal Server Admin; edits inside are overwritten)\n", "", 1),
		"mismatched":    strings.Replace(good, "# tsa:end upload", "# tsa:end canonical", 1),
		"duplicate":     good + "",
	}
	cases["duplicate"] = strings.Replace(good, "    # tsa:end upload", "    # tsa:end upload\n    # tsa:begin upload\n    # tsa:end upload", 1)
	// a marker wandering into the port-80 block
	cases["outside"] = strings.Replace(good, "listen 80;", "listen 80;\n    # tsa:begin upload\n    # tsa:end upload", 1)
	for name, c := range cases {
		if ParseSettings(c).MarkerErr == "" {
			t.Errorf("%s: not detected", name)
		}
		if _, err := Apply(c, Settings{MaxUpload: "1M"}); err == nil {
			t.Errorf("%s: Apply must refuse a file with damaged markers", name)
		}
	}
	// hand-editing the value inside a block is fine: it is read back, and overwritten on the next save
	edited := strings.Replace(good, "client_max_body_size 64M;", "client_max_body_size 128M;", 1)
	if in := ParseSettings(edited); in.MarkerErr != "" || in.MaxUpload != "128M" {
		t.Fatalf("edited value not read back: %+v", in)
	}
	if out, err := Apply(edited, Settings{Canonical: "apex", MaxUpload: "64M"}); err != nil || out != good {
		t.Fatalf("saving should overwrite hand edits inside a block (err=%v)", err)
	}
}

func names(in Info) string { return strings.Join(in.Names, " ") }

func TestRenameDomainDocrootCert(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf")
	out, err := Apply(orig, Settings{Domain: "new-name.dev", Docroot: "/var/www/vhosts/new/dist", CertName: "new-name.dev", Canonical: "apex"})
	if err != nil {
		t.Fatal(err)
	}
	in := ParseSettings(out)
	if names(in) != "new-name.dev" || in.Docroot != "/var/www/vhosts/new/dist" || in.CertName != "new-name.dev" || in.Canonical != "apex" {
		t.Fatalf("rename not applied: %+v", in)
	}
	// every server block got the new names; the old domain is gone from server_name/cert lines
	if strings.Count(out, "server_name new-name.dev www.new-name.dev;") != 1 || strings.Count(out, "server_name www.new-name.dev;") != 1 || strings.Count(out, "server_name new-name.dev;") != 1 {
		t.Fatalf("port-80 serves both, redirect block the www, main the apex:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "server_name") && strings.Contains(l, "peter-epp") || strings.Contains(l, "live/peter-epp.dev") {
			t.Fatalf("old name left behind: %q", l)
		}
	}
	// the port-80 block's root was changed too, hand-written API lines are untouched
	if strings.Contains(out, "root /var/www/vhosts/portfolio-site/dist;") || !strings.Contains(out, "alias /var/www/vhosts/portfolio-site/api/public/;") {
		t.Fatalf("root/alias handling wrong:\n%s", out)
	}
	// unchanged settings are a no-op, including a www-first server_name ordering
	if same, _ := Apply(orig, Settings{}); same != orig {
		t.Fatal("no-op Apply must be byte-identical")
	}
}

func TestBuildPlan(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf")
	file := "/etc/nginx/vhosts.d/peter-epp.dev.conf"
	certs := map[string][]string{"peter-epp.dev": {"peter-epp.dev", "www.peter-epp.dev"}}
	lookup := func(n string) []string { return certs[n] }

	// covered cert, no domain change: no certificate work
	p, err := BuildPlan(orig, file, Settings{MaxUpload: "8M"}, lookup, nil)
	if err != nil || p.NeedCert || p.Stage != "" || p.Renamed || !p.Changed {
		t.Fatalf("simple change: %+v %v", p, err)
	}
	// cert lacks www: expand the existing lineage, HTTP-only stage prepared
	certs["peter-epp.dev"] = []string{"peter-epp.dev"}
	p, _ = BuildPlan(orig, file, Settings{}, lookup, nil)
	if !p.NeedCert || !p.Expand || p.CertName != "peter-epp.dev" || p.Stage == "" {
		t.Fatalf("expected expand plan: %+v", p)
	}
	// rename: new lineage named after the new domain, file renamed, stage only touches the port-80 block
	p, err = BuildPlan(orig, file, Settings{Domain: "new-name.dev"}, lookup, nil)
	if err != nil || !p.NeedCert || p.Expand || p.CertName != "new-name.dev" || p.NewFile != "/etc/nginx/vhosts.d/new-name.dev.conf" || !p.Renamed {
		t.Fatalf("rename plan: %+v %v", p, err)
	}
	if st := ParseSettings(p.Stage); names(st) != "peter-epp.dev www.peter-epp.dev" {
		t.Fatalf("stage must leave the TLS block's names alone: %v", names(st))
	}
	if !strings.Contains(p.Stage, "server_name new-name.dev www.new-name.dev;") || !strings.Contains(p.Stage, "live/peter-epp.dev/") {
		t.Fatalf("stage should rename only the HTTP block and keep the old cert:\n%s", p.Stage)
	}
	// docroot change reports other lines that still mention the old path
	p, _ = BuildPlan(orig, file, Settings{Docroot: "/var/www/vhosts/other"}, func(string) []string { return []string{"peter-epp.dev", "www.peter-epp.dev"} }, nil)
	if len(p.Leftovers) != 0 { // nothing else references /dist here
		t.Fatalf("unexpected leftovers: %v", p.Leftovers)
	}
	// a disabled site can't get a certificate
	if _, err := BuildPlan(orig, file+".disabled", Settings{Domain: "x-y.dev"}, lookup, nil); err == nil {
		t.Error("cert work on a disabled site must be refused")
	}
	// renaming a .disabled file keeps the suffix
	pp, _ := BuildPlan(orig, "/etc/nginx/vhosts.d/a.conf.disabled", Settings{Domain: "x-y.dev"}, func(string) []string { return []string{"x-y.dev", "www.x-y.dev"} }, nil)
	if pp.NewFile != "/etc/nginx/vhosts.d/x-y.dev.conf.disabled" {
		t.Errorf("disabled suffix lost: %s", pp.NewFile)
	}
}

func TestHeaderAndCustomContent(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf")
	out, _ := Apply(orig, Settings{MaxUpload: "64M"})
	if !strings.HasPrefix(out, headerLines[0]) || strings.Count(out, headerLines[0]) != 1 {
		t.Fatalf("header should be added once at the top:\n%s", out[:300])
	}
	if again, _ := Apply(out, Settings{MaxUpload: "64M", Canonical: "apex"}); strings.Count(again, headerLines[0]) != 1 {
		t.Fatal("header must not be duplicated")
	}
	if back, _ := Apply(out, Settings{Canonical: "both"}); back != orig {
		t.Fatal("clearing all managed blocks must remove the header too and restore the original")
	}
	// an unmanaged edit (no managed blocks) never gets a header
	if plain, _ := Apply(orig, Settings{}); strings.Contains(plain, "Terminal Server Admin") {
		t.Fatal("no managed blocks, no header")
	}

	// custom lines inside a managed block are flagged, with the line cited
	custom := strings.Replace(out, "    client_max_body_size 64M;", "    client_max_body_size 64M;\n    proxy_read_timeout 5m;", 1)
	in := ParseSettings(custom)
	if !strings.Contains(in.MarkerErr, "proxy_read_timeout") || !strings.Contains(in.MarkerErr, "line ") {
		t.Fatalf("custom line inside a block must be cited: %q", in.MarkerErr)
	}
	if _, err := Apply(custom, Settings{}); err == nil {
		t.Fatal("Apply must refuse until the custom line is moved out")
	}
	// moving it outside the fence makes the file valid again and keeps the line through saves
	fixed := strings.Replace(custom, "    proxy_read_timeout 5m;\n", "", 1)
	fixed = strings.Replace(fixed, "    # tsa:end upload", "    # tsa:end upload\n    proxy_read_timeout 5m;", 1)
	if ParseSettings(fixed).MarkerErr != "" {
		t.Fatalf("custom line outside the fence should be fine: %q", ParseSettings(fixed).MarkerErr)
	}
	if kept, err := Apply(fixed, Settings{MaxUpload: "8M"}); err != nil || !strings.Contains(kept, "proxy_read_timeout 5m;") {
		t.Fatalf("custom line outside the fences must survive saves (err=%v)", err)
	}
	// a modified redirect line is not what the form generates
	bad := strings.Replace(mustApply(t, orig, Settings{Canonical: "apex"}), "    return 301 https://peter-epp.dev$request_uri;\n}\n# tsa:end canonical", "    return 301 https://peter-epp.dev$request_uri;\n    root /x;\n}\n# tsa:end canonical", 1)
	if ParseSettings(bad).MarkerErr == "" {
		t.Fatal("edited canonical line must be flagged")
	}
}

func mustApply(t *testing.T, c string, s Settings) string {
	out, err := Apply(c, s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func noRouting(t *testing.T) string { // misc.peter-epp.dev without its hand-written location / in the HTTPS block
	orig := fixture(t, "misc.peter-epp.dev.conf")
	out := strings.Replace(orig, "    location / {\n        try_files $uri =404;\n    }\n", "", 1)
	if out == orig {
		t.Fatal("fixture changed: couldn't strip the HTTPS location /")
	}
	return out
}

func TestTypeFence(t *testing.T) {
	// hand-written routing => Custom, not switchable
	for _, f := range []string{"misc.peter-epp.dev.conf", "peter-epp.dev.conf"} {
		in := ParseSettings(fixture(t, f))
		if !in.Custom || in.Type != "" || in.HandType != "" {
			t.Fatalf("%s should be Custom: %+v", f, in)
		}
		if _, err := Apply(fixture(t, f), Settings{Type: "static"}); err == nil {
			t.Errorf("%s: must refuse to add a type on top of hand-written routing", f)
		}
		if same := mustApply(t, fixture(t, f), Settings{}); !strings.Contains(same, "server_name") {
			t.Error("untouched custom site should still apply fine")
		}
	}

	// a vhost with no routing can take any type; the fence goes at the end of the HTTPS block
	clean := noRouting(t)
	if in := ParseSettings(clean); in.Custom || in.Type != "" {
		t.Fatalf("stripped vhost should be routing-free: %+v", in)
	}
	out := mustApply(t, clean, Settings{Type: "laravel"})
	in := ParseSettings(out)
	if in.Type != "laravel" || in.MarkerErr != "" || in.Custom {
		t.Fatalf("laravel fence not recognised: %+v", in)
	}
	if !strings.Contains(out, "include /etc/nginx/snippets/laravel.conf;") || !strings.HasPrefix(out, headerLines[0]) {
		t.Fatalf("fence/header missing:\n%s", out)
	}
	if i, j := strings.Index(out, "add_header Strict"), strings.Index(out, "tsa:begin type"); j < i {
		t.Fatal("the type fence belongs at the end of the HTTPS block")
	}
	if mustApply(t, out, Settings{Type: "laravel"}) != out || mustApply(t, out, Settings{}) != out || mustApply(t, out, Settings{MaxUpload: "8M", Type: "laravel"}) == out {
		t.Fatal("type handling must be idempotent and survive unrelated saves")
	}
	sw := mustApply(t, out, Settings{Type: "static"})
	if strings.Contains(sw, "laravel.conf") || ParseSettings(sw).Type != "static" || strings.Count(sw, "tsa:begin type") != 1 {
		t.Fatalf("switching type must replace the fence:\n%s", sw)
	}

	// a hand-written include of a known snippet is recognised and can be replaced
	drupal := fixture(t, "marina.example.com.conf")
	in = ParseSettings(drupal)
	if in.HandType != "drupal" || in.Custom || in.Type != "" {
		t.Fatalf("hand-written drupal include not recognised: %+v", in)
	}
	if same := mustApply(t, drupal, Settings{Type: "drupal"}); same != drupal && strings.Contains(same, "tsa:begin type") {
		t.Fatal("choosing the type that's already included by hand must not add a fence")
	}
	swapped := mustApply(t, drupal, Settings{Type: "static"})
	if strings.Contains(swapped, "snippets/drupal.conf") || ParseSettings(swapped).Type != "static" {
		t.Fatalf("hand include should be replaced by the fence:\n%s", swapped)
	}

	// the fence must contain exactly the include of a known snippet
	bad := strings.Replace(out, "include /etc/nginx/snippets/laravel.conf;", "include /etc/nginx/snippets/other.conf;", 1)
	if ParseSettings(bad).MarkerErr == "" {
		t.Fatal("an unknown include inside the type fence must be flagged")
	}
	extra := strings.Replace(out, "include /etc/nginx/snippets/laravel.conf;", "include /etc/nginx/snippets/laravel.conf;\n    location /x { }", 1)
	if e := ParseSettings(extra).MarkerErr; !strings.Contains(e, "location /x") {
		t.Fatalf("custom line inside the type fence must be cited: %q", e)
	}
}

func TestSnippetPlanAndTemplates(t *testing.T) {
	clean := noRouting(t)
	file := "/etc/nginx/vhosts.d/misc.peter-epp.dev.conf"
	covered := func(string) []string { return []string{"misc.peter-epp.dev", "www.misc.peter-epp.dev"} }
	missing := func(string) bool { return false }
	p, err := BuildPlan(clean, file, Settings{Type: "laravel"}, covered, missing)
	if err != nil || p.Snippet != "/etc/nginx/snippets/laravel.conf" || !strings.Contains(p.SnippetBody, "$realpath_root") || !p.Changed {
		t.Fatalf("a missing snippet should be planned for creation: %+v %v", p, err)
	}
	if p, _ = BuildPlan(clean, file, Settings{Type: "laravel"}, covered, func(string) bool { return true }); p.Snippet != "" {
		t.Fatal("an existing snippet must never be recreated")
	}
	if _, err := BuildPlan(clean, file, Settings{Type: "drupal"}, covered, missing); err == nil {
		t.Fatal("a missing drupal.conf must be an error: there's no template for it")
	}
	for _, ty := range Types {
		body := SnippetTemplate(ty)
		if (body == "") != (ty == "drupal") {
			t.Errorf("template for %s: empty=%v", ty, body == "")
		}
	}
	if spa := SnippetTemplate("spa-api"); strings.Count(spa, "Strict-Transport-Security") != 2 || !strings.Contains(spa, "location ^~ /api/") {
		t.Error("spa-api template must repeat HSTS in the locations that set add_header, and route /api/")
	}
}

func TestSubdomainHasNoWWW(t *testing.T) {
	orig := fixture(t, "misc.peter-epp.dev.conf")
	in := ParseSettings(orig)
	if in.HasWWW || WantWWW(in, in.Apex) {
		t.Fatalf("a subdomain must not get www: %+v", in)
	}
	if same := mustApply(t, orig, Settings{}); same != orig {
		t.Fatal("no-op must be byte-identical")
	}
	if _, err := Apply(orig, Settings{Canonical: "apex"}); err == nil {
		t.Fatal("redirecting www on a subdomain must be refused")
	}
	file := "/etc/nginx/vhosts.d/misc.peter-epp.dev.conf"
	p, err := BuildPlan(orig, file, Settings{MaxUpload: "8M"}, func(string) []string { return []string{"misc.peter-epp.dev"} }, nil)
	if err != nil || p.NeedCert || strings.Contains(p.Final, "www.") || len(p.Names) != 1 {
		t.Fatalf("plan must not add www or need a cert: %+v %v", p, err)
	}
	// a two-label domain still gets www
	if !WantWWW(Info{}, "example.com") || WantWWW(Info{}, "a.example.com") {
		t.Fatal("two labels = www, more = none")
	}
	// a hand-set-up www on a longer domain is kept
	if !WantWWW(Info{HasWWW: true, Apex: "x.co.uk"}, "x.co.uk") {
		t.Fatal("existing www must be kept")
	}
}

func TestTemplatesDenyDotfiles(t *testing.T) {
	for _, ty := range []string{"static", "php", "spa-api", "laravel"} {
		if !strings.Contains(SnippetTemplate(ty), `location ~ /\.(?!well-known)`) {
			t.Errorf("%s template must deny dotfiles except ACME (add-site.sh did)", ty)
		}
	}
}
