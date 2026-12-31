package nginx

import (
	"strings"
	"testing"
)

var policy = Policy{Domains: []string{"example.org"}, Targets: []string{"app:9000", "*.sites.svc.cluster.local.:8080"}}

const site = `# Preserve comments, multiple vhosts, nested conditions and quoted regexes.
limit_req_zone $binary_remote_addr zone=login:1m rate=5r/m;
upstream app_pool {
    server app:9000;
    keepalive 8;
}
server {
    listen 443 ssl;
    http2 on;
    server_name files.example.org;
    access_log off;
    location = /login {
        if ($request_method != POST) { return 405; }
        if ($http_authorization !~ "^Bearer [a-z]{20}$") { return 401; }
        limit_req zone=login burst=4 nodelay;
        include /etc/nginx/conf.d/proxy_headers.inc;
        proxy_set_header Cookie "";
        proxy_pass http://app_pool/login;
    }
    location / { return 404; }
}
server { listen 443 ssl; server_name more.example.org; location / { proxy_pass http://notes.sites.svc.cluster.local.:8080; } }
`

func TestSitePolicy(t *testing.T) {
	if err := policy.validate(site); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{
		"listen 80;", "root /etc;", "include /etc/nginx/tls/tls.key;", "include /etc/nginx/conf.d/*.inc;",
		"proxy_pass http://$host;", "proxy_pass http://admin;", "proxy_pass http://app:9000@other:80;",
		"proxy_pass http://api.other.svc.cluster.local.:8080;", "proxy_pass http://a.b.sites.svc.cluster.local.:8080;",
		"proxy_pass http://app_pool/$uri;", "alias /;", "access_log /tmp/other;", "server_name example.org;",
		"server_name deep.a.example.org;", "server_name *.example.org;", "server_name example.org.invalid;",
		"proxy_ssl_certificate_key /etc/key;", "if (-f /file) { return 200; }", "add_header X 1; } root /; server {",
		"return 200 \"$x\"; 'root' /;", "return 200 $x\\; root /;", "return 200 ok#; root /;",
		"return 200 ok\u0000;", "return 200 $" + "{host};", "return 200 \"ok\"#; root /;",
		"server app:9000;", "return 200", "return 200 'test;", "return 200 }", "}",
	} {
		if err := policy.validate(strings.Replace(site, "access_log off;", v, 1)); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	for _, s := range []string{"", strings.Repeat(" ", 65537) + site, "keepalive_timeout 10s;\n" + site,
		strings.Replace(site, "server app:9000;", "server admin:80;", 1), strings.Replace(site, "listen 443 ssl;", "", 1),
		strings.Replace(site, "server_name files.example.org;", "", 1), site + "}", site + "server {"} {
		if err := policy.validate(s); err == nil {
			t.Error("accepted invalid config")
		}
	}
}
