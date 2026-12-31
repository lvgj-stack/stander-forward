// Package nginx manages site files in the ConfigMap mounted by an existing edge.
package nginx

import (
	"errors"
	"fmt"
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
	endpoint     = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*:[0-9]{1,5}$`)
	zoneSize     = regexp.MustCompile(`^zone=[a-zA-Z0-9_]+:[1-8]m$`)
	// Only used to index the files in the UI. nginx -t detects actual vhost conflicts.
	names = regexp.MustCompile(`(?m)(?:^|[;{}])[ \t\r\n]*server_name\s+([^;#{}]+);`)
)

type Policy struct {
	Domains []string
	Targets []string
	// 只在 ApplyRule 的副本上设置。普通原文编辑永远不能选择这一目标。
	ruleTarget string
}

func (p Policy) writable() bool { return len(p.Domains) > 0 && len(p.Targets) > 0 }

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

// The editor preserves the original bytes. Inspect only a conservative subset of
// nginx tokens, then pass the unchanged file to nginx itself for the syntax check.
func (p Policy) validate(content string) error {
	if len(content) > 64<<10 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("站点配置必须为不超过 64 KiB 的 UTF-8 文本")
	}
	var stack []string
	var hosts, listens int
	groups := map[string]bool{}
	var proxies []string

	err := scan(content, func(args []string, end byte) error {
		if end == '}' {
			if len(stack) == 0 {
				return errors.New("多余的 }")
			}
			if len(stack) == 1 && stack[0] == "server" && (hosts != 1 || listens != 1) {
				return errors.New("每个站点需要一条 server_name 和一条 listen 443 ssl")
			}
			stack = stack[:len(stack)-1]
			return nil
		}
		cmd := args[0]
		params := args[1:]
		value := strings.Join(params, " ")
		if len(stack) == 0 {
			switch {
			case cmd == "server" && len(params) == 0 && end == '{':
				hosts, listens = 0, 0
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
				listens++
				if value != "443 ssl" {
					return errors.New("只允许 listen 443 ssl")
				}
			case "server_name":
				hosts++
				for _, host := range params {
					n, err := dns.DomainName(host)
					_, domain, _ := strings.Cut(host, ".")
					if err != nil || n != host || !slices.Contains(p.Domains, domain) {
						return errors.New("只允许已配置泛域名证书覆盖的一级子域名")
					}
				}
			case "location":
				if end != '{' || len(stack) > 8 {
					return errors.New("请检查 location 块")
				}
			case "if":
				if end != '{' || !strings.HasPrefix(value, "($") {
					return errors.New("if 仅支持变量条件")
				}
			case "include":
				switch value {
				case "/etc/nginx/conf.d/proxy_headers.inc", "/etc/nginx/conf.d/proxy_headers_cf.inc", "/etc/nginx/conf.d/cloudflare.inc", "/etc/nginx/conf.d/admin_allow.inc":
				default:
					return errors.New("只能引用已授权的公共片段")
				}
			case "proxy_pass":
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
			case "proxy_ssl_trusted_certificate":
				if value != "/etc/ssl/certs/ca-certificates.crt" {
					return errors.New("仅允许系统 CA 证书")
				}
			case "http2", "client_max_body_size", "return", "add_header", "allow", "deny",
				"limit_req", "limit_req_status", "limit_conn", "limit_conn_status",
				"proxy_buffering", "proxy_request_buffering", "proxy_read_timeout", "proxy_send_timeout",
				"proxy_connect_timeout", "proxy_http_version", "proxy_cookie_flags", "proxy_set_header",
				"proxy_hide_header", "proxy_ssl_server_name", "proxy_ssl_name", "proxy_redirect":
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
	if len(stack) != 0 || hosts == 0 {
		return errors.New("请填写完整的 server 块")
	}
	for _, target := range proxies {
		if !groups[target] && !p.allows(target) {
			return errors.New("proxy_pass 必须指向当前文件的 upstream 或已授权的主机:端口")
		}
	}
	return nil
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
