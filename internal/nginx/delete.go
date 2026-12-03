package nginx

import (
	"fmt"
	"regexp"
	"strings"

	"tsa/internal/shq"
)

// VhostsRoot is the one place site files live: /var/www/vhosts/<dir>.
const VhostsRoot = "/var/www/vhosts"

// DeleteSpec describes removing a site.
type DeleteSpec struct {
	File     string // the vhost file (<domain>.conf or <domain>.conf.disabled)
	Domain   string
	CertName string // the certificate to delete with `certbot delete` ("" = none)
	Root     string // the site's directory under VhostsRoot to delete ("" = keep the files)

	// where things live; the defaults are the server's, tests point them elsewhere
	LogDir, RootBase, LetsDir string
}

var reDeleteDir = regexp.MustCompile(`^/[A-Za-z0-9_./-]+/[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

// SiteDir is the top directory of a docroot under VhostsRoot (/var/www/vhosts/<dir>), "" if the docroot isn't under it.
func SiteDir(docroot string) string {
	rest, ok := strings.CutPrefix(docroot, VhostsRoot+"/")
	if !ok || rest == "" {
		return ""
	}
	dir, _, _ := strings.Cut(rest, "/")
	if dir == "" || dir == "." || dir == ".." {
		return ""
	}
	return VhostsRoot + "/" + dir
}

// Validate refuses anything the script shouldn't be trusted with.
func (s DeleteSpec) Validate() error {
	base := s.RootBase
	if base == "" {
		base = VhostsRoot
	}
	switch {
	case !ValidDomain(s.Domain):
		return fmt.Errorf("%q is not a plain domain name", s.Domain)
	case Base(s.File) != s.Domain+".conf" && Base(s.File) != s.Domain+".conf.disabled":
		return fmt.Errorf("%s isn't named for %s: delete this one by hand", Base(s.File), s.Domain)
	case s.CertName != "" && !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(s.CertName):
		return fmt.Errorf("odd certificate name %q", s.CertName)
	case s.Root != "" && (!reDeleteDir.MatchString(s.Root) || strings.Contains(s.Root, "..") || !strings.HasPrefix(s.Root, base+"/") || strings.Count(strings.TrimPrefix(s.Root, base+"/"), "/") != 0):
		return fmt.Errorf("refusing to delete %q: only a directory directly under %s", s.Root, base)
	}
	return nil
}

// DeleteScript removes a site. The vhost is moved into the backup directory (so it is both backed up and gone), nginx is
// tested and reloaded, and if the test fails the vhost goes straight back and nothing else is touched. Only after that
// are the site's own log files, its certificate and (if asked) its directory deleted. A failure in those later steps is
// reported at the end (exit 1) but the vhost stays removed.
func DeleteScript(s DeleteSpec, backupDir string) string {
	logDir, base, lets := s.LogDir, s.RootBase, s.LetsDir
	if logDir == "" {
		logDir = LogDir
	}
	if base == "" {
		base = VhostsRoot
	}
	if lets == "" {
		lets = "/etc/letsencrypt"
	}
	var b strings.Builder
	b.WriteString("set -e\nB=" + shq.Quote(backupDir) + "\nF=" + shq.Quote(s.File) + "\nBK=\"$B/$(basename \"$F\").deleted-$(date +%Y%m%d-%H%M%S)\"\n")
	b.WriteString(`mkdir -p -m 700 "$B"
echo "▸ Removing the site"
` + guard(`  if [ ! -e "$F" ] && [ -e "$BK" ]; then mv "$BK" "$F" && echo "Restored"; fi`) + `mv "$F" "$BK"
echo "Moved $F to $BK (that is the backup)"
echo "▸ Testing and reloading nginx"
if ! nginx -t; then echo "nginx -t failed, putting the vhost back"; exit 1; fi
systemctl reload nginx
ARMED=
trap '' HUP INT TERM PIPE # the vhost is gone for good now: finish the rest even if nobody is watching
set +e
echo "nginx reloaded"
RC=0
`)
	// the site's own logs, rotated copies included
	b.WriteString("echo \"▸ Deleting its logs\"\n")
	b.WriteString("for f in " + shq.Quote(logDir) + "/" + s.Domain + ".access.log* " + shq.Quote(logDir) + "/" + s.Domain + ".error.log*; do\n")
	b.WriteString("  [ -e \"$f\" ] || continue\n  rm -- \"$f\" && echo \"Deleted $f\" || RC=1\ndone\n")
	if s.CertName != "" {
		b.WriteString("echo \"▸ Deleting its certificate\"\n")
		b.WriteString("if [ -d " + shq.Quote(lets+"/live/"+s.CertName) + " ]; then\n")
		b.WriteString("  certbot delete --cert-name " + shq.Quote(s.CertName) + " --non-interactive && echo \"Certificate " + s.CertName + " deleted\" || { echo \"certbot delete failed: remove the certificate by hand\"; RC=1; }\nelse\n  echo \"No certificate named " + s.CertName + " to delete\"\nfi\n")
	}
	if s.Root != "" {
		b.WriteString("echo \"▸ Deleting its files\"\n")
		b.WriteString("R=" + shq.Quote(s.Root) + "\n")
		b.WriteString("case \"$R\" in " + shq.Quote(base) + "/?*) ;; *) echo \"refusing to delete $R\"; exit 1 ;; esac\n")
		b.WriteString("case \"${R#" + base + "/}\" in */*|..|.) echo \"refusing to delete $R\"; exit 1 ;; esac\n")
		b.WriteString("if [ -d \"$R\" ]; then rm -rf -- \"$R\" && echo \"Deleted $R\" || RC=1; else echo \"$R is already gone\"; fi\n")
	} else {
		b.WriteString("echo \"Files were NOT deleted\"\n")
	}
	b.WriteString("exit $RC\n")
	return b.String()
}
