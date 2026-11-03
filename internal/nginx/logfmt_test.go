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
	if LogFormatHasHost(mainConf) {
		t.Fatal("stock format has no host")
	}
	out, ok := AddHostToLogFormat(mainConf)
	if !ok || !strings.Contains(out, `"$http_x_forwarded_for" "$host"';`) {
		t.Fatalf("host not appended:\n%s", out)
	}
	if !LogFormatHasHost(out) {
		t.Error("should now report the host")
	}
	if _, ok := AddHostToLogFormat(out); ok {
		t.Error("must be idempotent")
	}
	if strings.Replace(out, ` "$host"`, "", 1) != mainConf {
		t.Error("nothing but the host field may change")
	}
	if _, ok := AddHostToLogFormat("http { }"); ok {
		t.Error("no main format -> nothing to change")
	}
}
