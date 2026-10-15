// Package certs reads TLS state without root by dialing the local nginx with SNI.
package certs

import (
	"crypto/tls"
	"net"
	"time"
)

// DaysLeft returns whole days until the cert served for host on 127.0.0.1:443 expires.
func DaysLeft(host string) (int, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := tls.DialWithDialer(&d, "tcp", "127.0.0.1:443", &tls.Config{ServerName: host, InsecureSkipVerify: true}) // expiry probe only, no trust decision
	if err != nil {
		return 0, err
	}
	defer c.Close()
	return int(time.Until(c.ConnectionState().PeerCertificates[0].NotAfter).Hours() / 24), nil
}
