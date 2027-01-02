package nginx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strings"

	"github.com/Mr-LvGJ/stander/pkg/dns"
)

const rulePrefix = "zz-stander-rule-"

func IsRuleFile(name string) bool { return strings.HasPrefix(name, rulePrefix) }

type RuleSite struct {
	RuleID     int64
	Name       string
	Target     string
	Mode       string
	Preset     string
	OriginCert string
}

// RuleRenderOptions captures edge-level rendering details (TLS mode, HTTP/2
// directive form, proxy headers snippet, and resolved pinned origin cert).
// The zero value matches the original single-edge Kubernetes wildcard setup.
type RuleRenderOptions struct {
	TLSMode         string
	CertDir         string
	AcmeWebroot     string
	HTTP2Mode       string
	ProxyHeadersInc string
	OriginCert      *OriginCert
}

func (s RuleSite) File() string {
	sum := sha256.Sum256([]byte(s.Name))
	return fmt.Sprintf("%s%d-%x.conf", rulePrefix, s.RuleID, sum[:10])
}

// PublicIP validates the relay entry address, never the node management address.
func PublicIP(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.Is4In6() && a.Zone() == "" &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(a) && !netip.MustParsePrefix("0.0.0.0/8").Contains(a) &&
		!netip.MustParsePrefix("240.0.0.0/4").Contains(a) && !netip.MustParsePrefix("198.18.0.0/15").Contains(a)
}

func (s RuleSite) Config() (string, error) {
	return s.ConfigWith(RuleRenderOptions{})
}

func (s RuleSite) ConfigWith(opts RuleRenderOptions) (string, error) {
	name, err := dns.DomainName(s.Name)
	addr, parseErr := netip.ParseAddrPort(s.Target)
	if err != nil || s.Name != name || s.RuleID <= 0 || parseErr != nil || !PublicIP(addr.Addr()) ||
		addr.Port() == 0 || addr.String() != s.Target || (s.Mode != "http" && s.Mode != "https") {
		return "", errors.New("域名、规则监听地址或回源协议无效")
	}
	preset, err := NormalizePreset(s.Preset)
	if err != nil {
		return "", err
	}
	if (s.OriginCert != "" || opts.OriginCert != nil) && s.Mode != "https" {
		return "", errors.New("仅 HTTPS 回源可指定固定回源证书")
	}
	if s.OriginCert != "" && opts.OriginCert == nil {
		return "", errors.New("指定的回源证书未在该边缘节点登记")
	}

	inc := strings.TrimSpace(opts.ProxyHeadersInc)
	if inc == "" {
		inc = "/etc/nginx/conf.d/proxy_headers.inc"
	} else {
		inc = path.Clean(inc)
	}

	tlsBlock := ""
	if s.Mode == "https" {
		if opts.OriginCert != nil {
			sni := opts.OriginCert.Name
			if sni == "" {
				sni = addr.Addr().String()
			}
			tlsBlock = fmt.Sprintf(
				"        proxy_ssl_server_name on;\n"+
					"        proxy_ssl_name %s;\n"+
					"        proxy_ssl_trusted_certificate %s;\n"+
					"        proxy_ssl_verify on;\n"+
					"        proxy_ssl_verify_depth 1;\n",
				sni, opts.OriginCert.Path,
			)
		} else {
			tlsBlock = "        proxy_ssl_server_name on;\n" +
				"        proxy_ssl_name $host;\n" +
				"        proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;\n" +
				"        proxy_ssl_verify on;\n"
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by Stander rule %d. Change the domain binding on the rule.\n", s.RuleID)

	if opts.TLSMode == TLSModeACME {
		webroot := strings.TrimSpace(opts.AcmeWebroot)
		if webroot == "" {
			webroot = "/var/www/acme-challenge"
		} else {
			webroot = path.Clean(webroot)
		}
		fmt.Fprintf(&b,
			"server {\n"+
				"    listen 80;\n"+
				"    server_name %s;\n\n"+
				"    location ^~ /.well-known/acme-challenge/ {\n"+
				"        root %s;\n"+
				"        default_type \"text/plain\";\n"+
				"    }\n\n"+
				"    location / {\n"+
				"        return 308 https://$host$request_uri;\n"+
				"    }\n"+
				"}\n\n",
			s.Name, webroot,
		)
	}

	b.WriteString("server {\n")
	switch opts.HTTP2Mode {
	case HTTP2Listen:
		b.WriteString("    listen 443 ssl http2;\n")
	case HTTP2Off:
		b.WriteString("    listen 443 ssl;\n")
	default:
		b.WriteString("    listen 443 ssl;\n    http2 on;\n")
	}
	fmt.Fprintf(&b, "    server_name %s;\n", s.Name)

	if opts.TLSMode == TLSModeACME {
		certDir := strings.TrimSpace(opts.CertDir)
		if certDir == "" {
			certDir = "/etc/nginx/ssl"
		} else {
			certDir = path.Clean(certDir)
		}
		fmt.Fprintf(&b,
			"    ssl_certificate %s/%s.pem;\n"+
				"    ssl_certificate_key %s/%s.key;\n"+
				"    ssl_protocols TLSv1.2 TLSv1.3;\n",
			certDir, s.Name, certDir, s.Name,
		)
	}

	switch preset {
	case PresetStream:
		b.WriteString(
			"    client_max_body_size 128m;\n" +
				"    proxy_buffering off;\n" +
				"    proxy_request_buffering off;\n" +
				"    proxy_read_timeout 1h;\n" +
				"    proxy_send_timeout 1h;\n",
		)
	case PresetAIGateway:
		b.WriteString(
			"    access_log off;\n" +
				"    error_log /dev/null crit;\n" +
				"    add_header Referrer-Policy no-referrer always;\n" +
				"    add_header Strict-Transport-Security \"max-age=31536000\" always;\n" +
				"    client_max_body_size 128m;\n" +
				"    proxy_buffering off;\n" +
				"    proxy_request_buffering off;\n" +
				"    proxy_read_timeout 1h;\n" +
				"    proxy_send_timeout 1h;\n",
		)
	}

	if preset == PresetAIGateway {
		fmt.Fprintf(&b,
			"\n    location ~ ^/v1(beta)?(/|$) {\n"+
				"        include %s;\n"+
				"        proxy_set_header Cookie \"\";\n"+
				"%s        proxy_pass %s://%s;\n"+
				"    }\n\n"+
				"    location / {\n"+
				"        include %s;\n"+
				"        proxy_cookie_flags ~ secure httponly samesite=lax;\n"+
				"%s        proxy_pass %s://%s;\n"+
				"    }\n}\n",
			inc, tlsBlock, s.Mode, s.Target,
			inc, tlsBlock, s.Mode, s.Target,
		)
	} else {
		fmt.Fprintf(&b,
			"\n    location / {\n"+
				"        include %s;\n"+
				"%s        proxy_pass %s://%s;\n"+
				"    }\n}\n",
			inc, tlsBlock, s.Mode, s.Target,
		)
	}

	return b.String(), nil
}

// RuleConfig renders a rule site using this edge client's policy options.
func (c *Client) RuleConfig(site RuleSite) (string, error) {
	opts, err := c.policy.renderOptions(site.OriginCert)
	if err != nil {
		return "", err
	}
	return site.ConfigWith(opts)
}

// InspectRule validates a rule site against the edge snapshot using this edge's options.
func (c *Client) InspectRule(snapshot *Snapshot, site RuleSite, existing, remove bool) (bool, error) {
	opts, err := c.policy.renderOptions(site.OriginCert)
	if err != nil {
		return false, err
	}
	return site.InspectWith(snapshot, opts, existing, remove)
}

// ApplyRule accepts only a typed, server-derived site. The client copy grants
// exactly one relay destination and never accepts configuration text from the UI.
func (c Client) ApplyRule(ctx context.Context, site RuleSite, version string, userID int32, remove, publish bool) error {
	var content string
	if !remove {
		var err error
		content, err = c.RuleConfig(site)
		if err != nil {
			return err
		}
	}
	c.policy.ruleTarget = site.Target
	_, err := c.apply(ctx, Change{EdgeId: c.info.ID, Version: version, Name: site.File(), Content: content, Delete: remove}, userID, publish)
	return err
}

func (c *Client) RuleDomains() []string {
	if !c.policy.writable() {
		return nil
	}
	return c.policy.Domains
}

func (c *Client) Info() EdgeSummary {
	return c.info
}

// Inspect rejects a manually changed file, a namesake in any other file, or
// taking over an existing site without its binding. Unbind only checks its own file.
func (s RuleSite) Inspect(snapshot *Snapshot, existing, remove bool) (bool, error) {
	return s.InspectWith(snapshot, RuleRenderOptions{}, existing, remove)
}

func (s RuleSite) InspectWith(snapshot *Snapshot, opts RuleRenderOptions, existing, remove bool) (bool, error) {
	if !snapshot.Writable || snapshot.Version == "" {
		return false, errors.New("入口未开启站点发布")
	}
	content, err := s.ConfigWith(opts)
	if err != nil {
		return false, err
	}
	present := false
	for _, file := range snapshot.Files {
		if file.Name == s.File() {
			if !existing {
				return false, errors.New("入口已存在同名站点文件，未覆盖原配置")
			}
			if file.Content != content {
				return false, errors.New("站点配置已被手工修改或已过期，请核对后再操作")
			}
			present = true
		} else if !remove && slices.Contains(file.Hosts, s.Name) {
			return false, errors.New("该域名已在其他站点文件中使用")
		}
	}
	return present, nil
}
