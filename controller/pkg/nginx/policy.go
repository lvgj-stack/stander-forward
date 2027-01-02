// Package nginx manages site files on edge Nginx nodes (Kubernetes ConfigMap
// or standalone remote edge-agent hosts).
package nginx

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Mr-LvGJ/stander/pkg/dns"
)

var (
	siteFile     = regexp.MustCompile(`^zz-[a-z0-9][a-z0-9.-]{0,119}\.conf$`)
	configFile   = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.(conf|inc)$`)
	upstreamName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*$`)
	endpoint     = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*|\[[0-9a-fA-F:]+\]):[0-9]{1,5}$`)
	zoneSize     = regexp.MustCompile(`^zone=[a-zA-Z0-9_]+:[1-8]m$`)
	// Only used to index the files in the UI. nginx -t detects actual vhost conflicts.
	names = regexp.MustCompile(`(?m)(?:^|[;{}])[ \t\r\n]*server_name\s+([^;#{}]+);`)
)

type Policy struct {
	Domains         []string
	Targets         []string
	TLSMode         string                // "" / "wildcard" | "acme"
	CertDir         string                // default "/etc/nginx/ssl" (only in acme mode)
	AcmeWebroot     string                // default "/var/www/acme-challenge" (only in acme mode)
	HTTP2Mode       string                // "" / "directive" | "listen" | "off"
	ProxyHeadersInc string                // default "/etc/nginx/conf.d/proxy_headers.inc"
	OriginCerts     map[string]OriginCert // name -> trusted origin CA / pinned server cert
	// 只在 ApplyRule 的副本上设置。普通原文编辑永远不能选择这一目标。
	ruleTarget string
}

func (p Policy) writable() bool { return len(p.Domains) > 0 && len(p.Targets) > 0 }

func (p Policy) tlsMode() string {
	if p.TLSMode == TLSModeACME {
		return TLSModeACME
	}
	return TLSModeWildcard
}

func (p Policy) certDir() string {
	if d := strings.TrimSpace(p.CertDir); d != "" {
		return path.Clean(d)
	}
	return "/etc/nginx/ssl"
}

func (p Policy) acmeWebroot() string {
	if d := strings.TrimSpace(p.AcmeWebroot); d != "" {
		return path.Clean(d)
	}
	return "/var/www/acme-challenge"
}

func (p Policy) http2Mode() string {
	switch p.HTTP2Mode {
	case HTTP2Listen, HTTP2Off:
		return p.HTTP2Mode
	default:
		return HTTP2Directive
	}
}

func (p Policy) proxyHeadersInc() string {
	if s := strings.TrimSpace(p.ProxyHeadersInc); s != "" {
		return path.Clean(s)
	}
	return "/etc/nginx/conf.d/proxy_headers.inc"
}

func (p Policy) allowsOriginCertPath(certPath string) bool {
	for _, c := range p.OriginCerts {
		if c.Path != "" && c.Path == certPath {
			return true
		}
	}
	return false
}

func (p Policy) OriginCertNames() []string {
	if len(p.OriginCerts) == 0 {
		return nil
	}
	out := make([]string, 0, len(p.OriginCerts))
	for k := range p.OriginCerts {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (p Policy) renderOptions(originCertName string) (RuleRenderOptions, error) {
	opts := RuleRenderOptions{
		TLSMode:         p.tlsMode(),
		CertDir:         p.certDir(),
		AcmeWebroot:     p.acmeWebroot(),
		HTTP2Mode:       p.http2Mode(),
		ProxyHeadersInc: p.proxyHeadersInc(),
	}
	if originCertName != "" {
		cert, ok := p.OriginCerts[originCertName]
		if !ok {
			return RuleRenderOptions{}, errors.New("指定的回源证书未在该边缘节点登记")
		}
		c := cert
		opts.OriginCert = &c
	}
	return opts, nil
}

// Only accept literal destinations. A wildcard may match a single service in
// an explicitly trusted Kubernetes namespace, never an arbitrary DNS suffix.
func (p Policy) allows(target string) bool {
	if target != "" && target == p.ruleTarget {
		return true
	}
	if !endpoint.MatchString(target) {
		return false
	}
	service, rest, _ := strings.Cut(target, ".")
	return slices.Contains(p.Targets, target) ||
		(strings.Contains(rest, ".svc.cluster.local") && upstreamName.MatchString(service) &&
			slices.Contains(p.Targets, "*."+rest))
}

type serverState struct {
	hosts         int
	serverHosts   []string
	listen443     int
	listen80      int
	sslCerts      []string
	sslKeys       []string
	hasProxy      bool
	hasRoot       bool
	hasHTTPOnly   bool
	disallowed80  bool
	inAcmeLoc     int
	inRootLoc     int
	locTargets    []string
	returnIn80Bad bool
}

// The editor preserves the original bytes. Inspect only a conservative subset of
// nginx tokens, then pass the unchanged file to nginx itself for the syntax check.
func (p Policy) validate(content string) error {
	if len(content) > 64<<10 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("站点配置必须为不超过 64 KiB 的 UTF-8 文本")
	}
	var stack []string
	var srv serverState
	var hasHTTPSServer bool
	groups := map[string]bool{}
	var proxies []string
	acme := p.tlsMode() == TLSModeACME

	err := scan(content, func(args []string, end byte) error {
		if end == '}' {
			if len(stack) == 0 {
				return errors.New("多余的 }")
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top == "location" && len(srv.locTargets) > 0 {
				last := srv.locTargets[len(srv.locTargets)-1]
				srv.locTargets = srv.locTargets[:len(srv.locTargets)-1]
				if last == "^~ /.well-known/acme-challenge/" {
					srv.inAcmeLoc--
				} else if last == "/" {
					srv.inRootLoc--
				}
			}
			if len(stack) == 0 && top == "server" {
				if srv.hosts != 1 || srv.listen443+srv.listen80 != 1 {
					if acme {
						return errors.New("每个站点需要一条 server_name 和一条 listen 443 ssl（或 ACME 的 listen 80）")
					}
					return errors.New("每个站点需要一条 server_name 和一条 listen 443 ssl")
				}
				if srv.listen80 == 1 {
					if !acme || len(srv.sslCerts) > 0 || len(srv.sslKeys) > 0 || srv.hasProxy || srv.disallowed80 || srv.returnIn80Bad {
						return errors.New("listen 80 仅用于 ACME HTTP-01 验证和 308 跳转 HTTPS")
					}
				} else {
					hasHTTPSServer = true
					if srv.hasRoot || srv.hasHTTPOnly {
						return errors.New("HTTPS 站点不支持 root 或 default_type")
					}
					if acme {
						if len(srv.serverHosts) != 1 || len(srv.sslCerts) != 1 || len(srv.sslKeys) != 1 {
							return errors.New("ACME 边缘的每个 HTTPS 站点需且仅需配置单个域名对应的 ssl_certificate 和 ssl_certificate_key")
						}
						host := srv.serverHosts[0]
						if srv.sslCerts[0] != p.certDir()+"/"+host+".pem" || srv.sslKeys[0] != p.certDir()+"/"+host+".key" {
							return errors.New("ssl_certificate / ssl_certificate_key 必须指向该站点对应的证书路径")
						}
					}
				}
			}
			return nil
		}
		cmd := args[0]
		params := args[1:]
		value := strings.Join(params, " ")
		if len(stack) == 0 {
			switch {
			case cmd == "server" && len(params) == 0 && end == '{':
				srv = serverState{}
			case cmd == "upstream" && upstreamName.MatchString(value) && end == '{':
				groups[value] = true
			case (cmd == "limit_req_zone" || cmd == "limit_conn_zone") && end == ';' && len(params) >= 2 && zoneSize.MatchString(params[1]):
				return nil
			default:
				return errors.New("顶层仅支持 server、upstream 和 1–8m 的限流区")
			}
		} else if stack[0] == "upstream" {
			switch cmd {
			case "server":
				if !p.allows(value) {
					return errors.New("上游不在允许范围内，请使用已授权的主机:端口")
				}
			case "keepalive", "keepalive_timeout", "keepalive_requests":
			default:
				return fmt.Errorf("不支持的 upstream 指令 %s", cmd)
			}
			if end != ';' {
				return errors.New("上游指令缺少分号")
			}
		} else {
			switch cmd {
			case "listen":
				switch {
				case value == "443 ssl" || (p.http2Mode() == HTTP2Listen && value == "443 ssl http2"):
					srv.listen443++
				case acme && value == "80":
					srv.listen80++
				default:
					if acme {
						return errors.New("只允许 listen 443 ssl（或用于 ACME 的 listen 80）")
					}
					return errors.New("只允许 listen 443 ssl")
				}
			case "server_name":
				srv.hosts++
				for _, host := range params {
					n, err := dns.DomainName(host)
					_, domain, _ := strings.Cut(host, ".")
					if err != nil || n != host || !slices.Contains(p.Domains, domain) {
						return errors.New("只允许已配置域名覆盖的一级子域名")
					}
					srv.serverHosts = append(srv.serverHosts, host)
				}
			case "location":
				if end != '{' || len(stack) > 8 {
					return errors.New("请检查 location 块")
				}
				srv.locTargets = append(srv.locTargets, value)
				if value == "^~ /.well-known/acme-challenge/" {
					srv.inAcmeLoc++
				} else if value == "/" {
					srv.inRootLoc++
				} else {
					srv.disallowed80 = true
				}
			case "if":
				if end != '{' || !strings.HasPrefix(value, "($") {
					return errors.New("if 仅支持变量条件")
				}
				srv.disallowed80 = true
			case "include":
				srv.disallowed80 = true
				switch value {
				case "/etc/nginx/conf.d/proxy_headers.inc", "/etc/nginx/conf.d/proxy_headers_cf.inc", "/etc/nginx/conf.d/cloudflare.inc", "/etc/nginx/conf.d/admin_allow.inc", p.proxyHeadersInc():
				default:
					return errors.New("只能引用已授权的公共片段")
				}
			case "proxy_pass":
				srv.hasProxy = true
				proto, addr, ok := strings.Cut(value, "://")
				target, _, _ := strings.Cut(addr, "/")
				if !ok || len(params) != 1 || (proto != "http" && proto != "https") || strings.Contains(value, "$") {
					return errors.New("proxy_pass 仅支持固定的 HTTP 或 HTTPS 上游")
				}
				proxies = append(proxies, target)
			case "access_log":
				if value != "off" {
					return errors.New("站点只能关闭或继承访问日志")
				}
			case "error_log":
				if value != "/dev/null crit" {
					return errors.New("站点不能指定日志文件")
				}
			case "proxy_ssl_verify":
				if value != "on" {
					return errors.New("请启用 HTTPS 上游证书校验")
				}
			case "proxy_ssl_verify_depth":
				if len(params) != 1 || !slices.Contains([]string{"1", "2", "3", "4", "5"}, params[0]) {
					return errors.New("proxy_ssl_verify_depth 仅支持 1–5")
				}
			case "proxy_ssl_trusted_certificate":
				if value != "/etc/ssl/certs/ca-certificates.crt" && !p.allowsOriginCertPath(value) {
					return errors.New("仅允许系统 CA 证书或已登记的回源证书")
				}
			case "ssl_certificate":
				if !acme || len(params) != 1 {
					return errors.New("站点不支持指令 ssl_certificate")
				}
				srv.sslCerts = append(srv.sslCerts, params[0])
			case "ssl_certificate_key":
				if !acme || len(params) != 1 {
					return errors.New("站点不支持指令 ssl_certificate_key")
				}
				srv.sslKeys = append(srv.sslKeys, params[0])
			case "ssl_protocols":
				if !acme || len(params) == 0 {
					return errors.New("站点不支持指令 ssl_protocols")
				}
				for _, proto := range params {
					if proto != "TLSv1.2" && proto != "TLSv1.3" {
						return errors.New("ssl_protocols 仅支持 TLSv1.2 和 TLSv1.3")
					}
				}
			case "ssl_session_timeout":
				if !acme || len(params) != 1 || !sslTimeoutRe.MatchString(params[0]) {
					return errors.New("站点不支持指令 ssl_session_timeout")
				}
			case "ssl_session_cache":
				if !acme || len(params) != 1 || !sslSessionCacheRe.MatchString(params[0]) {
					return errors.New("站点不支持指令 ssl_session_cache")
				}
			case "root":
				if !acme || srv.inAcmeLoc == 0 || value != p.acmeWebroot() {
					return errors.New("站点不支持指令 root")
				}
				srv.hasRoot = true
			case "default_type":
				if !acme || srv.inAcmeLoc == 0 || value != "text/plain" {
					return errors.New("站点不支持指令 default_type")
				}
				srv.hasHTTPOnly = true
			case "return":
				if srv.inRootLoc == 0 || value != "308 https://$host$request_uri" {
					srv.returnIn80Bad = true
				}
			case "http2", "client_max_body_size", "add_header", "allow", "deny",
				"limit_req", "limit_req_status", "limit_conn", "limit_conn_status",
				"proxy_buffering", "proxy_request_buffering", "proxy_read_timeout", "proxy_send_timeout",
				"proxy_connect_timeout", "proxy_http_version", "proxy_cookie_flags", "proxy_set_header",
				"proxy_hide_header", "proxy_ssl_server_name", "proxy_ssl_name", "proxy_redirect":
				srv.disallowed80 = true
			default:
				return fmt.Errorf("站点不支持指令 %s", cmd)
			}
			if end == '{' && cmd != "location" && cmd != "if" {
				return errors.New("意外的配置块")
			}
		}
		if end == '{' {
			stack = append(stack, cmd)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(stack) != 0 || !hasHTTPSServer {
		return errors.New("请填写完整的 server 块")
	}
	for _, target := range proxies {
		if !groups[target] && !p.allows(target) {
			return errors.New("proxy_pass 必须指向当前文件的 upstream 或已授权的主机:端口")
		}
	}
	return nil
}

// ensureCertHosts extracts the sorted unique list of hostnames that require
// per-site TLS certificates in an ACME edge site config.
func ensureCertHosts(content string) []string {
	var stack []string
	var serverHosts []string
	var hasSSL bool
	var out []string
	_ = scan(content, func(args []string, end byte) error {
		if end == '}' {
			if len(stack) == 0 {
				return nil
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(stack) == 0 && top == "server" && hasSSL {
				for _, h := range serverHosts {
					if !slices.Contains(out, h) {
						out = append(out, h)
					}
				}
			}
			return nil
		}
		cmd := args[0]
		params := args[1:]
		if len(stack) == 0 && cmd == "server" && end == '{' {
			serverHosts = nil
			hasSSL = false
		} else if len(stack) == 1 && stack[0] == "server" {
			if cmd == "listen" && len(params) >= 2 && params[0] == "443" && params[1] == "ssl" {
				hasSSL = true
			} else if cmd == "server_name" {
				serverHosts = append(serverHosts, params...)
			}
		}
		if end == '{' {
			stack = append(stack, cmd)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

// Reject ambiguous quoting/escaping instead of interpreting it differently from nginx.
func scan(s string, visit func([]string, byte) error) error {
	var args []string
	line := 1
	for i := 0; i < len(s); {
		switch s[i] {
		case '\n', '\r', ' ', '\t':
			if s[i] == '\n' {
				line++
			}
			i++
		case '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case ';', '{', '}':
			if (s[i] == '}') != (len(args) == 0) {
				return fmt.Errorf("第 %d 行：请检查分号和大括号", line)
			}
			if err := visit(args, s[i]); err != nil {
				return fmt.Errorf("第 %d 行：%w", line, err)
			}
			args = nil
			i++
		case '"', '\'':
			q, start := s[i], i+1
			i++
			for i < len(s) && s[i] != q {
				if s[i] == '\\' || s[i] == '\n' {
					return fmt.Errorf("第 %d 行：不支持转义或跨行字符串", line)
				}
				i++
			}
			if i == len(s) || (i+1 < len(s) && !strings.ContainsRune(" \t\r\n;{)", rune(s[i+1]))) {
				return fmt.Errorf("第 %d 行：请检查引号", line)
			}
			args = append(args, s[start:i])
			i++
		default:
			start := i
			for i < len(s) && !strings.ContainsRune(" \t\r\n;{", rune(s[i])) {
				if strings.ContainsRune("\\\"'#}", rune(s[i])) || (s[i] == '$' && i+1 < len(s) && s[i+1] == '{') {
					return fmt.Errorf("第 %d 行：不支持的转义、引号或分隔符", line)
				}
				i++
			}
			args = append(args, s[start:i])
		}
	}
	if len(args) != 0 {
		return fmt.Errorf("第 %d 行：指令未结束", line)
	}
	return nil
}
