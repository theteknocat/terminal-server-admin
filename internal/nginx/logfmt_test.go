package nginx

import (
	"strings"
	"testing"
)

const mainConf = `http {
    log_format  main  '$remote_addr - $remote_user [$time_local] "$request" '
                      '$status $body_bytes_sent "$http_referer" '
                      '"$http_user_agent" "$http_x_forwarded_for"';

    access_log  /var/log/nginx/access.log  main;
}
`

func TestAddHostToLogFormat(t *testing.T) {
	if ParseLogFormat(mainConf).Host {
		t.Fatal("stock format has no host")
	}
	out, ok := AddToLogFormat(mainConf, true, false)
	if !ok || !strings.Contains(out, `"$http_x_forwarded_for" "$host"';`) {
		t.Fatalf("host not appended:\n%s", out)
	}
	if !ParseLogFormat(out).Host {
		t.Error("should now report the host")
	}
	if _, ok := AddToLogFormat(out, true, false); ok {
		t.Error("must be idempotent")
	}
	if strings.Replace(out, ` "$host"`, "", 1) != mainConf {
		t.Error("nothing but the host field may change")
	}
	if _, ok := AddToLogFormat("http { }", true, false); ok {
		t.Error("no main format -> nothing to change")
	}
}

func TestAddTimingsToLogFormat(t *testing.T) {
	if f := ParseLogFormat(mainConf); !f.Found || !f.Known || f.Host || f.Times {
		t.Fatalf("plain format: %+v", f)
	}
	both, ok := AddToLogFormat(mainConf, true, true)
	if !ok || !strings.Contains(both, `"$host" $request_time $upstream_response_time'`) {
		t.Fatalf("both: %v\n%s", ok, both)
	}
	if f := ParseLogFormat(both); !f.Host || !f.Times {
		t.Fatalf("after: %+v", f)
	}
	if _, ok := AddToLogFormat(both, true, true); ok {
		t.Error("changed a complete format")
	}
	// the host already there (the `H` change of before): only the timings are appended, after it
	withHost, _ := AddToLogFormat(mainConf, true, false)
	out, ok := AddToLogFormat(withHost, true, true)
	if !ok || strings.Count(out, "$host") != 1 || !strings.Contains(out, `"$host" $request_time`) {
		t.Fatalf("timings after host: %v\n%s", ok, out)
	}
	// timings without a host cannot be fixed by appending (the parser wants the host before the times)
	timesOnly, _ := AddToLogFormat(mainConf, false, true)
	if _, ok := AddToLogFormat(timesOnly, true, false); ok {
		t.Error("appended the host after the timings")
	}
	if f := ParseLogFormat("log_format main '$remote_addr $request';"); f.Known {
		t.Error("a custom format counted as known")
	}
	if f := ParseLogFormat("events {}"); f.Found {
		t.Error("found a format in nothing")
	}
}
