package nginx

import (
	"regexp"
	"strings"
)

// mainFormat finds the `log_format main …;` directive (possibly spread over several quoted lines).
var mainFormat = regexp.MustCompile(`(?s)log_format\s+main\s+[^;]*;`)

// LogFormatHasHost reports whether nginx.conf's `main` log format already records the host.
func LogFormatHasHost(conf string) bool {
	m := mainFormat.FindString(conf)
	return strings.Contains(m, "$host") || strings.Contains(m, "$server_name")
}

// AddHostToLogFormat appends "$host" as a final quoted field of the `main` log format, so each access
// line says which site it was for. Older lines stay parseable (the field is optional). ok is false when
// there is no recognisable `main` format to change.
func AddHostToLogFormat(conf string) (string, bool) {
	loc := mainFormat.FindStringIndex(conf)
	if loc == nil || LogFormatHasHost(conf) {
		return conf, false
	}
	def := conf[loc[0]:loc[1]]
	end := strings.LastIndex(def, "'") // the closing quote of the last string piece
	if end < 0 {
		return conf, false
	}
	def = def[:end] + ` "$host"` + def[end:]
	return conf[:loc[0]] + def + conf[loc[1]:], true
}
