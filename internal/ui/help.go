package ui

import "strings"

func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func (a *App) openHelp() {
	a.pager = &pager{title: "Help · managed blocks & custom config", lines: helpLines(max(40, a.w-12)), help: true}
}

func helpLines(w int) []string {
	var l []string
	h := func(s string) {
		if len(l) > 0 {
			l = append(l, "")
		}
		l = append(l, "## "+s)
	}
	p := func(s string) { l = append(l, wrap(s, w)...) }
	b := func(s string) {
		for i, x := range wrap(s, w-4) {
			pre := "  • "
			if i > 0 {
				pre = "    "
			}
			l = append(l, pre+x)
		}
	}
	code := func(ss ...string) {
		for _, s := range ss {
			l = append(l, "    "+s)
		}
	}

	h("Adding a site (n on Sites)")
	p("Domain, docroot (default /var/www/vhosts/<domain>; a relative path is anchored there), site type, canonical host and upload size. The vhost is generated in the same layout the settings form edits: a port-80 ACME block, an optional separate www redirect block, and the HTTPS block with the type snippet. A two-label domain also gets www; a subdomain never does.")
	p("Creating runs one staged job: make the webroot (only if missing), HTTP-only vhost, reload, certbot dry run, certbot issue, full vhost, nginx -t, reload. If anything fails the new vhost is removed. The domain must resolve to this server (you get a warning to continue past).")

	h("What the settings form manages")
	p("Press enter on a site. The form has three tabs: Site, PHP and Certificate. Move to the tab bar with up, switch with left/right (or alt+1/2/3). The form rewrites only:")
	b("server_name: port 80 serves the domain plus www.<domain>, always; the HTTPS blocks follow the canonical-host choice")
	b("the server-level root and the ssl_certificate paths")
	b("canonical: a separate HTTPS server block that 301s the non-canonical name (fenced; a hand-written one is recognised and only replaced when you change the mode)")
	b("fenced lines inside the main HTTPS block: upload (client_max_body_size), type (one include of a routing snippet) and, for PHP sites, php (the per-site PHP settings)")
	b("logs: a fenced access_log/error_log pair in every server block, so the site logs to /var/log/nginx/<domain>.access.log and <domain>.error.log. Saving a site that doesn't have it yet adds it (old entries stay in the main logs); a domain change renames the files, rotated copies included, so the names always match the site. A hand-written access_log/error_log in the file is left alone and nothing is added.")
	p("The fences look like this, and the app adds an explanatory comment at the top of the file the first time it writes one:")
	code("# tsa:begin upload (managed by Terminal Server Admin; ...)",
		"client_max_body_size 64M;",
		"# tsa:end upload")
	p("Everything else in the file is yours and is never touched.")

	h("Per-site PHP settings")
	p("The PHP tab sets, for one site, the max upload size (upload_max_filesize), max input size (post_max_size), memory limit, max execution time and max input vars. Sizes are plain numbers in MB. A blank field uses the server-wide php.ini value (shown as the placeholder). The input size follows the upload size (upload + 8 MB) until you type over it. PHP-FPM keeps its single shared pool: the values travel with each request.")
	p("How it works: the site's HTTPS block gets a fence that sets a variable, and the PHP location passes it to PHP-FPM:")
	p("    # tsa:begin php")
	p("    set $site_php_value \"upload_max_filesize=64M\\npost_max_size=72M\";")
	p("    # tsa:end php")
	p("    ... in the PHP location:  fastcgi_param PHP_VALUE $site_php_value;")
	p("Saving a PHP site adds that last line for you, marked with a comment: to hand-written PHP locations in the vhost, and to the shared snippet its type includes (drupal.conf, php.conf, ...). The shared snippet waits until every vhost that includes it has the php fence (otherwise nginx -t would fail for those), so with two Drupal sites, save both. The review shows the exact change and keeps a backup.")
	p("nginx's request body limit follows PHP: /etc/nginx/conf.d/tsa-php.conf holds client_max_body_size = php.ini's post_max_size for every site, and a site only gets its own client_max_body_size when it overrides the input size. The app rewrites that file when you save a PHP site and php.ini's value has changed. Clearing all of a site's PHP fields leaves an empty fence (so the snippet's variable stays defined), removes the site's own body limit, and the site falls back to the defaults. A script can still override these with ini_set().")

	h("Adding your own config")
	p("Put it anywhere in the server block OUTSIDE the fences: open the site (enter), choose Edit manually (or v, then e), add your lines, ctrl+s to review the diff, then Apply. Example: the API locations on peter-epp.dev sit in the HTTPS block like this:")
	code("server {",
		"    listen 443 ssl http2;",
		"    server_name peter-epp.dev www.peter-epp.dev;",
		"    # tsa:begin upload (managed by ...)",
		"    client_max_body_size 64M;",
		"    # tsa:end upload",
		"",
		"    root /var/www/vhosts/portfolio-site/dist;",
		"    ...",
		"    # --- custom: everything from here is yours ---",
		"    location ^~ /api/ {",
		"        alias /var/www/vhosts/portfolio-site/api/public/;",
		"        try_files $uri $uri/ @api;",
		"    }",
		"    location @api {",
		"        fastcgi_pass unix:/run/php-fpm/www.sock;",
		"        fastcgi_param SCRIPT_FILENAME /var/www/vhosts/portfolio-site/api/public/index.php;",
		"        fastcgi_param SCRIPT_NAME /api/index.php;",
		"        include fastcgi_params;",
		"    }",
		"}")

	h("What gets flagged")
	p("The form refuses to open, and cites the line, when:")
	b("a tsa:begin / tsa:end fence is missing, duplicated, mismatched, or moved outside the HTTPS block")
	b("a fenced block contains anything the form didn't generate (custom lines belong outside the fences)")
	b("hand-written routing (a location /, fastcgi_pass or proxy_pass in the file) makes the site type read-only (Custom); the form won't add a snippet that would collide with it")
	b("the file has more than one main HTTPS server block, or a redirect block that isn't a plain www/bare 301 (hand-managed)")
	b("the file has its own client_max_body_size outside the fences (the form won't create a duplicate)")
	p("Fix it in the editor: moving the cited line outside the fence is usually all that's needed.")

	h("Site types are snippets")
	p("Static, Drupal, Laravel, Custom PHP and SPA + PHP API each map to a file in /etc/nginx/snippets/ (static.conf, drupal.conf, laravel.conf, php.conf, spa-api.conf). The vhost only holds one fenced line:")
	code("# tsa:begin type (managed by Terminal Server Admin; ...)",
		"include /etc/nginx/snippets/laravel.conf;",
		"# tsa:end type")
	p("The first time a type is used and its snippet doesn't exist, the save creates it from a template (the review shows the new file). The app never overwrites an existing snippet, and drupal.conf is always yours. Snippets are shared by every site that includes them: edit one and all those sites change. A vhost that already includes one of these snippets by hand is recognised as that type, and the form replaces that line when you switch.")
	p("To convert a site with hand-written routing: delete its own location / (and the PHP/proxy locations) in the editor, then pick a type. Laravel needs the docroot to end in /public. SPA + PHP API expects the API at <docroot>/../api/public/index.php.")

	h("Changing the domain or docroot")
	b("Domain: the config file is renamed to <domain>.conf, the site's log files are renamed to match, a new certificate for the domain and www.<domain> is issued (a dry run first), and the old certificate is left in place. DNS for both names must point at this server.")
	b("Docroot: only server-level root directives that equal the old docroot change. Other lines that mention it (alias, fastcgi paths, ...) are listed as a warning and left alone. Files are not moved.")
	b("Apps that key settings by domain (e.g. Drupal multisite sites/<domain>) need their own update; this app doesn't do that.")

	h("Logs screen")
	p("nginx's access and error logs (current and rotated, gzipped ones included) are merged into one list, newest first (scroll down to go back in time), two lines per entry, always filtered to one site. Enter shows the whole entry with labelled fields and the raw line.")
	p("Hostnames are grouped by vhost: a vhost's names (its domain, www, …) and any other subdomain of its domain (remote.example.com, a probe) sit under the main domain. A HOST column shows each entry's prefix (- for the domain itself); amber means no vhost defines that hostname. Hosts under a domain you don't run are merged into (other hosts), where HOST shows the whole name. (malformed requests) is nginx's catch-all name _, (no vhost) a failed TLS handshake, (by IP) someone using the server's address.")
	b("d: hide or show 444s, where nginx closed the connection on purpose; most of them are probes. c restores them.")
	b("a / e: show or hide the access / error log. 2 3 4 5: show or hide status classes (access entries). s: choose the site from a list (it starts on the first one alphabetically, never the catch-all 0.0.0.0; \"(no site)\" holds access lines that predate the host field). /: search the raw text (enter keeps it, esc clears). c clears the other filters; the site stays.")
	b("Navigation: ctrl+up / ctrl+down (or PgUp / PgDn) move a page; ctrl+left / ctrl+right (or g / G, Home / End) jump to the newest / oldest entry. Terminals can't send the Mac Cmd key, so on a Mac use ctrl+arrows if the system keeps them (Mission Control may), otherwise PgUp/PgDn (fn+up/down) work.")
	b("L: live updates (a new poll every 2 seconds). When the cursor is on the newest entry (the top) the list follows it; scroll back in time and your entry stays put. r reloads from disk, keeping your place.")
	b("Site: error entries carry the site. Access entries only do once nginx's log_format records $host, which it doesn't by default. When no access line has a site, the screen says so; H shows the one-line change to nginx.conf as a diff and applies it with the usual backup, nginx -t and reload. Older lines stay without a site.")
	b("Per-site logs: each <domain>.access.log / <domain>.error.log in /var/log/nginx is read too. Entries from them belong to that site whatever hostname they recorded, so history survives a rename; the HOST column then shows an old name in full. The main logs keep whatever no vhost handled.")
	b("Only the newest few thousand entries per log are loaded, and 20,000 are kept while following.")

	h("Keys")
	p("? opens this page from the lists; F1 opens it from the form and the editor.")
	return l
}
