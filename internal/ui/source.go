package ui

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tsa/internal/certs"
	"tsa/internal/db"
	"tsa/internal/firewall"
	"tsa/internal/logs"
	"tsa/internal/nginx"
	"tsa/internal/sample"
	"tsa/internal/sys"
)

var units = []string{"nginx", "php-fpm", "mariadb", "docker", "fail2ban", "certbot-renew.timer"}

type row struct {
	nginx.Vhost
	days    int
	certErr error
	rootOK  bool
}

// Source is where the UI gets its data; real, fixture and demo implementations plug in here.
type Source struct {
	Vhosts       func() ([]row, error)
	Certs        func() ([]certs.Cert, error)
	Services     func() map[string]string
	Metrics      func(n int) sys.Metrics
	Samples      func(since time.Time) []sample.Row          // recorded health samples since then
	FirstSample  func() time.Time                            // when the oldest kept sample was taken (zero = none)
	FPMMax       func() int                                  // php-fpm pm.max_children (0 = unknown)
	Snapshots    func(since time.Time) []sample.Snap         // incident snapshots the sampler took
	Setup        func() SetupState                           // what tsa could set up on this server
	Sar          func(since, to time.Time) []sample.SarPoint // sysstat history: I/O wait, CPU steal, swap activity
	SarOK        func() bool                                 // sysstat is installed and holds data
	ReadSnapshot func(path string) []string
	Info         func() [][2]string
	ReadConfig   func(file string) (string, error)
	ReadFile     func(path string) (string, error) // snippets, the nginx defaults file, php.ini (under --root in fixture mode)
	PHPIni       func() nginx.PHPIni               // the server-wide PHP values sites fall back to
	Lookup       func(netip.Addr) firewall.Info    // owner and ranges of an address
	History      func(ip string) []firewall.Record // a banned address's past bans and what triggered them (fail2ban database)
	Firewall     func() firewall.Snapshot          // firewalld + fail2ban state
	Databases    func() db.Snapshot                // MariaDB databases, their users and backups
	PHPInfo      func() (string, []string)         // PHP version and loaded extensions
	PHPFiles     func() []string                   // php.ini then the php.d files, as text, in load order
	DNS          func(names []string) []string     // warnings; empty = fine
	DirExists    func(path string) bool
	FileExists   func(path string) bool
	WriteConfig  func(oldFile, newFile, content string) // demo only: real writes happen in the job script
	Logs         logs.Feed
	Runner       sys.Runner
}

func newSource(o Opts) Source {
	if o.Demo {
		return demoSource()
	}
	return Source{
		DNS:        sys.DNSCheck,
		DirExists:  func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() },
		FileExists: func(p string) bool { _, err := os.Stat(filepath.Join(o.Root, p)); return err == nil },
		ReadConfig: func(f string) (string, error) { b, err := os.ReadFile(f); return string(b), err },
		ReadFile:   func(p string) (string, error) { b, err := os.ReadFile(filepath.Join(o.Root, p)); return string(b), err },
		PHPIni:     func() nginx.PHPIni { return nginx.ParsePHPIni(phpFiles(o.Root)...) },
		PHPFiles:   func() []string { return phpFiles(o.Root) },
		Firewall:   realFirewall(o.Root),
		Databases:  realDatabases(o.Root),
		History:    realHistory(o.Root),
		Lookup:     realLookup(o.Root),
		PHPInfo: func() (string, []string) {
			var ver string
			if out, err := exec.Command("php", "-v").Output(); err == nil {
				if f := strings.Fields(string(out)); len(f) > 1 {
					ver = f[1]
				}
			}
			out, _ := exec.Command("php", "-m").Output()
			return ver, sortedExts(string(out))
		},
		Runner:       sys.Exec{},
		Logs:         &logs.Files{Dir: filepath.Join(o.Root, "/var/log/nginx"), FPMDir: filepath.Join(o.Root, "/var/log/php-fpm"), CertbotDir: filepath.Join(o.Root, "/var/log/letsencrypt")},
		Metrics:      func(int) sys.Metrics { return sys.ReadMetrics() },
		Samples:      func(since time.Time) []sample.Row { return sample.Load(sample.Default(o.Root), since) },
		FirstSample:  func() time.Time { return sample.First(sample.Default(o.Root)) },
		FPMMax:       func() int { return sample.FPMMax(o.Root) },
		Snapshots:    func(since time.Time) []sample.Snap { return sample.Snapshots(sample.Default(o.Root), since) },
		Setup:        func() SetupState { return realSetup(o.Root) },
		Sar:          func(since, to time.Time) []sample.SarPoint { return sample.LoadSar(o.Root, since, to) },
		SarOK:        func() bool { return sample.SarAvailable(o.Root) },
		ReadSnapshot: sample.ReadSnapshot,
		Vhosts: func() ([]row, error) {
			vs, err := nginx.List(o.Root)
			if err != nil {
				return nil, err
			}
			var rows []row
			for _, v := range vs {
				if v.Default { // the catch-all default_server is not a site
					continue
				}
				r := row{Vhost: v}
				if v.Enabled && v.CertName != "" {
					r.days, r.certErr = certs.DaysLeft(v.Domain)
				}
				if v.Webroot != "" {
					_, e := os.Stat(v.Webroot)
					r.rootOK = e == nil
				}
				rows = append(rows, r)
			}
			return rows, nil
		},
		Certs: func() ([]certs.Cert, error) {
			var out []byte
			var err error
			if o.Root != "" {
				out, err = os.ReadFile(filepath.Join(o.Root, "certbot-certificates.txt"))
			} else {
				out, err = exec.Command("certbot", "certificates").Output()
			}
			return certs.Parse(string(out)), err
		},
		Services: func() map[string]string {
			m := map[string]string{}
			for _, u := range units {
				m[u] = sys.Active(u)
			}
			return m
		},
		Info: func() [][2]string {
			host, _ := os.Hostname()
			info := [][2]string{{"Hostname", host}}
			if b, err := os.ReadFile("/etc/os-release"); err == nil {
				for _, l := range strings.Split(string(b), "\n") {
					if strings.HasPrefix(l, "PRETTY_NAME=") {
						info = append(info, [2]string{"System", strings.Trim(strings.TrimPrefix(l, "PRETTY_NAME="), `"`)})
					}
				}
			}
			if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
				info = append(info, [2]string{"Kernel", strings.TrimSpace(string(b))})
			}
			return info
		},
	}
}

func demoSource() Source {
	mk := func(domain, typ, root, cert string, days int, enabled bool) row {
		names := []string{domain}
		if typ != "proxy" && enabled && strings.Count(domain, ".") == 1 { // subdomains have no www
			names = append(names, "www."+domain)
		}
		return row{Vhost: nginx.Vhost{Domain: domain, Names: names, Enabled: enabled, Type: typ, Webroot: root, CertName: cert,
			File: "/etc/nginx/vhosts.d/" + domain + ".conf"}, days: days, rootOK: root != "/var/www/vhosts/old-site"}
	}
	rows := []row{
		mk("ai-for-dummies.info", "static", "/var/www/vhosts/ai-for-dummies", "ai-for-dummies.info", 87, true),
		mk("kennel.example.com", "php", "/var/www/vhosts/drupal-multisite/docroot", "", 0, false),
		mk("marina.example.com", "php", "/var/www/vhosts/drupal-multisite/docroot", "marina.example.com", 63, true),
		mk("misc.peter-epp.dev", "static", "/var/www/vhosts/misc", "misc.peter-epp.dev", 24, true),
		mk("old-site.example", "static", "/var/www/vhosts/old-site", "old-site.example", 9, true),
		mk("peter-epp.dev", "php", "/var/www/vhosts/portfolio-site/dist", "peter-epp.dev", 63, true),
		mk("stats.peter-epp.dev", "proxy", "", "stats.peter-epp.dev", 71, true),
	}
	exp := func(d int) string { return time.Now().AddDate(0, 0, d).Format("2006-01-02") }
	cs := []certs.Cert{
		{Name: "ai-for-dummies.info", Domains: []string{"ai-for-dummies.info", "www.ai-for-dummies.info"}, KeyType: "ECDSA", Expiry: exp(87), Days: 87, Valid: true},
		{Name: "marina.example.com", Domains: []string{"marina.example.com", "www.marina.example.com"}, KeyType: "ECDSA", Expiry: exp(63), Days: 63, Valid: true},
		{Name: "misc.peter-epp.dev", Domains: []string{"misc.peter-epp.dev"}, KeyType: "ECDSA", Expiry: exp(24), Days: 24, Valid: true},
		{Name: "old-site.example", Domains: []string{"old-site.example", "www.old-site.example"}, KeyType: "RSA", Expiry: exp(9), Days: 9, Valid: true},
		{Name: "peter-epp.dev", Domains: []string{"peter-epp.dev", "www.peter-epp.dev"}, KeyType: "ECDSA", Expiry: exp(63), Days: 63, Valid: true},
		{Name: "stats.peter-epp.dev", Domains: []string{"stats.peter-epp.dev"}, KeyType: "ECDSA", Expiry: exp(71), Days: 71, Valid: true},
	}
	files := map[string]string{}
	return Source{
		Samples:     demoSamples,
		FirstSample: func() time.Time { return time.Now().Add(-30 * 24 * time.Hour) },
		FPMMax:      func() int { return 6 },
		Snapshots:   demoSnapshots,
		Sar:         demoSar,
		SarOK:       func() bool { return true },
		Setup: func() SetupState {
			return SetupState{Journal: true, Timer: "missing", Installed: true, Format: nginx.LogFormat{Found: true, Known: true}}
		},
		ReadSnapshot: demoSnapshot,
		DNS: func(names []string) []string {
			var w []string
			for _, n := range names {
				if strings.Contains(n, "bad") {
					w = append(w, n+" doesn't resolve yet, so certbot will fail")
				}
			}
			return w
		},
		DirExists: func(p string) bool { // demo: only the known webroots exist, so a new site's directory "will be created"
			if p == "/var/www/vhosts/other" {
				return true
			}
			for _, r := range rows {
				if r.Webroot == p {
					return true
				}
			}
			return false
		},
		FileExists: func(p string) bool { // demo: static + drupal snippets exist, the others get created on first use
			if _, ok := files[p]; ok {
				return true
			}
			return p == nginx.SnippetPath("static") || p == nginx.SnippetPath("drupal")
		},
		WriteConfig: func(oldF, newF, c string) { delete(files, oldF); files[newF] = c },
		ReadFile: func(p string) (string, error) {
			if c, ok := files[p]; ok {
				return c, nil
			}
			switch p {
			case nginx.SnippetPath("drupal"):
				return demoDrupalSnippet, nil
			case nginx.DefaultsPath:
				return nginx.DefaultsFile("72"), nil
			}
			return "", os.ErrNotExist
		},
		History: func(ip string) []firewall.Record {
			time.Sleep(300 * time.Millisecond)
			n := time.Now()
			return []firewall.Record{{Jail: "tsa-probes", When: n.Add(-3 * time.Hour), Length: 24 * time.Hour, Count: 2, Matches: []string{
				ip + ` - - [06/Nov/2026:18:06:58 -0600] "GET /wp-json/ HTTP/1.1" 444 0 "-" "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0" "127.0.0.1" "example.com"`,
				ip + ` - - [06/Nov/2026:18:06:59 -0600] "GET /wp-login.php HTTP/1.1" 444 0 "-" "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0" "127.0.0.1" "example.com"`}},
				{Jail: "nginx-bad-request", When: n.Add(-30 * time.Hour), Length: time.Hour, Count: 1}}
		},
		Lookup: func(ip netip.Addr) firewall.Info {
			time.Sleep(600 * time.Millisecond)
			p := netip.PrefixFrom(ip, 24).Masked()
			return firewall.Info{Owner: "Example Hosting Ltd (EXAMPLE-NET)", Country: "NL", ASN: "64500", ASName: "EXAMPLE-AS, NL", Registered: netip.PrefixFrom(ip, 20).Masked(), Announced: p}
		},
		Databases: demoDatabases,
		Firewall: func() firewall.Snapshot {
			return firewall.Snapshot{Notes: map[string]firewall.Note{},
				Zone: firewall.Zone{Name: "public"},
				Ports: []firewall.PortRow{{Port: 22, Via: "ssh"}, {Port: 80, Via: "http", Listen: "all addresses", Procs: []string{"nginx"}}, {Port: 443, Via: "https", Listen: "all addresses", Procs: []string{"nginx"}},
					{Port: 2222, Via: "port", Listen: "all addresses", Procs: []string{"sshd"}}, {Port: 3306, Listen: "all addresses", Procs: []string{"mariadbd"}},
					{Port: 8891, Via: "port", Listen: "loopback only", Procs: []string{"opendkim"}}, {Port: 9090, Via: "cockpit"}},
				Findings: []firewall.Finding{{Warn: true, Text: "port 22 is open in the firewall but nothing listens on it"},
					{Warn: true, Text: "port 9090 is open in the firewall but nothing listens on it"},
					{Text: "port 8891 is open in the firewall but only listens on loopback"}},
				Jails: []firewall.Jail{{Name: "sshd", CurFailed: 3, TotalFailed: 41, CurBanned: 2, TotalBanned: 17, Banned: []string{"203.0.113.9", "198.51.100.23"},
					HasCfg: true, BanTime: 3600, FindTime: 600, MaxRetry: 3},
					{Name: "tsa-probes", CurBanned: 0, TotalBanned: 44, HasCfg: true, BanTime: 86400, FindTime: 600, MaxRetry: 2, Paths: []string{"/var/log/nginx/access.log", "/var/log/nginx/*.access.log"}}},
				F2B: firewall.Defaults{BanAction: "firewallcmd-rich-rules", IgnoreIP: "127.0.0.1/8"}, AllowBase: []string{"127.0.0.1/8", "::1"},
				Allow: []firewall.Allowed{{Addr: "203.0.113.7", Added: "2026-11-05 09:12", Note: "home"}},
				Bans:  []firewall.Ban{{IP: "203.0.113.9", Jail: "sshd"}, {IP: "198.51.100.23", Jail: "sshd"}, {IP: "192.0.2.0/24", Rule: "manual"}},
			}
		},
		PHPInfo: func() (string, []string) {
			return "8.3.36", sortedExts("bz2\ncalendar\nCore\nctype\ncurl\ndate\ndom\nexif\nfileinfo\nfilter\nftp\ngd\nmbstring\nmysqli\nopenssl\nPDO\nsodium\nxml\nZend OPcache\nzlib")
		},
		PHPFiles: func() []string {
			return []string{"upload_max_filesize = 64M\npost_max_size = 72M\nmemory_limit = 256M\nmax_execution_time = 30\ndate.timezone = America/Toronto\n", "opcache.enable=1\nopcache.memory_consumption=128\n"}
		},
		PHPIni: func() nginx.PHPIni {
			return nginx.ParsePHPIni("upload_max_filesize = 64M\npost_max_size = 72M\nmemory_limit = 256M\nmax_execution_time = 30\n")
		},
		ReadConfig: func(f string) (string, error) {
			if c, ok := files[f]; ok {
				return c, nil
			}
			for _, r := range rows {
				if r.File == f {
					files[f] = demoConfig(r)
					return files[f], nil
				}
			}
			if f == nginxConf {
				return demoNginxConf, nil
			}
			return "", os.ErrNotExist
		},
		Runner:  sys.DemoRunner{},
		Logs:    logs.Mem(logs.NewDemo()),
		Metrics: sys.DemoMetrics,
		Vhosts:  func() ([]row, error) { time.Sleep(300 * time.Millisecond); return rows, nil },
		Certs:   func() ([]certs.Cert, error) { return append([]certs.Cert(nil), cs...), nil },
		Services: func() map[string]string {
			m := map[string]string{}
			for _, u := range units {
				m[u] = "active"
			}
			m["fail2ban"] = "failed"
			return m
		},
		Info: func() [][2]string {
			return [][2]string{{"Hostname", "vps-demo"}, {"System", "AlmaLinux 9.4 (Seafoam Ocelot)"}, {"Kernel", "5.14.0-427.el9.x86_64"}, {"SELinux", "Enforcing"}}
		},
	}
}

func cpuNote(c int) string {
	return fmt.Sprintf("%d core%s", c, map[bool]string{true: "s", false: ""}[c != 1])
}

// demoIncludes: which demo sites are snippet-based (the rest keep hand-written routing, shown as "Custom").
var demoIncludes = map[string]string{"ai-for-dummies.info": "static", "old-site.example": "static", "marina.example.com": "drupal", "kennel.example.com": "drupal"}

// demoRedirects: demo sites laid out like the real server (separate hand-written www -> bare redirect block).
var demoRedirects = map[string]bool{"peter-epp.dev": true, "marina.example.com": true, "ai-for-dummies.info": true}

// demoNoLogs: demo sites that still log to the shared nginx logs (the form offers them their own log files on save).
var demoNoLogs = map[string]bool{"misc.peter-epp.dev": true}

func demoConfig(r row) string {
	raw := demoRawConfig(r)
	if !demoNoLogs[r.Domain] {
		if out, err := nginx.Apply(raw, nginx.Settings{Logs: true, PHP: &nginx.PHPValues{}}); err == nil {
			return out
		}
	}
	return raw
}

func demoRawConfig(r row) string {
	names := strings.Join(r.Names, " ")
	target, mainNames := "$host", names
	if demoRedirects[r.Domain] {
		target, mainNames = r.Domain, r.Domain
	}
	var b strings.Builder
	fmt.Fprintf(&b, "server {\n    listen 80;\n    server_name %s;\n\n    location ^~ /.well-known/ {\n        root %s/acme-challenge;\n    }\n\n    location / {\n        return 301 https://%s$request_uri;\n    }\n}\n\n", names, r.Webroot, target)
	if demoRedirects[r.Domain] {
		fmt.Fprintf(&b, "server {\n    listen 443 ssl http2;\n    server_name www.%s;\n\n    ssl_certificate /etc/letsencrypt/live/%s/fullchain.pem;\n    include /etc/nginx/snippets/ssl.conf;\n\n    return 301 https://%s$request_uri;\n}\n\n", r.Domain, r.Domain, r.Domain)
	}
	fmt.Fprintf(&b, "server {\n    listen 443 ssl http2;\n    server_name %s;\n    root %s;\n\n    # TLS\n    ssl_certificate /etc/letsencrypt/live/%s/fullchain.pem;\n    include /etc/nginx/snippets/ssl.conf;\n", mainNames, r.Webroot, r.Domain)
	switch inc, ok := demoIncludes[r.Domain]; {
	case ok:
		fmt.Fprintf(&b, "\n    include %s;\n}\n", nginx.SnippetPath(inc))
		return b.String()
	case r.Type == "proxy":
		b.WriteString("\n    location / {\n        proxy_pass http://127.0.0.1:3000;\n    }\n}\n")
		return b.String()
	case r.Type == "php":
		b.WriteString("\n    location ~ \\.php$ {\n        fastcgi_pass unix:/run/php-fpm/www.sock;\n        include fastcgi_params;\n    }\n")
	}
	b.WriteString("\n    location / {\n        try_files $uri $uri/ =404;\n    }\n}\n")
	return b.String()
}

// demoDrupalSnippet: the demo's snippet already passes the per-site settings on.
const demoDrupalSnippet = `location ~ '\.php$|^/update.php' {
    fastcgi_split_path_info ^(.+?\.php)(|/.*)$;
    include fastcgi_params;
    fastcgi_pass unix:/run/php-fpm/www.sock;
    fastcgi_param PHP_VALUE $site_php_value;
}
`

const demoNginxConf = `http {
    log_format  main  '$remote_addr - $remote_user [$time_local] "$request" '
                      '$status $body_bytes_sent "$http_referer" '
                      '"$http_user_agent" "$http_x_forwarded_for"';

    access_log  /var/log/nginx/access.log  main;
}
`

// phpFiles reads /etc/php.ini and then /etc/php.d/*.ini (sorted), as PHP loads them.
func phpFiles(root string) []string {
	var texts []string
	read := func(p string) {
		if b, err := os.ReadFile(p); err == nil {
			texts = append(texts, string(b))
		}
	}
	read(filepath.Join(root, "/etc/php.ini"))
	extra, _ := filepath.Glob(filepath.Join(root, "/etc/php.d/*.ini"))
	sort.Strings(extra)
	for _, f := range extra {
		read(f)
	}
	return texts
}

// demoSamples is a made-up month: a quiet server with a php-fpm pile-up and 5xx burst 5 h ago, a memory squeeze 3 h ago,
// a MariaDB lock pile-up 2 h ago, a 20 minute hole in the data 9 h ago and a long slow spell 3 days ago.
func demoSamples(since time.Time) []sample.Row {
	now := time.Now().Truncate(time.Minute)
	var rows []sample.Row
	for t := since.Truncate(time.Minute); t.Before(now); t = t.Add(time.Minute) {
		ago := now.Sub(t)
		i := int(t.Unix() / 60)
		in := func(start, length time.Duration) bool { return ago <= start && ago > start-length }
		if in(9*time.Hour, 20*time.Minute) {
			continue
		}
		r := sample.Row{T: t.Unix(), Load: 0.2 + 0.1*float64(i%7)/7, Mem: uint64(250 + i%9), Swap: 430, FPM: 2 + i%2, Conns: 1 + i%4,
			Reqs: 20 + i%15, DB: 1, DBRun: 1 + i%2, DBCon: 4 + i%3}
		if in(5*time.Hour, 12*time.Minute) {
			r.FPM, r.Load, r.E5xx, r.Reqs = 6, 2.4, 25+i%6, 70
		}
		if in(3*time.Hour, 6*time.Minute) {
			r.Mem, r.Swap = uint64(70+i%10), 900
		}
		if in(2*time.Hour, 8*time.Minute) {
			r.DBRun, r.DBLck, r.DBCon = 5+i%3, 2+i%3, 12
		}
		if in(72*time.Hour, 40*time.Minute) {
			r.FPM, r.Load, r.E5xx, r.Reqs, r.Swap = 6, 3.1, 8+i%5, 90, 700
		}
		rows = append(rows, r)
	}
	return rows
}

// demoSnapshots: one at the start of the php-fpm pile-up 5 h ago, one for the lock waits 2 h ago.
func demoSnapshots(since time.Time) []sample.Snap {
	now := time.Now().Truncate(time.Minute)
	var out []sample.Snap
	for _, s := range []sample.Snap{
		{T: now.Add(-5*time.Hour + 3*time.Minute), Why: "php-fpm at its worker limit (6/6); 25 server errors (5xx) in 70 requests"},
		{T: now.Add(-2*time.Hour + 3*time.Minute), Why: "InnoDB row-lock waits (3 at once)"},
	} {
		if !s.T.Before(since) {
			s.Path = "demo:" + s.T.Format("20060102-150405")
			out = append(out, s)
		}
	}
	return out
}

func demoSnapshot(path string) []string {
	return []string{"tsa snapshot (demo) " + strings.TrimPrefix(path, "demo:"), "Why: made-up incident",
		"Mode: careful (timeout 5s, nice 10). Took 1.30s.", "", "== Processes by memory ==", "    PID     RSS  COMMAND",
		"   1204   311 M  /usr/sbin/mariadbd", "   2210    64 M  php-fpm: pool www", "", "== Server errors (5xx) since the last sample: status, site, request ==",
		"    18 × 502 peter-epp.dev POST /api/contact"}
}

// demoSar: quiet disk and CPU, with I/O wait and swapping around the memory squeeze 3 h ago and a steal spell 6 h ago.
func demoSar(since, to time.Time) []sample.SarPoint {
	now := time.Now().Truncate(time.Minute)
	var out []sample.SarPoint
	for t := since.Truncate(time.Minute); t.Before(to); t = t.Add(time.Minute) {
		ago := now.Sub(t)
		i := int(t.Unix() / 60)
		p := sample.SarPoint{T: t.Unix(), IOWait: 0.2 + float64(i%5)*0.1, Steal: float64(i%3) * 0.05}
		if ago <= 3*time.Hour && ago > 3*time.Hour-9*time.Minute {
			p.IOWait, p.Swap = 38+float64(i%7), 420+float64(i%50)
		}
		if ago <= 6*time.Hour && ago > 6*time.Hour-15*time.Minute {
			p.Steal = 14 + float64(i%4)
		}
		out = append(out, p)
	}
	return out
}
