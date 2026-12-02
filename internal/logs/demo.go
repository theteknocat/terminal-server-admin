package logs

import (
	"fmt"
	"math/rand"
	"time"
)

// Demo fakes a busy server so the logs screen can be judged without one (`tsa --demo`).
type Demo struct {
	r    *rand.Rand
	last time.Time
}

var (
	demoSites = []string{"peter-epp.dev", "marina.example.com", "ai-for-dummies.info", "misc.peter-epp.dev", "stats.peter-epp.dev"}
	demoPaths = []string{"/", "/", "/favicon.ico", "/assets/index-4f2a9c.js", "/assets/app-91b0de.css", "/api/projects", "/api/contact", "/robots.txt",
		"/sitemap.xml", "/blog/poodle-grooming-tips-for-the-winter-months-and-everything-in-between", "/wp-login.php", "/.env", "/admin/config.php", "/index.php?id=1%27%20OR%20%271%27=%271"}
	demoAgents = []string{
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Linux; Android 16; SM-S921U) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "curl/8.9.1", "python-requests/2.32.3"}
	demoClients = []string{"204.236.254.102", "3.231.102.4", "66.249.66.1", "172.71.2.34", "172.71.98.140", "198.51.100.23", "203.0.113.77"}
)

func NewDemo() *Demo {
	return &Demo{r: rand.New(rand.NewSource(7)), last: time.Now().Add(-3 * time.Hour)}
}

func (d *Demo) one(t time.Time, withSite bool) []Entry {
	site := demoSites[d.r.Intn(len(demoSites))]
	path := demoPaths[d.r.Intn(len(demoPaths))]
	client := demoClients[d.r.Intn(len(demoClients))]
	agent := demoAgents[d.r.Intn(len(demoAgents))]
	status := []int{200, 200, 200, 200, 200, 200, 304, 301, 404, 404, 403, 499, 500, 502}[d.r.Intn(14)]
	if path == "/wp-login.php" || path == "/.env" {
		status = 404
	}
	bytes := int64(d.r.Intn(90000))
	host := ""
	if withSite {
		host = site
	}
	raw := fmt.Sprintf(`%s - - [%s] "GET %s HTTP/2.0" %d %d "-" "%s" "-"`, client, t.Format("02/Jan/2006:15:04:05 -0700"), path, status, bytes, agent)
	if withSite {
		raw += fmt.Sprintf(` "%s"`, host)
	}
	es := []Entry{{Time: t, Src: "access", Site: host, Client: client, Raw: raw, Status: status, Method: "GET", Path: path, Proto: "HTTP/2.0",
		Bytes: bytes, Agent: agent}}
	if status >= 500 || (status == 404 && d.r.Intn(3) == 0) {
		msg := fmt.Sprintf(`open() "/var/www/vhosts/%s%s" failed (2: No such file or directory)`, site, path)
		level := "error"
		if status >= 500 {
			msg = `connect() to unix:/run/php-fpm/www.sock failed (11: Resource temporarily unavailable) while connecting to upstream`
		}
		if status == 404 && d.r.Intn(4) == 0 {
			level, msg = "warn", `an upstream response is buffered to a temporary file /var/lib/nginx/tmp/fastcgi/3/00/0000000003 while reading upstream`
		}
		eraw := fmt.Sprintf(`%s [%s] 1553217#1553217: *%d %s, client: %s, server: %s, request: "GET %s HTTP/2.0", host: "%s"`,
			t.Format("2006/01/02 15:04:05"), level, 30000+d.r.Intn(999), msg, client, site, path, site)
		es = append(es, Entry{Time: t, Src: "error", Level: level, Site: site, Client: client, Raw: eraw, Msg: msg, Request: "GET " + path + " HTTP/2.0", Host: site})
	}
	return es
}

func (d *Demo) Load(want int) ([]Entry, error) {
	var all []Entry
	for t := d.last; t.Before(time.Now()); t = t.Add(time.Duration(5+d.r.Intn(40)) * time.Second) {
		all = append(all, d.one(t, t.After(time.Now().Add(-2*time.Hour)))...) // the oldest hour predates the log_format change
		d.last = t
	}
	return all, nil
}

func (d *Demo) Poll() ([]Entry, error) {
	var all []Entry
	for i := d.r.Intn(4); i > 0; i-- {
		all = append(all, d.one(time.Now(), true)...)
	}
	return all, nil
}
