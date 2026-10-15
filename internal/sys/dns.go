package sys

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// DNSCheck returns a warning per name that doesn't resolve, or resolves to an address that isn't one of this
// server's own (certbot's HTTP-01 check needs the name to reach this host). Warnings, not errors: NAT,
// proxies and CDNs can legitimately differ.
func DNSCheck(names []string) []string {
	local := map[string]bool{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				local[ipn.IP.String()] = true
			}
		}
	}
	var out []string
	for _, n := range names {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		ips, err := net.DefaultResolver.LookupHost(ctx, n)
		cancel()
		if err != nil {
			out = append(out, n+" doesn't resolve yet, so certbot will fail")
			continue
		}
		here := false
		for _, ip := range ips {
			here = here || local[ip]
		}
		if !here {
			out = append(out, fmt.Sprintf("%s resolves to %s, which isn't an address of this server (NAT/proxy/CDN?)", n, strings.Join(ips, ", ")))
		}
	}
	return out
}
