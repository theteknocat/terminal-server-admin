package nginx

import (
	"regexp"
	"strings"

	"tsa/internal/shq"
)

// PHPIni holds PHP's server-wide values as written in php.ini (raw, e.g. "64M"): the defaults a site falls back to.
type PHPIni struct{ Upload, Post, Memory, Exec, Vars, Files string }

// phpBuiltin are PHP's own defaults, for a key no ini file sets.
var phpBuiltin = PHPIni{Upload: "2M", Post: "8M", Memory: "128M", Exec: "30", Vars: "1000", Files: "20"}

var reIniLine = regexp.MustCompile(`^\s*(upload_max_filesize|post_max_size|memory_limit|max_execution_time|max_input_vars|max_file_uploads)\s*=\s*["']?([^\s"';]+)`)

// ParsePHPIni reads php.ini and the files that follow it (php.d/*.ini, in order): the last assignment wins.
func ParsePHPIni(files ...string) PHPIni {
	v := phpBuiltin
	for _, f := range files {
		for _, l := range strings.Split(f, "\n") {
			m := reIniLine.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			switch m[1] {
			case "upload_max_filesize":
				v.Upload = m[2]
			case "post_max_size":
				v.Post = m[2]
			case "memory_limit":
				v.Memory = m[2]
			case "max_execution_time":
				v.Exec = m[2]
			case "max_input_vars":
				v.Vars = m[2]
			case "max_file_uploads":
				v.Files = m[2]
			}
		}
	}
	return v
}

// PostMB is the server-wide post_max_size in whole MB ("" if it isn't a plain size, e.g. 0 = unlimited).
func (v PHPIni) PostMB() string { return SizeToMB(v.Post) }

// DefaultsPath is the managed http-level file that gives every site nginx's default request body limit.
const DefaultsPath = "/etc/nginx/conf.d/tsa-php.conf"

// DefaultsFile is that file's content: nginx's body limit follows PHP's post_max_size, so a site only needs its own
// client_max_body_size when it overrides the input size. "" when php.ini's value can't be expressed.
func DefaultsFile(post string) string {
	if post == "" {
		return ""
	}
	return "# Managed by Terminal Server Admin. nginx's request body limit follows PHP's post_max_size from php.ini.\n" +
		"# A site that overrides its max input size gets its own client_max_body_size in its vhost.\n" +
		"client_max_body_size " + post + "M;\n"
}

const (
	phpParam     = "fastcgi_param PHP_VALUE $site_php_value;"
	phpParamNote = " # tsa: per-site PHP settings (the vhost's php fence)"
)

var (
	reLocationOpen = regexp.MustCompile(`^\s*location\s`)
	rePHPParam     = regexp.MustCompile(`^\s*fastcgi_param\s+PHP_VALUE\s`)
)

// enclosing returns the line indexes of the `{` line and the closing `}` line of the block holding line i (-1 if none).
func enclosing(lines []string, i int) (open, end int) {
	bal := 0
	open = -1
	for j := i - 1; j >= 0; j-- {
		c := stripComment(lines[j])
		bal += strings.Count(c, "}") - strings.Count(c, "{")
		if bal < 0 {
			open = j
			break
		}
	}
	if open < 0 {
		return -1, -1
	}
	d := 0
	for k := open; k < len(lines); k++ {
		c := stripComment(lines[k])
		d += strings.Count(c, "{") - strings.Count(c, "}")
		if d == 0 {
			return open, k
		}
	}
	return -1, -1
}

// phpParamSpots lists the fastcgi_pass lines in lines[lo..hi] whose location doesn't pass PHP_VALUE yet; one per location.
func phpParamSpots(lines []string, lo, hi int) []int {
	var spots []int
	seen := map[int]bool{}
	for i := lo; i <= hi && i < len(lines); i++ {
		if !strings.Contains(stripComment(lines[i]), "fastcgi_pass") {
			continue
		}
		open, end := enclosing(lines, i)
		if open < 0 || seen[open] || !reLocationOpen.MatchString(stripComment(lines[open])) {
			continue
		}
		seen[open] = true
		has := false
		for j := open; j <= end; j++ {
			has = has || rePHPParam.MatchString(stripComment(lines[j]))
		}
		if !has {
			spots = append(spots, i)
		}
	}
	return spots
}

// AddPHPParam adds `fastcgi_param PHP_VALUE $site_php_value;` to every PHP location of a snippet that lacks it.
func AddPHPParam(snippet string) (string, bool) {
	lines := strings.Split(snippet, "\n")
	spots := phpParamSpots(lines, 0, len(lines)-1)
	if len(spots) == 0 {
		return snippet, false
	}
	at := map[int]bool{}
	for _, i := range spots {
		at[i] = true
	}
	var out []string
	for i, l := range lines {
		out = append(out, l)
		if at[i] {
			out = append(out, indent(l)+phpParam+phpParamNote)
		}
	}
	return strings.Join(out, "\n"), true
}

// LacksPHPParam reports whether some PHP location in the text still lacks the PHP_VALUE param.
func LacksPHPParam(text string) bool {
	lines := strings.Split(text, "\n")
	return len(phpParamSpots(lines, 0, len(lines)-1)) > 0
}

var reIniKV = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^;]*))`)

// ParseIniValues reads every key = value from php.ini and the files that follow it; the last assignment wins.
// [Sections] and comments are ignored.
func ParseIniValues(files ...string) map[string]string {
	vals := map[string]string{}
	for _, f := range files {
		for _, l := range strings.Split(f, "\n") {
			m := reIniKV.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			vals[m[1]] = strings.TrimSpace(m[2] + m[3] + m[4])
		}
	}
	return vals
}

// SetIni sets key = value in php.ini text: the last active assignment is rewritten in place; else the last commented
// one (";key = ...") is activated; else the line is appended. Other lines are untouched.
func SetIni(text, key, value string) string {
	lines := strings.Split(text, "\n")
	active := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	commented := regexp.MustCompile(`^\s*;\s*` + regexp.QuoteMeta(key) + `\s*=`)
	set := key + " = " + value
	last, lastC := -1, -1
	for i, l := range lines {
		if active.MatchString(l) {
			last = i
		} else if commented.MatchString(l) {
			lastC = i
		}
	}
	switch {
	case last >= 0:
		lines[last] = set
	case lastC >= 0:
		lines[lastC] = set
	default:
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, set, "")
	}
	return strings.Join(lines, "\n")
}

// PHPIniScript replaces php.ini with newFile, then checks it before reloading php-fpm: backup -> write -> the file must
// not produce more PHP startup errors than before -> php-fpm -t -> graceful reload. Any failure restores the backup.
func PHPIniScript(file, newFile, backupDir string) string {
	return "set -e\nB=" + shq.Quote(backupDir) + "\nF=" + shq.Quote(file) + "\nN=" + shq.Quote(newFile) + `
mkdir -p -m 700 "$B"
BK="$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$F" "$BK"
echo "Backed up $F to $BK"
chk() { php -c "$F" -d display_startup_errors=1 -d display_errors=1 -r 'echo "ok";' 2>&1 || true; }
BEFORE=$(chk)
cat "$N" > "$F"
echo "Wrote $F"
AFTER=$(chk)
if [ "$BEFORE" = "$AFTER" ] && php-fpm -t; then
  systemctl reload php-fpm && echo "php-fpm reloaded"
else
  echo "php.ini check failed, restoring previous file"
  [ "$BEFORE" = "$AFTER" ] || echo "$AFTER"
  cat "$BK" > "$F"
  echo "Restored"
  exit 1
fi
`
}
