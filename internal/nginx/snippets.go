package nginx

import (
	"regexp"
	"strings"
)

// SnippetsDir holds the shared routing snippets that site types include.
const SnippetsDir = "/etc/nginx/snippets"

// Types are the site types the form offers. Each one is a snippet the vhost includes, so the vhost only
// ever contains a single fenced `include` line for it.
var Types = []string{"static", "drupal", "laravel", "php", "spa-api"}

// TypeLabels are the display names, in the same order as Types.
var TypeLabels = []string{"Static files", "Drupal", "Laravel", "Custom PHP", "SPA + PHP API"}

var reTypeInclude = regexp.MustCompile(`^\s*include\s+` + regexp.QuoteMeta(SnippetsDir) + `/(static|drupal|laravel|php|spa-api)\.conf\s*;`)

// SnippetPath is where the snippet for a type lives.
func SnippetPath(t string) string { return SnippetsDir + "/" + t + ".conf" }

const snippetNote = "# Created once by Terminal Server Admin from a template. Edit freely: it is shared by every site\n# that includes it, and the app never overwrites an existing snippet.\n"

// Every PHP location passes the vhost's per-site PHP settings on: `fastcgi_param PHP_VALUE $site_php_value;`. The variable is
// set by the vhost's php fence, and nginx -t fails on a vhost that includes such a snippet without one.

// SnippetTemplate is the content used when a type's snippet doesn't exist yet. Drupal has none on
// purpose: that snippet is yours (it exists on the server) and isn't something to invent.
func SnippetTemplate(t string) string {
	switch t {
	case "static":
		return snippetNote + `
# Serve files from the root; anything missing is a 404
location / {
    try_files $uri $uri/ =404;
}

# No dotfiles (.git, .env) except ACME
location ~ /\.(?!well-known) {
    deny all;
}
`
	case "php":
		return snippetNote + `
index index.php index.html;

# Front controller: real files first, otherwise index.php
location / {
    try_files $uri $uri/ /index.php?$query_string;
}

# PHP execution via PHP-FPM
location ~ \.php$ {
    try_files $uri =404;
    include fastcgi_params;
    fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    fastcgi_pass unix:/run/php-fpm/www.sock;
    fastcgi_param PHP_VALUE $site_php_value;
}

# No dotfiles (.git, .env) except ACME
location ~ /\.(?!well-known) {
    deny all;
}
`
	case "spa-api":
		return snippetNote + `# A single-page app (Vue/Vite: the document root is the built dist/ folder) with a PHP API.
# Convention: the API sits beside the document root, e.g. <site>/dist and <site>/api/public,
# and everything under /api/ goes to its front controller.
# add_header in a location replaces the inherited headers, so HSTS is repeated where it's used.

location ^~ /api/ {
    fastcgi_pass unix:/run/php-fpm/www.sock;
    fastcgi_param PHP_VALUE $site_php_value;
    fastcgi_param SCRIPT_FILENAME $realpath_root/../api/public/index.php;
    fastcgi_param SCRIPT_NAME /api/index.php;
    include fastcgi_params;
}

# Hashed build assets: cache for a year
location ^~ /assets/ {
    expires 1y;
    add_header Cache-Control "public, immutable";
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
    try_files $uri =404;
}

# The app shell is never cached; unknown paths fall back to the SPA
location / {
    add_header Cache-Control "no-cache";
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
    try_files $uri $uri.html /index.html;
}

# No dotfiles (.git, .env) except ACME
location ~ /\.(?!well-known) {
    deny all;
}
`
	case "laravel":
		return snippetNote + `# The site's document root must be the app's public/ directory.

index index.php;
charset utf-8;

location / {
    try_files $uri $uri/ /index.php?$query_string;
}

location = /favicon.ico { access_log off; log_not_found off; }
location = /robots.txt  { access_log off; log_not_found off; }

error_page 404 /index.php;

# Only index.php is executed
location ~ ^/index\.php(/|$) {
    fastcgi_pass unix:/run/php-fpm/www.sock;
    fastcgi_param PHP_VALUE $site_php_value;
    fastcgi_param SCRIPT_FILENAME $realpath_root$fastcgi_script_name;
    include fastcgi_params;
    fastcgi_hide_header X-Powered-By;
}

# No dotfiles except ACME
location ~ /\.(?!well-known).* {
    deny all;
}
`
	}
	return ""
}

// DocrootWarning says when a docroot doesn't look like the web directory of that site type's framework ("" if fine or unknown).
// The code is deployed one level up and only this directory is served.
func DocrootWarning(typ, docroot string) string {
	d := strings.TrimRight(docroot, "/")
	switch typ {
	case "laravel":
		if !strings.HasSuffix(d, "/public") {
			return "Laravel serves from the app's public/ directory; this docroot doesn't end in /public."
		}
	case "drupal":
		if !strings.HasSuffix(d, "/web") && !strings.HasSuffix(d, "/docroot") {
			return "Drupal serves from its web/ (or docroot/) directory; this docroot doesn't end in either."
		}
	}
	return ""
}
