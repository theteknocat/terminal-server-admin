package ui

import "testing"

func TestFirewallFixtureSource(t *testing.T) {
	s := newSource(Opts{Root: "../../testdata"}).Firewall()
	if s.Err != "" || s.JailErr != "" || len(s.Jails) != 1 || len(s.Findings) != 4 {
		t.Fatalf("%+v", s)
	}
}
