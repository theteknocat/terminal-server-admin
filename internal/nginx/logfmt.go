package nginx

import (
	"regexp"
	"strings"
)

// mainFormat finds the `log_format main …;` directive (possibly spread over several quoted lines).
var mainFormat = regexp.MustCompile(`(?s)log_format\s+main\s+[^;]*;`)

// LogFormat says what nginx.conf's `main` access log format records, as far as tsa's log parser is concerned.
type LogFormat struct {
	Found bool // there is a `log_format main`
	Known bool // it starts like nginx's "combined" format (what the parser reads), so fields can be appended
	Host  bool // $host (or $server_name) is recorded: which site a line was for
	Times bool // $request_time is recorded: how long a request took
}

// ParseLogFormat reads the main log format out of nginx.conf.
func ParseLogFormat(conf string) LogFormat {
	m := mainFormat.FindString(conf)
	if m == "" {
		return LogFormat{}
	}
	flat := strings.NewReplacer(" ", "", "\t", "", "\n", "", "'", "", `"`, "").Replace(m)
	return LogFormat{Found: true,
		Known: strings.Contains(flat, "$remote_addr-$remote_user[$time_local]$request$status$body_bytes_sent$http_referer$http_user_agent"),
		Host:  strings.Contains(m, "$host") || strings.Contains(m, "$server_name"),
		Times: strings.Contains(m, "$request_time")}
}

// LogFormatHasHost reports whether nginx.conf's `main` log format already records the host.
func LogFormatHasHost(conf string) bool { return ParseLogFormat(conf).Host }

// AddToLogFormat appends the missing fields to the end of the `main` log format: `"$host"` (quoted, so older lines stay
// parseable) and then `$request_time $upstream_response_time`. ok is false when there is nothing to add or the format
// cannot be changed safely (no single-quoted main format; timings already there without the host).
func AddToLogFormat(conf string, host, times bool) (string, bool) {
	loc := mainFormat.FindStringIndex(conf)
	f := ParseLogFormat(conf)
	if loc == nil || (!host || f.Host) && (!times || f.Times) || host && !f.Host && f.Times {
		return conf, false
	}
	def := conf[loc[0]:loc[1]]
	end := strings.LastIndex(def, "'") // the closing quote of the last string piece
	if end < 0 {
		return conf, false
	}
	add := ""
	if host && !f.Host {
		add += ` "$host"`
	}
	if times && !f.Times {
		add += ` $request_time $upstream_response_time`
	}
	def = def[:end] + add + def[end:]
	return conf[:loc[0]] + def + conf[loc[1]:], true
}

// AddHostToLogFormat is AddToLogFormat for the host alone.
func AddHostToLogFormat(conf string) (string, bool) { return AddToLogFormat(conf, true, false) }
