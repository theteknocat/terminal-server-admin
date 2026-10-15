package nginx

import (
	"strings"
	"testing"
)

func TestListFixtures(t *testing.T) {
	vs, err := List("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][3]any{ // domain -> enabled, type, certName
		"peter-epp.dev":      {true, "php", "peter-epp.dev"},
		"misc.peter-epp.dev": {true, "static", "misc.peter-epp.dev"},
		"mementopoodles.ca":  {true, "php", "mementopoodles.ca"},
		"lechiencollars.ca":  {false, "php", "lechiencollars.ca"},
	}
	got := map[string]Vhost{}
	for _, v := range vs {
		got[v.Domain] = v
	}
	for d, w := range want {
		v, ok := got[d]
		if !ok {
			t.Errorf("%s missing", d)
			continue
		}
		if v.Enabled != w[0] || v.Type != w[1] || v.CertName != w[2] {
			t.Errorf("%s: got enabled=%v type=%s cert=%s", d, v.Enabled, v.Type, v.CertName)
		}
	}
	for _, v := range vs {
		if strings.HasPrefix(v.Domain, "www.") {
			t.Errorf("display domain must not start with www.: %s", v.Domain)
		}
		if v.Domain == "_" && !v.Default {
			t.Error("default.conf must be flagged Default")
		}
	}
	if len(got["ai-for-dummies.info"].Names) != 2 {
		t.Errorf("names across both blocks: %v", got["ai-for-dummies.info"].Names)
	}
}
