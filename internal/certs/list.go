package certs

import (
	"regexp"
	"strconv"
	"strings"
)

type Cert struct {
	Name    string
	Domains []string
	KeyType string
	Expiry  string // YYYY-MM-DD
	Days    int
	Valid   bool
}

var reExpiry = regexp.MustCompile(`Expiry Date: (\d{4}-\d\d-\d\d).*\((VALID|INVALID)[^)]*?(-?\d+) days\)`)

// Parse reads `certbot certificates` output. Unknown lines are ignored.
func Parse(out string) []Cert {
	var cs []Cert
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "Certificate Name:"):
			cs = append(cs, Cert{Name: strings.TrimSpace(strings.TrimPrefix(ln, "Certificate Name:"))})
		case len(cs) == 0:
		case strings.HasPrefix(ln, "Domains:"):
			cs[len(cs)-1].Domains = strings.Fields(strings.TrimPrefix(ln, "Domains:"))
		case strings.HasPrefix(ln, "Key Type:"):
			cs[len(cs)-1].KeyType = strings.TrimSpace(strings.TrimPrefix(ln, "Key Type:"))
		case strings.HasPrefix(ln, "Expiry Date:"):
			if m := reExpiry.FindStringSubmatch(ln); m != nil {
				c := &cs[len(cs)-1]
				c.Expiry, c.Valid = m[1], m[2] == "VALID"
				c.Days, _ = strconv.Atoi(m[3])
			}
		}
	}
	return cs
}
