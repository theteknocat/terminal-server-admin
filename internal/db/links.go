package db

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"sort"
)

// LinksPath is tsa's own record of which site uses which database (MariaDB knows nothing of sites).
const LinksPath = "/etc/tsa/databases.json"

// Links maps a database name to the domains of the sites that use it.
type Links map[string][]string

// ParseLinks reads the links file; a missing or damaged file is no links.
func ParseLinks(s string) Links {
	m := Links{}
	_ = json.Unmarshal([]byte(s), &m)
	if m == nil {
		m = Links{}
	}
	return m
}

// Toggled returns a copy of l with site linked to name, or unlinked if it already was.
func (l Links) Toggled(name, site string) Links {
	m := Links{}
	for k, v := range l {
		m[k] = slices.Clone(v)
	}
	if i := slices.Index(m[name], site); i >= 0 {
		m[name] = slices.Delete(m[name], i, i+1)
	} else {
		m[name] = append(m[name], site)
		sort.Strings(m[name])
	}
	if len(m[name]) == 0 {
		delete(m, name)
	}
	return m
}

// SitesOf lists the databases linked to site, sorted.
func (l Links) SitesOf(site string) []string {
	var out []string
	for name, sites := range l {
		if slices.Contains(sites, site) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// LinksScript writes the complete links file atomically (base64 needs no quoting).
func LinksScript(l Links) string {
	b, _ := json.MarshalIndent(l, "", "  ")
	return "set -e\nmkdir -p -m 755 /etc/tsa\nprintf %s " + base64.StdEncoding.EncodeToString(b) + " | base64 -d > " + LinksPath + ".new && mv " + LinksPath + ".new " + LinksPath + "\necho \"Saved " + LinksPath + "\"\n"
}
