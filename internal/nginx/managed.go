package nginx

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"tsa/internal/shq"
)

// The settings form owns only the regions fenced by these markers, plus a few well-known directives
// (server_name, server-level root, ssl_certificate paths, the port-80 redirect target) it rewrites on request.
// Everything else in a hand-written vhost is left byte-for-byte alone.
//
// Layout it understands (the add-site.sh layout):
//   - a port-80 block (ACME + 301 to https)
//   - optionally a separate HTTPS "redirect block": server_name <non-canonical name>; return 301 https://<canonical>$request_uri;
//     (hand-written, or fenced by "# tsa:begin canonical" / "# tsa:end canonical" when the form generated it)
//   - exactly one main HTTPS block, which may hold "upload" and "type" fences
//   - a PHP site's main block also holds a "php" fence: the per-site PHP settings, passed to PHP-FPM as PHP_VALUE
//   - every server block may hold a "logs" fence: the site's own access_log / error_log files
const (
	tagBegin = "# tsa:begin "
	tagEnd   = "# tsa:end "

	// LogDir holds nginx's logs. A site logs to <LogDir>/<domain>.access.log and <domain>.error.log, named after
	// its current main domain (a rename moves them), so the files on disk always match the site.
	LogDir = "/var/log/nginx"
)

// LogFiles returns the access and error log paths of a site.
func LogFiles(domain string) (access, errLog string) {
	return LogDir + "/" + domain + ".access.log", LogDir + "/" + domain + ".error.log"
}

// PHPValues are the per-site PHP settings. Plain numbers: sizes in MB, Exec in seconds. "" = inherit the php.ini value.
type PHPValues struct{ Upload, Post, Memory, Exec, Vars, Files string }

// phpTypes are the site types that run PHP (their snippet has a PHP location).
var phpTypes = []string{"drupal", "laravel", "php", "spa-api"}

// PHPType reports whether a site type runs PHP.
func PHPType(t string) bool { return has(phpTypes, t) }

// AutoPost is the max input size that follows an upload size: 8 MB of headroom for the rest of the form.
func AutoPost(upload string) string {
	n, err := strconv.Atoi(upload)
	if err != nil || n < 1 {
		return ""
	}
	return strconv.Itoa(n + 8)
}

// EffectivePost is the post_max_size to write: the explicit value, else the automatic one for the upload size.
func (v PHPValues) EffectivePost() string {
	if v.Post != "" {
		return v.Post
	}
	return AutoPost(v.Upload)
}

var reSizeUnit = regexp.MustCompile(`^([0-9]+)([kKmMgG]?)$`)

// SizeToMB turns "64M", "2G" or "512k" into whole megabytes (rounded up); "" if it isn't a size.
func SizeToMB(s string) string {
	m := reSizeUnit.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	n, _ := strconv.Atoi(m[1])
	switch strings.ToLower(m[2]) {
	case "k":
		n = (n + 1023) / 1024
	case "g":
		n *= 1024
	}
	if n < 1 {
		return ""
	}
	return strconv.Itoa(n)
}

// Validate reports a value PHP-FPM shouldn't be given.
func (v PHPValues) Validate() error {
	for _, f := range []struct {
		name, val string
		zeroOK    bool
	}{{"max upload size", v.Upload, false}, {"max input size", v.Post, false}, {"memory limit", v.Memory, false}, {"max execution time", v.Exec, true}, {"max input vars", v.Vars, false}, {"max file uploads", v.Files, false}} {
		switch {
		case f.val == "":
		case !reUint.MatchString(f.val):
			return fmt.Errorf("%s %q: use a whole number", f.name, f.val)
		case f.val == "0" && !f.zeroOK:
			return fmt.Errorf("%s can't be 0", f.name)
		}
	}
	u, _ := strconv.Atoi(v.Upload)
	if p, _ := strconv.Atoi(v.EffectivePost()); v.Upload != "" && p < u {
		return fmt.Errorf("max input size (%d MB) must be at least the max upload size (%d MB)", p, u)
	}
	return nil
}

// setLine renders the variable the PHP locations pass to PHP-FPM as PHP_VALUE. nginx turns \n into a newline.
func (v PHPValues) setLine() string {
	var parts []string
	add := func(k, val, unit string) {
		if val != "" {
			parts = append(parts, k+"="+val+unit)
		}
	}
	add("upload_max_filesize", v.Upload, "M")
	add("post_max_size", v.EffectivePost(), "M")
	add("memory_limit", v.Memory, "M")
	add("max_execution_time", v.Exec, "")
	add("max_input_vars", v.Vars, "")
	add("max_file_uploads", v.Files, "")
	return `set $site_php_value "` + strings.Join(parts, `\n`) + `";`
}

func parsePHPValue(line string) PHPValues {
	var v PHPValues
	m := reSetPHP.FindStringSubmatch(line)
	if m == nil {
		return v
	}
	for _, kv := range strings.Split(m[1], `\n`) {
		k, val, ok := strings.Cut(kv, "=")
		num := strings.TrimRight(val, "mM")
		if !ok || !reUint.MatchString(num) {
			continue
		}
		switch k {
		case "upload_max_filesize":
			v.Upload = num
		case "post_max_size":
			v.Post = num
		case "memory_limit":
			v.Memory = num
		case "max_execution_time":
			v.Exec = num
		case "max_input_vars":
			v.Vars = num
		case "max_file_uploads":
			v.Files = num
		}
	}
	return v
}

// LogMove renames one log file and its rotated copies (From, From-2026…, From.1.gz …) to the To names.
type LogMove struct{ From, To string }

// headerLines are added at the top of a file the first time the form writes a fence, and removed again
// when no fences remain (so clearing the form restores the original file exactly).
var headerLines = []string{
	"# This file has sections managed by Terminal Server Admin (fenced by tsa:begin / tsa:end lines).",
	"# Don't edit inside those fences or remove them: changes there are overwritten or flagged.",
	"# Put your own config anywhere else in the server block. Press ? in the app for examples.",
	"",
}

func hasHeader(lines []string) bool {
	if len(lines) < len(headerLines) {
		return false
	}
	for i, h := range headerLines {
		if lines[i] != h {
			return false
		}
	}
	return true
}

var (
	reServerOpen = regexp.MustCompile(`^\s*server\s*\{`)
	reListen443  = regexp.MustCompile(`^\s*listen\s+[^;]*\b443\b`)
	reListenAny  = regexp.MustCompile(`^\s*listen\s+[^;]+;`)
	reServerName = regexp.MustCompile(`^\s*server_name\s+([^;]+);`)
	reBodySize   = regexp.MustCompile(`^\s*client_max_body_size\s+(\S+?);`)
	reSize       = regexp.MustCompile(`^[0-9]+[kKmMgG]?$`)
	reDomain     = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)
	reDocroot    = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
	reRootDir    = regexp.MustCompile(`^(\s*root\s+)([^;\s]+)(\s*;.*)$`)
	reCertLine   = regexp.MustCompile(`^\s*ssl_(?:certificate|certificate_key|trusted_certificate)\s+/etc/letsencrypt/live/([^/\s]+)/`)
	reSSLLine    = regexp.MustCompile(`^ssl_(?:certificate|certificate_key|trusted_certificate)\s+[^;]+;`)
	reSSLInclude = regexp.MustCompile(`^include\s+/etc/nginx/snippets/ssl\.conf\s*;`)
	reHSTS       = regexp.MustCompile(`^add_header\s+Strict-Transport-Security\s`)
	reRedirect   = regexp.MustCompile(`^return\s+30[12]\s+https://([^\s/;$]+)\$request_uri\s*;`)
	rePort80Ret  = regexp.MustCompile(`^(\s*return\s+30[12]\s+https://)(\$host|[A-Za-z0-9.-]+)(\$request_uri\s*;.*)$`)
	reUploadLine = regexp.MustCompile(`^client_max_body_size\s+[0-9]+[kKmMgG]?;$`)
	reLocRoot    = regexp.MustCompile(`^\s*location\s+(=\s*)?/\s*\{`)
	reAcmeLoc    = regexp.MustCompile(`^\s*location\s+\^~\s+/\.well-known`)
	reLogLine    = regexp.MustCompile(`^(access_log|error_log)\s+/var/log/nginx/([A-Za-z0-9._-]+)\.(access|error)\.log(\s+main)?\s*;$`)
	reAnyLog     = regexp.MustCompile(`^\s*(access_log|error_log)\s`)
	reSetPHP     = regexp.MustCompile(`^set\s+\$site_php_value\s+"([^"]*)"\s*;$`)
	reUint       = regexp.MustCompile(`^[0-9]{1,7}$`)
)

// Info is what the form can read from a vhost.
type Info struct {
	HasTLS     bool
	Blocks     int // main HTTPS blocks (the form manages files with exactly one)
	Redirects  int // separate www/bare redirect blocks (0 or 1 is fine)
	Names      []string
	Apex, WWW  string    // the bare name, and www.<bare>
	HasWWW     bool      // some server_name in the file starts with www.
	Docroot    string    // server-level root of the main block
	CertName   string    // letsencrypt live/<name> referenced by the main block
	Acme       string    // webroot for certbot (the ACME location's root, else the port-80 block's root)
	Canonical  string    // "both", "apex" (www redirects to bare) or "www" (bare redirects to www)
	CanonHand  bool      // the redirect block is hand-written, not fenced
	CanonErr   string    // a redirect block exists but isn't a plain www/bare redirect
	MaxUpload  string    // from the managed upload block
	Type       string    // snippet type from the managed fence ("" = none)
	HandType   string    // type of a hand-written include of a known snippet (the form may replace that line)
	Custom     bool      // hand-written routing (location /, fastcgi_pass, proxy_pass) outside any fence: the type isn't switchable
	HandUpload string    // a hand-written server-level client_max_body_size the form must not touch
	MarkerErr  string    // damaged/misplaced tsa markers; the form must not rewrite such a file
	PHPFence   bool      // the main block has the managed php fence
	PHP        PHPValues // read from that fence
	HasFastcgi bool      // hand-written fastcgi_pass in the main block (a PHP site the snippets don't cover)
	LogFence   bool      // some server block has the managed logs fence
	LogDomain  string    // the domain the fenced access_log path names ("" = none)
	HandLogs   bool      // a hand-written access_log/error_log outside any fence: the form leaves logging alone
}

// Settings are the values the form manages. Empty fields mean "unchanged" (Canonical: "both", "apex", "www").
type Settings struct {
	Canonical string
	MaxUpload string     // "" = no managed upload block (nginx's default, 1m)
	PHP       *PHPValues // the site's PHP settings; nil = leave an existing php fence as it is (none is added)
	Logs      bool       // give every server block the site's own log files (kept up to date once present)
	Type      string     // one of Types
	Domain    string     // new bare domain; www.<Domain> is always served too
	Docroot   string
	CertName  string // letsencrypt lineage the final config should reference
}

func stripComment(l string) string {
	if i := strings.Index(l, "#"); i >= 0 {
		return l[:i]
	}
	return l
}

func indent(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " \t"))] }

// block is one `server { ... }` span (inclusive line indexes) plus its direct-child lines.
type block struct {
	start, end int
	direct     []int
	tls        bool
	names      []string
	redirect   bool   // a TLS block that does nothing but 301 to another host
	target     string // the redirect target host
}

func serverBlocks(lines []string) []block {
	var out []block
	depth := 0
	for i := 0; i < len(lines); i++ {
		code := stripComment(lines[i])
		if depth == 0 && reServerOpen.MatchString(code) {
			b, d := block{start: i}, 0
			for j := i; j < len(lines); j++ {
				c := stripComment(lines[j])
				if d == 1 {
					b.direct = append(b.direct, j)
					if reListen443.MatchString(c) {
						b.tls = true
					}
					if m := reServerName.FindStringSubmatch(c); m != nil && b.names == nil {
						b.names = strings.Fields(m[1])
					}
				}
				d += strings.Count(c, "{") - strings.Count(c, "}")
				if d == 0 {
					b.end = j
					if b.tls {
						b.redirect, b.target = redirectShape(lines, b)
					}
					out = append(out, b)
					i = j
					break
				}
			}
			continue
		}
		depth += strings.Count(code, "{") - strings.Count(code, "}")
	}
	return out
}

// redirectShape reports whether a TLS block is a plain redirect block (only listen, server_name, ssl lines,
// the ssl.conf include, HSTS and one 301) and where it redirects.
func redirectShape(lines []string, b block) (bool, string) {
	target, has := "", false
	for _, i := range b.direct {
		c := strings.TrimSpace(stripComment(lines[i]))
		if c == "" || c == "}" {
			continue
		}
		switch {
		case reListenAny.MatchString(c), reServerName.MatchString(c), reSSLLine.MatchString(c), reSSLInclude.MatchString(c), reHSTS.MatchString(c), reAnyLog.MatchString(c):
		case reRedirect.MatchString(c):
			target, has = reRedirect.FindStringSubmatch(c)[1], true
		default:
			return false, ""
		}
	}
	return has, target
}

type layout struct {
	all                []block
	plain, mains, reds []int // indexes into all
}

func analyse(lines []string) layout {
	l := layout{all: serverBlocks(lines)}
	for i, b := range l.all {
		switch {
		case !b.tls:
			l.plain = append(l.plain, i)
		case b.redirect:
			l.reds = append(l.reds, i)
		default:
			l.mains = append(l.mains, i)
		}
	}
	return l
}

func (l layout) containing(i int) int {
	for k, b := range l.all {
		if i >= b.start && i <= b.end {
			return k
		}
	}
	return -1
}

func bare(names []string) (apex, www string) {
	for _, n := range names {
		if !strings.HasPrefix(n, "www.") {
			apex = n
			break
		}
	}
	if apex == "" && len(names) > 0 {
		apex = strings.TrimPrefix(names[0], "www.")
	}
	if apex != "" {
		www = "www." + apex
	}
	return
}

// acmeRoot finds the webroot certbot should use: the root inside the `location ^~ /.well-known...` block,
// else the server-level root of the block containing it.
func acmeRoot(lines []string, l layout) string {
	for i := 0; i < len(lines); i++ {
		if !reAcmeLoc.MatchString(stripComment(lines[i])) {
			continue
		}
		d := 0
		for j := i; j < len(lines); j++ {
			c := stripComment(lines[j])
			if m := reRootDir.FindStringSubmatch(c); m != nil && j > i {
				return m[2]
			}
			d += strings.Count(c, "{") - strings.Count(c, "}")
			if d <= 0 && j > i || (d == 0 && strings.Contains(c, "}")) {
				break
			}
		}
		if k := l.containing(i); k >= 0 {
			for _, j := range l.all[k].direct {
				if m := reRootDir.FindStringSubmatch(stripComment(lines[j])); m != nil {
					return m[2]
				}
			}
		}
	}
	return ""
}

func markerName(line, tag string) string {
	f := strings.Fields(strings.TrimPrefix(line, tag))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// generated reports whether line is exactly what the form writes inside the named single-line fence.
func generated(region, line string) bool {
	switch region {
	case "upload":
		return reUploadLine.MatchString(line)
	case "type":
		return reTypeInclude.MatchString(line)
	case "php":
		return reSetPHP.MatchString(line)
	case "logs":
		return reLogLine.MatchString(line)
	}
	return false
}

// checkMarkers reports the first problem with tsa markers: unbalanced or mismatched pairs, duplicates,
// misplaced fences (canonical sits between server blocks; upload/type directly inside the main block), and
// content the form didn't generate. "" = fine.
func checkMarkers(lines []string, l layout, main block) string {
	direct := map[int]bool{}
	for _, i := range main.direct {
		direct[i] = true
	}
	directAny := map[int]int{} // line -> index of the server block it is a direct child of
	for k, b := range l.all {
		for _, i := range b.direct {
			directAny[i] = k
		}
	}
	open, openAt, seen := "", 0, map[string]bool{}
	logsOpen, logsAt := false, 0
	logsSeen := map[int]bool{}
	for i, line := range lines {
		t := strings.TrimSpace(line)
		isB, isE := strings.HasPrefix(t, tagBegin), strings.HasPrefix(t, tagEnd)
		if logsOpen && !isE {
			if t != "" && (isB || !generated("logs", t)) {
				return fmt.Sprintf("line %d: %q inside the \"logs\" block isn't something the form generates; custom config belongs outside the fences", i+1, trunc(t, 60))
			}
			continue
		}
		if (isB && markerName(t, tagBegin) == "logs") || (isE && markerName(t, tagEnd) == "logs") { // inside any server block, even a fenced redirect block
			k, ok := directAny[i]
			switch {
			case !ok:
				return fmt.Sprintf("line %d: the \"logs\" fence must sit directly inside a server block", i+1)
			case isB && (logsOpen || logsSeen[k]):
				return fmt.Sprintf("line %d: duplicate \"logs\" block", i+1)
			case isE && !logsOpen:
				return fmt.Sprintf("line %d: end marker \"logs\" without a begin", i+1)
			case isE && directAny[logsAt] != k:
				return fmt.Sprintf("line %d: the \"logs\" fence starts and ends in different server blocks", i+1)
			}
			if isB {
				logsOpen, logsAt, logsSeen[k] = true, i, true
			} else {
				logsOpen = false
			}
			continue
		}
		if !isB && !isE {
			if open != "" && open != "canonical" && t != "" && !generated(open, t) {
				return fmt.Sprintf("line %d: %q inside the %q block isn't something the form generates; custom config belongs outside the fences", i+1, trunc(t, 60), open)
			}
			continue
		}
		name := markerName(t, tagBegin)
		if isE {
			name = markerName(t, tagEnd)
		}
		switch name {
		case "canonical":
			if l.containing(i) != -1 {
				return fmt.Sprintf("line %d: the canonical fence must sit between server blocks, not inside one", i+1)
			}
		case "upload", "type", "php":
			if !direct[i] {
				return fmt.Sprintf("line %d: the %q fence must sit directly inside the main HTTPS block", i+1, name)
			}
		default:
			return fmt.Sprintf("line %d: unknown fence %q", i+1, name)
		}
		if isB {
			switch {
			case open != "":
				return fmt.Sprintf("line %d: %q starts before %q ends", i+1, name, open)
			case seen[name]:
				return fmt.Sprintf("line %d: duplicate %q block", i+1, name)
			}
			open, openAt, seen[name] = name, i, true
			continue
		}
		switch {
		case open == "":
			return fmt.Sprintf("line %d: end marker %q without a begin", i+1, name)
		case name != open:
			return fmt.Sprintf("line %d: end marker %q does not match %q", i+1, name, open)
		}
		if open == "canonical" { // exactly one plain redirect block, nothing else
			n := 0
			for _, b := range l.all {
				if b.start > openAt && b.end < i {
					n++
					if !b.redirect {
						return fmt.Sprintf("line %d: the canonical block isn't a plain redirect; custom config belongs outside the fences", b.start+1)
					}
				}
			}
			for k := openAt + 1; k < i; k++ {
				if strings.TrimSpace(lines[k]) != "" && l.containing(k) == -1 && !strings.HasPrefix(strings.TrimSpace(lines[k]), "#") {
					return fmt.Sprintf("line %d: %q inside the canonical fence isn't part of the redirect block", k+1, trunc(strings.TrimSpace(lines[k]), 50))
				}
			}
			if n != 1 {
				return fmt.Sprintf("line %d: the canonical fence must contain exactly one redirect block", openAt+1)
			}
		}
		open = ""
	}
	if open != "" {
		return fmt.Sprintf("%q has no end marker", open)
	}
	if logsOpen {
		return "\"logs\" has no end marker"
	}
	return ""
}

// fencedBounds returns the begin/end marker lines surrounding block b if it's wrapped in a canonical fence.
func fencedBounds(lines []string, b block) (begin, end int, ok bool) {
	i := b.start - 1
	for i >= 0 && strings.TrimSpace(lines[i]) == "" {
		i--
	}
	j := b.end + 1
	for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
		j++
	}
	if i >= 0 && j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), tagBegin+"canonical") && strings.HasPrefix(strings.TrimSpace(lines[j]), tagEnd+"canonical") {
		return i, j, true
	}
	return 0, 0, false
}

// ParseSettings reads the form-relevant facts out of a vhost.
func ParseSettings(content string) Info {
	lines := strings.Split(content, "\n")
	l := analyse(lines)
	var in Info
	if len(l.mains) == 0 {
		return in
	}
	main := l.all[l.mains[0]]
	in.HasTLS, in.Blocks, in.Redirects = true, len(l.mains), len(l.reds)
	in.MarkerErr = checkMarkers(lines, l, main)
	in.LogFence, in.LogDomain, in.HandLogs = scanLogs(lines, l)
	in.Acme = acmeRoot(lines, l)
	in.Names = main.names
	var all []string
	for _, b := range l.all {
		all = append(all, b.names...)
	}
	in.Apex, in.WWW = bare(all)
	for _, n := range all {
		in.HasWWW = in.HasWWW || strings.HasPrefix(n, "www.")
	}

	in.Canonical = "both"
	if len(l.reds) == 1 {
		r := l.all[l.reds[0]]
		switch {
		case len(r.names) == 1 && r.names[0] == in.WWW && r.target == in.Apex:
			in.Canonical = "apex"
		case len(r.names) == 1 && r.names[0] == in.Apex && r.target == in.WWW:
			in.Canonical = "www"
		default:
			in.CanonErr = fmt.Sprintf("the redirect block for %s → %s isn't a plain www/bare redirect", strings.Join(r.names, " "), r.target)
		}
		_, _, fenced := fencedBounds(lines, r)
		in.CanonHand = !fenced
	}

	region := ""
	for i := main.start; i <= main.end; i++ {
		t := strings.TrimSpace(lines[i])
		code := stripComment(lines[i])
		switch {
		case strings.HasPrefix(t, tagBegin):
			region = markerName(t, tagBegin)
			continue
		case strings.HasPrefix(t, tagEnd):
			region = ""
			continue
		}
		direct := false
		for _, d := range main.direct {
			direct = direct || d == i
		}
		if direct {
			if m := reRootDir.FindStringSubmatch(code); m != nil && in.Docroot == "" {
				in.Docroot = m[2]
			}
			if m := reCertLine.FindStringSubmatch(code); m != nil && in.CertName == "" {
				in.CertName = m[1]
			}
		}
		switch region {
		case "upload":
			if m := reBodySize.FindStringSubmatch(code); m != nil {
				in.MaxUpload = m[1]
			}
		case "type":
			if m := reTypeInclude.FindStringSubmatch(code); m != nil {
				in.Type = m[1]
			}
		case "php":
			in.PHPFence = true
			if c := strings.TrimSpace(code); reSetPHP.MatchString(c) {
				in.PHP = parsePHPValue(c)
			}
		case "":
			if direct {
				if m := reBodySize.FindStringSubmatch(code); m != nil {
					in.HandUpload = m[1]
				}
			}
			if m := reTypeInclude.FindStringSubmatch(code); m != nil {
				in.HandType = m[1]
			} else if reLocRoot.MatchString(code) || strings.Contains(code, "fastcgi_pass") || strings.Contains(code, "proxy_pass") {
				in.Custom = true
				in.HasFastcgi = in.HasFastcgi || strings.Contains(code, "fastcgi_pass")
			}
		}
	}
	return in
}

// scanLogs finds the managed logs fence (and the domain its access_log names) and any hand-written
// access_log/error_log directly inside a server block.
func scanLogs(lines []string, l layout) (fence bool, domain string, hand bool) {
	direct := map[int]bool{}
	for _, b := range l.all {
		for _, i := range b.direct {
			direct[i] = true
		}
	}
	in := false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, tagBegin+"logs"):
			in, fence = true, true
		case strings.HasPrefix(t, tagEnd+"logs"):
			in = false
		case in:
			if m := reLogLine.FindStringSubmatch(t); m != nil && m[1] == "access_log" && domain == "" {
				domain = m[2]
			}
		case direct[i] && reAnyLog.MatchString(stripComment(line)):
			hand = true
		}
	}
	return
}

func logFence(ind, domain, note string) []string {
	a, e := LogFiles(domain)
	return []string{ind + tagBegin + "logs" + note, ind + "access_log " + a + " main;", ind + "error_log " + e + ";", ind + tagEnd + "logs"}
}

// dropFence marks the lines of the named fence inside block b for removal.
func dropFence(lines []string, b block, name string, drop map[int]bool) {
	skip := false
	for i := b.start; i <= b.end; i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, tagBegin+name):
			skip, drop[i] = true, true
		case skip && strings.HasPrefix(t, tagEnd+name):
			skip, drop[i] = false, true
		case skip:
			drop[i] = true
		}
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, x := range b {
		if !m[x] {
			return false
		}
	}
	return true
}

func has(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// WantWWW reports whether the site should also serve www.<domain>: only for a two-label domain (as add-site.sh does),
// or when the file already serves www for this same domain (e.g. a .co.uk site set up by hand).
func WantWWW(info Info, domain string) bool {
	return strings.Count(domain, ".") == 1 || (info.HasWWW && domain == info.Apex)
}

// wantNames lists the names the site should answer to.
func wantNames(info Info, domain string) []string {
	if WantWWW(info, domain) {
		return []string{domain, "www." + domain}
	}
	return []string{domain}
}

func validate(s Settings) error {
	if s.PHP != nil {
		if err := s.PHP.Validate(); err != nil {
			return err
		}
	}
	if s.Canonical != "" && s.Canonical != "both" && s.Canonical != "apex" && s.Canonical != "www" {
		return fmt.Errorf("bad canonical mode %q", s.Canonical)
	}
	if s.Type != "" && !has(Types, s.Type) {
		return fmt.Errorf("unknown site type %q", s.Type)
	}
	if s.MaxUpload != "" && !reSize.MatchString(s.MaxUpload) {
		return fmt.Errorf("max upload %q: use a number with optional k/m/g, e.g. 64M", s.MaxUpload)
	}
	if s.Domain != "" && !reDomain.MatchString(s.Domain) {
		return fmt.Errorf("domain %q: use lowercase letters, digits, dots and hyphens, e.g. example.com", s.Domain)
	}
	if s.Docroot != "" && (!reDocroot.MatchString(s.Docroot) || strings.Contains(s.Docroot, "..")) {
		return fmt.Errorf("docroot %q: use an absolute path with letters, digits and _ . / - only", s.Docroot)
	}
	return nil
}

// Guard reports why the form can't manage a file ("" error = it can).
func Guard(info Info) error {
	switch {
	case !info.HasTLS:
		return errors.New("no HTTPS server block found; edit manually")
	case info.MarkerErr != "":
		return errors.New("damaged tsa markers (" + info.MarkerErr + "); fix them in the editor")
	case info.Blocks != 1:
		return fmt.Errorf("%d main HTTPS server blocks (hand-managed); the form manages one main block plus an optional www redirect block", info.Blocks)
	case info.Redirects > 1:
		return fmt.Errorf("%d redirect blocks (hand-managed); the form manages at most one", info.Redirects)
	case info.CanonErr != "":
		return errors.New(info.CanonErr + "; edit manually")
	case info.Apex == "":
		return errors.New("no server_name found")
	case info.HandLogs && info.LogFence:
		return errors.New("hand-written access_log/error_log lines exist next to the managed logs fence; remove one of them in the editor")
	}
	return nil
}

func setNames(lines []string, b block, old []string, want []string) {
	for _, i := range b.direct {
		m := reServerName.FindStringSubmatch(stripComment(lines[i]))
		if m == nil {
			continue
		}
		names := strings.Fields(m[1])
		out := append([]string{}, want...)
		for _, n := range names {
			if !has(old, n) && !has(want, n) {
				out = append(out, n)
			}
		}
		if sameSet(out, names) {
			return
		}
		cmt := ""
		if k := strings.Index(lines[i], "#"); k >= 0 {
			cmt = " " + lines[i][k:]
		}
		lines[i] = indent(lines[i]) + "server_name " + strings.Join(out, " ") + ";" + cmt
		return
	}
}

// Apply returns content with s applied. Idempotent; unchanged settings leave the file byte-identical.
func Apply(content string, s Settings) (string, error) {
	if err := validate(s); err != nil {
		return "", err
	}
	info := ParseSettings(content)
	if err := Guard(info); err != nil {
		return "", err
	}
	if s.MaxUpload != "" && info.HandUpload != "" {
		return "", fmt.Errorf("a hand-written client_max_body_size (%s) exists; edit manually or remove it", info.HandUpload)
	}
	cur := info.Type
	if cur == "" {
		cur = info.HandType
	}
	wantType := cur
	if s.Type != "" && s.Type != cur {
		if info.Custom {
			return "", errors.New("this site has hand-written routing (location /, fastcgi or proxy rules); remove it in the editor so the form can manage the type")
		}
		wantType = s.Type
	}
	// A PHP site (a PHP type, or hand-written fastcgi) keeps its settings in the php fence; nginx's body limit follows
	// the input size. A form that doesn't pass PHP values leaves an existing fence as it is.
	phpSite := PHPType(wantType) || info.HasFastcgi
	vals := info.PHP
	if s.PHP != nil {
		vals = *s.PHP
	}
	wantPHP := phpSite && (s.PHP != nil || info.PHPFence)
	body := s.MaxUpload
	if wantPHP {
		body = ""
		if p := vals.EffectivePost(); p != "" {
			body = p + "M"
		}
	}
	newApex := info.Apex
	if s.Domain != "" {
		newApex = s.Domain
	}
	newWWW := "www." + newApex
	mode := info.Canonical
	if s.Canonical != "" {
		mode = s.Canonical
	}
	want := wantNames(info, newApex)
	if len(want) == 1 && mode != "both" {
		return "", fmt.Errorf("%s is a subdomain: it has no www name to redirect", newApex)
	}
	redirDirty := mode != info.Canonical || newApex != info.Apex
	wantLogs := (s.Logs || info.LogFence) && !info.HandLogs
	oldNames := []string{info.Apex, info.WWW}
	canon := newApex
	if mode == "www" {
		canon = newWWW
	}

	lines := strings.Split(content, "\n")
	if hasHeader(lines) {
		lines = lines[len(headerLines):]
	}
	l := analyse(lines)
	main := l.all[l.mains[0]]

	// --- in-place edits (line count unchanged) ---
	for _, k := range l.plain { // port-80 blocks always serve both names
		b := l.all[k]
		if has(b.names, info.Apex) || has(b.names, info.WWW) {
			setNames(lines, b, oldNames, want)
		}
		if redirDirty { // keep the port-80 redirect pointing at the canonical host
			for i := b.start; i <= b.end; i++ {
				if m := rePort80Ret.FindStringSubmatch(lines[i]); m != nil && (m[2] == "$host" || m[2] == info.Apex || m[2] == info.WWW) {
					target := "$host"
					if mode != "both" {
						target = canon
					}
					lines[i] = m[1] + target + m[3]
				}
			}
		}
	}
	switch mode { // the main block serves the canonical name (or both)
	case "both":
		setNames(lines, main, oldNames, want)
	default:
		setNames(lines, main, oldNames, []string{canon})
	}
	if s.Docroot != "" && s.Docroot != info.Docroot {
		if info.Docroot == "" {
			return "", errors.New("this site has no server-level root directive to change; edit manually")
		}
		for _, b := range l.all {
			for _, i := range b.direct {
				if m := reRootDir.FindStringSubmatch(lines[i]); m != nil && !strings.HasPrefix(strings.TrimSpace(lines[i]), "#") && m[2] == info.Docroot {
					lines[i] = m[1] + s.Docroot + m[3]
				}
			}
		}
	}
	if s.CertName != "" && info.CertName != "" && s.CertName != info.CertName {
		for _, i := range main.direct {
			if m := reCertLine.FindStringSubmatch(lines[i]); m != nil && m[1] == info.CertName {
				lines[i] = strings.Replace(lines[i], "/live/"+info.CertName+"/", "/live/"+s.CertName+"/", 1)
			}
		}
	}

	// --- structural edits: drop / insert lines around original indexes ---
	drop := map[int]bool{}
	before := map[int][]string{}
	after := map[int][]string{}
	// managed fences inside the main block are regenerated
	skip := false
	for i := main.start; i <= main.end; i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, tagBegin):
			skip = true
			drop[i] = true
		case skip && strings.HasPrefix(t, tagEnd):
			skip = false
			drop[i] = true
		case skip:
			drop[i] = true
		}
	}
	if wantType != cur { // replacing a hand-written include of a known snippet
		for _, i := range main.direct {
			if !drop[i] && reTypeInclude.MatchString(stripComment(lines[i])) {
				drop[i] = true
			}
		}
	}
	if wantPHP && s.PHP != nil && info.HandUpload != "" { // the managed limit (or the server default, when blank) replaces a hand-written one; the review shows the removal
		for _, i := range main.direct {
			if !drop[i] && reBodySize.MatchString(stripComment(lines[i])) {
				drop[i] = true
			}
		}
	}
	nameLine := -1
	for _, i := range main.direct {
		if reServerName.MatchString(stripComment(lines[i])) {
			nameLine = i
			break
		}
	}
	if nameLine < 0 {
		return "", errors.New("no server_name in the main HTTPS block")
	}
	ind := indent(lines[nameLine])
	const note = " (managed by Terminal Server Admin; edits inside are overwritten)"
	if body != "" {
		after[nameLine] = append(after[nameLine], ind+tagBegin+"upload"+note, ind+"client_max_body_size "+body+";", ind+tagEnd+"upload")
	}
	if wantPHP {
		after[nameLine] = append(after[nameLine], ind+tagBegin+"php"+note, ind+vals.setLine(), ind+tagEnd+"php")
	}
	if wantPHP && s.PHP != nil { // hand-written PHP locations (not the snippets') pass the settings on too
		for _, i := range phpParamSpots(lines, main.start+1, main.end-1) {
			if !drop[i] {
				after[i] = append(after[i], indent(lines[i])+phpParam+phpParamNote)
			}
		}
	}
	if wantType != "" && (wantType != cur || info.Type != "") { // keep an existing fence; add one on a change
		if strings.TrimSpace(lines[main.end]) != "}" {
			return "", errors.New("unexpected layout: the main HTTPS block's closing brace isn't on its own line; edit manually")
		}
		before[main.end] = append(before[main.end], ind+tagBegin+"type"+note, ind+"include "+SnippetPath(wantType)+";", ind+tagEnd+"type")
	}

	logDomain := ""
	if wantLogs {
		logDomain = newApex
	}
	if redirDirty {
		var rb *block
		if len(l.reds) == 1 {
			rb = &l.all[l.reds[0]]
		}
		ds, de := -1, -1
		if rb != nil {
			ds, de = rb.start, rb.end
			if bs, be, ok := fencedBounds(lines, *rb); ok {
				ds, de = bs, be
			}
			for i := ds; i <= de; i++ {
				drop[i] = true
			}
		}
		if mode != "both" {
			gen, err := redirectBlock(lines, main, mode, newApex, newWWW, canon, note, logDomain)
			if err != nil {
				return "", err
			}
			if rb != nil {
				before[ds] = append(before[ds], gen...)
			} else {
				before[main.start] = append(before[main.start], append(gen, "")...)
			}
		} else if rb != nil && de+1 < len(lines) && strings.TrimSpace(lines[de+1]) == "" {
			drop[de+1] = true // the blank line that separated the removed block
		}
	}

	if wantLogs || info.LogFence { // every server block that survives gets (or keeps, renamed) the site's own log files
		for _, b := range l.all {
			if drop[b.start] { // the redirect block is regenerated above, or removed
				continue
			}
			dropFence(lines, b, "logs", drop)
			if !wantLogs {
				continue
			}
			for _, i := range b.direct {
				if reServerName.MatchString(stripComment(lines[i])) {
					after[i] = append(after[i], logFence(indent(lines[i]), newApex, note)...)
					break
				}
			}
		}
	}

	var out []string
	for i := range lines {
		out = append(out, before[i]...)
		if !drop[i] {
			out = append(out, lines[i])
		}
		out = append(out, after[i]...)
	}
	fenced := false
	for _, x := range out {
		fenced = fenced || strings.HasPrefix(strings.TrimSpace(x), tagBegin)
	}
	if fenced {
		out = append(append([]string{}, headerLines...), out...)
	}
	return strings.Join(out, "\n"), nil
}

// redirectBlock renders the fenced stand-alone redirect server block, reusing the main block's listen, ssl
// and include lines (add-site.sh's alt_block).
func redirectBlock(lines []string, main block, mode, apex, www, canon, note, logDomain string) ([]string, error) {
	var listen, sslInc string
	var ssl []string
	var nameInd string
	for _, i := range main.direct {
		t := strings.TrimSpace(stripComment(lines[i]))
		switch {
		case reListen443.MatchString(t) && listen == "":
			listen = strings.TrimSpace(lines[i])
		case reSSLLine.MatchString(t):
			ssl = append(ssl, strings.TrimSpace(lines[i]))
		case reSSLInclude.MatchString(t):
			sslInc = strings.TrimSpace(lines[i])
		case reServerName.MatchString(t):
			nameInd = indent(lines[i])
		}
	}
	if listen == "" || len(ssl) == 0 || sslInc == "" {
		return nil, errors.New("the main HTTPS block needs its listen, ssl_certificate and ssl.conf include lines in the usual form to generate the redirect block; edit manually")
	}
	from := www // the name that redirects
	if mode == "www" {
		from = apex
	}
	outer, in := indent(lines[main.start]), nameInd
	g := []string{outer + tagBegin + "canonical" + note, outer + "server {", in + listen, in + "server_name " + from + ";"}
	if logDomain != "" {
		g = append(g, logFence(in, logDomain, note)...)
	}
	g = append(g, "")
	for _, s := range ssl {
		g = append(g, in+s)
	}
	g = append(g, "", in+sslInc, "", in+"return 301 https://"+canon+"$request_uri;", outer+"}", outer+tagEnd+"canonical")
	return g, nil
}

// HTTPStage returns content with ONLY the port-80 blocks renamed, so nginx can answer ACME challenges for
// the new names while the HTTPS blocks still use the old, valid certificate.
func HTTPStage(content string, s Settings) (string, error) {
	if err := validate(s); err != nil {
		return "", err
	}
	info := ParseSettings(content)
	if err := Guard(info); err != nil {
		return "", err
	}
	newApex := info.Apex
	if s.Domain != "" {
		newApex = s.Domain
	}
	lines := strings.Split(content, "\n")
	l := analyse(lines)
	for _, k := range l.plain {
		b := l.all[k]
		if has(b.names, info.Apex) || has(b.names, info.WWW) {
			setNames(lines, b, []string{info.Apex, info.WWW}, wantNames(info, newApex))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// Plan is everything a save needs: final content, the optional HTTP-only stage for certificate work,
// and what the staged script should do.
type Plan struct {
	Final, Stage  string // Stage == "" when no certificate work is needed
	File, NewFile string
	Acme          string
	CertName      string
	NeedCert      bool
	Expand        bool     // extend an existing lineage instead of creating one
	Names         []string // certbot -d list: bare, and www when the site has one
	Leftovers     []string // other lines still mentioning the old docroot (left unchanged)
	Renamed       bool
	Changed       bool
	Snippet       string // path of a snippet that doesn't exist yet and will be created ("" = none)
	SnippetBody   string
	DefaultsBody  string // content for DefaultsPath, when that file must be (re)written ("" = leave it)
	EditPath      string // an existing snippet that gets the PHP_VALUE line ("" = none)
	EditBody      string
	EditDeferred  string    // why the snippet couldn't be edited yet (another site that includes it has no php fence)
	LogsAdded     bool      // the site gets its own log files for the first time
	LogMoves      []LogMove // existing log files renamed to match the new domain
}

// BuildPlan computes the save. lookup returns the domains of the certificate lineage called name (nil = none);
// exists reports whether a snippet file exists (nil = assume it does).
func BuildPlan(orig, file string, s Settings, lookup func(name string) []string, exists func(path string) bool) (Plan, error) {
	info := ParseSettings(orig)
	if err := Guard(info); err != nil {
		return Plan{}, err
	}
	p := Plan{File: file, NewFile: file}
	newApex := info.Apex
	if s.Domain != "" {
		newApex = s.Domain
	}
	p.Names = wantNames(info, newApex)
	p.Renamed = newApex != info.Apex

	cn := info.CertName
	if p.Renamed || cn == "" {
		cn = newApex
	}
	doms := lookup(cn)
	p.NeedCert = false
	for _, n := range p.Names {
		p.NeedCert = p.NeedCert || !has(doms, n)
	}
	p.Expand = p.NeedCert && doms != nil
	p.CertName = cn
	s.CertName = cn

	if p.Renamed {
		suffix := ".conf"
		if strings.HasSuffix(file, ".disabled") {
			suffix = ".conf.disabled"
		}
		p.NewFile = filepath.Join(filepath.Dir(file), newApex+suffix)
	}
	var err error
	if p.Final, err = Apply(orig, s); err != nil {
		return Plan{}, err
	}
	if t := s.Type; t != "" && ParseSettings(p.Final).Type == t && exists != nil && !exists(SnippetPath(t)) {
		if body := SnippetTemplate(t); body != "" {
			p.Snippet, p.SnippetBody = SnippetPath(t), body
		} else {
			return Plan{}, fmt.Errorf("snippet %s doesn't exist on this server and there is no template for it", SnippetPath(t))
		}
	}
	if (s.Logs || info.LogFence) && !info.HandLogs {
		p.LogsAdded = !info.LogFence
		if d := info.LogDomain; d != "" && d != newApex {
			oa, oe := LogFiles(d)
			na, ne := LogFiles(newApex)
			p.LogMoves = []LogMove{{oa, na}, {oe, ne}}
		}
	}
	p.Changed = p.Final != orig || p.Renamed || p.NeedCert || p.Snippet != ""
	if p.NeedCert {
		if strings.HasSuffix(file, ".disabled") {
			return Plan{}, errors.New("a certificate is needed, but the site is disabled; enable it first")
		}
		if p.Acme = info.Acme; p.Acme == "" {
			return Plan{}, errors.New("no ACME challenge location (location ^~ /.well-known) found to issue the certificate; edit manually")
		}
		if p.Stage, err = HTTPStage(orig, s); err != nil {
			return Plan{}, err
		}
	}
	if s.Docroot != "" && s.Docroot != info.Docroot {
		for _, ln := range strings.Split(p.Final, "\n") {
			if t := strings.TrimSpace(ln); !strings.HasPrefix(t, "#") && strings.Contains(ln, info.Docroot) && len(p.Leftovers) < 6 {
				p.Leftovers = append(p.Leftovers, t)
			}
		}
	}
	return p, nil
}

// ValidDomain reports whether d is an acceptable bare domain for the form.
func ValidDomain(d string) bool { return reDomain.MatchString(d) }

// Quote single-quotes s for safe use in a shell script.
func Quote(s string) string { return shq.Quote(s) }

// NeedDefaults marks the managed defaults file for writing when it is missing or out of date.
func (p *Plan) NeedDefaults(cur string, exists bool, post string) {
	if want := DefaultsFile(post); want != "" && (!exists || cur != want) {
		p.DefaultsBody, p.Changed = want, true
	}
}

// NeedSnippetEdit marks an existing snippet for the PHP_VALUE line if its PHP locations lack it.
func (p *Plan) NeedSnippetEdit(path, cur string) {
	if body, ok := AddPHPParam(cur); ok {
		p.EditPath, p.EditBody, p.Changed = path, body, true
	}
}
