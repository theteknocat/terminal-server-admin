package sys

import (
	"errors"
	"math"
	"strings"
	"time"
)

// DemoMetrics fabricates wobbling numbers for t (a sample index) so the UI can be judged without a server.
func DemoMetrics(t int) Metrics {
	f := float64(t)
	l := 0.9 + 0.6*math.Sin(f/9) + 0.25*math.Sin(f/2.3)
	mem := 0.50 + 0.08*math.Sin(f/14) + 0.02*math.Sin(f/3)
	const mb = 1 << 20
	return Metrics{
		Load: [3]float64{math.Max(0.05, l), math.Max(0.05, l*0.9), math.Max(0.05, l*0.8)}, CPUs: 2,
		MemTotal: 765 * mb, MemUsed: uint64(mem * 765 * mb),
		SwapTotal: 1024 * mb, SwapUsed: 1008 * mb,
		DiskTotal: 25 << 30, DiskUsed: 8600 << 20,
		Uptime: 12*24*time.Hour + 4*time.Hour + time.Duration(t*2)*time.Second,
	}
}

// DemoRunner fakes command output. Renewing misc.peter-epp.dev always fails, to exercise the error UI.
type DemoRunner struct{}

type step struct {
	line string
	fail string
}

func (DemoRunner) Start(script string) <-chan Event {
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		for _, s := range demoSteps(script) {
			time.Sleep(380 * time.Millisecond)
			if s.fail != "" {
				ch <- Event{Done: true, Err: errors.New(s.fail)}
				return
			}
			ch <- Event{Line: s.line}
		}
		ch <- Event{Done: true}
	}()
	return ch
}

func demoSteps(script string) []step {
	var out []step
	add := func(ls ...string) {
		for _, l := range ls {
			out = append(out, step{line: l})
		}
	}
	switch {
	case strings.Contains(script, "certonly"):
		f := strings.Fields(script)
		cn := ""
		for i, w := range f {
			if w == "--cert-name" && i+1 < len(f) {
				cn = strings.Trim(f[i+1], "'")
			}
		}
		add("Backed up the vhost file to /var/backups/tsa", "Updated the HTTP server block for the new names",
			"nginx: configuration file /etc/nginx/nginx.conf test is successful", "nginx reloaded", "Checking certificate issuance (dry run)")
		if strings.Contains(cn, "bad") { // demo: any domain containing "bad" fails validation
			add("Simulating a certificate request for "+cn+" and www."+cn,
				"Challenge failed for domain "+cn, "Detail: DNS problem: NXDOMAIN looking up A for "+cn,
				"Dry run failed: no certificate was issued", "Restoring the previous configuration", "Restored")
			out = append(out, step{fail: "exit status 1"})
			return out
		}
		add("The dry run was successful.", "Issuing the certificate", "Successfully received certificate.",
			"Certificate is saved at: /etc/letsencrypt/live/"+cn+"/fullchain.pem", "Wrote the final vhost file",
			"nginx: configuration file /etc/nginx/nginx.conf test is successful", "nginx reloaded")
	case strings.Contains(script, "--cert-name"):
		f := strings.Fields(script)
		name := ""
		for i, w := range f {
			if w == "--cert-name" && i+1 < len(f) {
				name = strings.Trim(f[i+1], "'")
			}
		}
		add("Saving debug log to /var/log/letsencrypt/letsencrypt.log",
			"Processing /etc/letsencrypt/renewal/"+name+".conf",
			"Renewing an existing certificate for "+name)
		if name == "misc.peter-epp.dev" && strings.Contains(script, "certbot renew") { // renewing it fails; deleting works
			add("Failed to renew certificate "+name+" with error: Some challenges have failed.",
				"Challenge failed for domain "+name,
				"http-01 challenge for "+name,
				"Hint: The Certificate Authority failed to download the temporary challenge files created by Certbot.")
			out = append(out, step{fail: "exit status 1"})
			return out
		}
		add("", "Congratulations, all renewals succeeded:",
			"  /etc/letsencrypt/live/"+name+"/fullchain.pem (success)",
			"nginx: the configuration file /etc/nginx/nginx.conf syntax is ok",
			"nginx: configuration file /etc/nginx/nginx.conf test is successful")
	case strings.Contains(script, "nginx -t") && strings.Contains(script, "kennel.example.com"):
		// demo: enabling this site fails validation (no certificate), exercising the restore path
		add("Backed up /etc/nginx/vhosts.d/kennel.example.com.conf.disabled to /var/backups/tsa",
			"Renamed kennel.example.com.conf.disabled -> kennel.example.com.conf",
			`nginx: [emerg] cannot load certificate "/etc/letsencrypt/live/kennel.example.com/fullchain.pem": No such file or directory`,
			"nginx: configuration file /etc/nginx/nginx.conf test failed",
			"nginx -t failed, restoring previous state", "Restored")
		out = append(out, step{fail: "exit status 1"})
		return out
	case strings.Contains(script, "nginx -t"):
		add("Backed up to /var/backups/tsa", "Changed vhost file",
			"nginx: the configuration file /etc/nginx/nginx.conf syntax is ok",
			"nginx: configuration file /etc/nginx/nginx.conf test is successful", "nginx reloaded")
	case strings.Contains(script, "--dry-run"):
		add("Saving debug log to /var/log/letsencrypt/letsencrypt.log", "")
		for _, n := range []string{"ai-for-dummies.info", "marina.example.com", "misc.peter-epp.dev", "peter-epp.dev"} {
			add("Processing /etc/letsencrypt/renewal/"+n+".conf", "Simulating renewal of an existing certificate for "+n)
		}
		add("", "Congratulations, all simulated renewals succeeded:")
	case strings.Contains(script, "list-timers"):
		add("NEXT                        LEFT      LAST                        PASSED  UNIT                ACTIVATES",
			"Wed 2026-10-15 03:41:00 UTC 5h 12min  Wed 2026-10-14 15:41:00 UTC 6h ago  certbot-renew.timer certbot-renew.service", "",
			"1 timers listed.")
	case strings.Contains(script, "--setup-journal") || strings.Contains(script, "--install-sample"):
		if strings.Contains(script, "--setup-journal") {
			add("▸ Persistent journal", "wrote /etc/systemd/journald.conf.d/tsa.conf", "systemctl restart ok", "systemctl kill ok")
		}
		if strings.Contains(script, "--install-sample") {
			add("▸ Health recording timer", "wrote /etc/systemd/system/tsa-sample.service", "wrote /etc/systemd/system/tsa-sample.timer", "systemctl daemon-reload ok", "systemctl enable ok")
		}
	case strings.Contains(script, "--remove-entry"):
		add("Unblocked (demo)", "Note removed")
	case strings.Contains(script, "--add-entry"):
		add("Blocked (demo)", "Note saved")
	case strings.Contains(script, "unbanip"):
		add("1")
	default:
		add("(demo) nothing to do")
	}
	return out
}
