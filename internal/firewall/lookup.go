package firewall

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"tsa/internal/clean"
)

// Info is what the lookups found out about an address. A zero Prefix means unknown.
type Info struct {
	Owner       string // organisation, else the registry's network name
	Country     string
	ASN, ASName string
	Registered  netip.Prefix // the block the registry lists for this address (RDAP)
	Announced   netip.Prefix // the prefix the owner announces in BGP (Team Cymru)
	Err         string       // set when nothing could be looked up
}

// Lookup asks RDAP (via rdap.org) and Team Cymru's DNS service. Either may fail; Err is set only if both do.
func Lookup(ctx context.Context, ip netip.Addr) Info {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var in Info
	var e1, e2 error
	if body, err := httpGet(ctx, "https://rdap.org/ip/"+ip.String()); err != nil {
		e1 = err
	} else {
		e1 = parseRDAP(body, ip, &in)
	}
	var r net.Resolver
	if txt, err := r.LookupTXT(ctx, cymruName(ip)); err != nil {
		e2 = err
	} else if e2 = parseCymru(strings.Join(txt, ""), &in); e2 == nil && in.ASN != "" {
		if t, err := r.LookupTXT(ctx, "AS"+in.ASN+".asn.cymru.com"); err == nil {
			in.ASName = parseCymruAS(strings.Join(t, ""))
		}
	}
	if e1 != nil && e2 != nil {
		in.Err = "lookup failed: " + e1.Error()
	}
	// registry records are written by whoever holds the address block
	in.Owner, in.Country, in.ASName, in.Err = clean.Text(in.Owner), clean.Text(in.Country), clean.Text(in.ASName), clean.Text(in.Err)
	return in
}

func httpGet(ctx context.Context, url string) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("Accept", "application/rdap+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func cymruName(ip netip.Addr) string {
	if ip.Is4() {
		b := ip.As4()
		return fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com", b[3], b[2], b[1], b[0])
	}
	h := fmt.Sprintf("%032x", ip.As16())
	var nib []string
	for i := len(h) - 1; i >= 0; i-- {
		nib = append(nib, string(h[i]))
	}
	return strings.Join(nib, ".") + ".origin6.asn.cymru.com"
}

// parseCymru reads "15169 | 8.8.8.0/24 | US | arin | 2023-12-28" (several ASNs may share the first field).
func parseCymru(s string, in *Info) error {
	f := strings.Split(s, "|")
	if len(f) < 3 {
		return fmt.Errorf("no BGP origin found")
	}
	if as := strings.Fields(f[0]); len(as) > 0 {
		in.ASN = as[0]
	}
	if p, err := netip.ParsePrefix(strings.TrimSpace(f[1])); err == nil {
		in.Announced = p
	}
	if in.Country == "" {
		in.Country = strings.TrimSpace(f[2])
	}
	return nil
}

// parseCymruAS reads "15169 | US | arin | 2000-03-30 | GOOGLE, US" and returns the name.
func parseCymruAS(s string) string {
	f := strings.Split(s, "|")
	return strings.TrimSpace(f[len(f)-1])
}

type rdapDoc struct {
	Name    string `json:"name"`
	Country string `json:"country"`
	Cidrs   []struct {
		V4     string `json:"v4prefix"`
		V6     string `json:"v6prefix"`
		Length int    `json:"length"`
	} `json:"cidr0_cidrs"`
	Entities []struct {
		Roles []string `json:"roles"`
		VCard []any    `json:"vcardArray"`
	} `json:"entities"`
}

func parseRDAP(body []byte, ip netip.Addr, in *Info) error {
	var d rdapDoc
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	in.Owner, in.Country = d.Name, d.Country
	for _, e := range d.Entities {
		if fn := vcardFN(e.VCard); fn != "" && contains(e.Roles, "registrant") {
			in.Owner = fn + " (" + d.Name + ")"
			break
		}
	}
	for _, c := range d.Cidrs {
		s := c.V4
		if s == "" {
			s = c.V6
		}
		if p, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", s, c.Length)); err == nil && p.Contains(ip) {
			if !in.Registered.IsValid() || p.Bits() > in.Registered.Bits() {
				in.Registered = p
			}
		}
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// vcardFN digs the "fn" (formatted name) out of a jCard: ["vcard", [["fn", {}, "text", "Google LLC"], ...]].
func vcardFN(v []any) string {
	if len(v) < 2 {
		return ""
	}
	props, _ := v[1].([]any)
	for _, p := range props {
		pr, _ := p.([]any)
		if len(pr) >= 4 && pr[0] == "fn" {
			s, _ := pr[3].(string)
			return s
		}
	}
	return ""
}
