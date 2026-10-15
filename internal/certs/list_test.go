package certs

import (
	"os"
	"testing"
)

func TestParse(t *testing.T) {
	b, err := os.ReadFile("../../testdata/certbot-certificates.txt")
	if err != nil {
		t.Fatal(err)
	}
	cs := Parse(string(b))
	if len(cs) < 4 {
		t.Fatalf("got %d certs", len(cs))
	}
	c := cs[0]
	if c.Name != "ai-for-dummies.info" || len(c.Domains) != 2 || c.KeyType != "ECDSA" || c.Expiry != "2027-01-10" || c.Days != 87 || !c.Valid {
		t.Errorf("bad parse: %+v", c)
	}
}
