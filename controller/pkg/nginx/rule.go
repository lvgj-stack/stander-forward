package nginx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/Mr-LvGJ/stander/pkg/dns"
)

const rulePrefix = "zz-stander-rule-"

func IsRuleFile(name string) bool { return strings.HasPrefix(name, rulePrefix) }

type RuleSite struct {
	RuleID int64
	Name   string
	Target string
	Mode   string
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
	name, err := dns.DomainName(s.Name)
	addr, parseErr := netip.ParseAddrPort(s.Target)
	if err != nil || s.Name != name || s.RuleID <= 0 || parseErr != nil || !PublicIP(addr.Addr()) ||
		addr.Port() == 0 || addr.String() != s.Target || (s.Mode != "http" && s.Mode != "https") {
		return "", errors.New("域名、规则监听地址或回源协议无效")
	}
	tls := ""
	if s.Mode == "https" {
		tls = `        proxy_ssl_server_name on;
        proxy_ssl_name $host;
        proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;
        proxy_ssl_verify on;
`
	}
	return fmt.Sprintf(`# Managed by Stander rule %d. Change the domain binding on the rule.
server {
    listen 443 ssl;
    http2 on;
    server_name %s;

    location / {
        include /etc/nginx/conf.d/proxy_headers.inc;
%s        proxy_pass %s://%s;
    }
}
`, s.RuleID, s.Name, tls, s.Mode, s.Target), nil
}

// ApplyRule accepts only a typed, server-derived site. The client copy grants
// exactly one relay destination and never accepts configuration text from the UI.
func (c Client) ApplyRule(ctx context.Context, site RuleSite, version string, userID int32, remove, publish bool) error {
	content, err := site.Config()
	if err != nil {
		return err
	}
	if remove {
		content = ""
	}
	c.policy.ruleTarget = site.Target
	_, err = c.apply(ctx, Change{Version: version, Name: site.File(), Content: content, Delete: remove}, userID, publish)
	return err
}

func (c *Client) RuleDomains() []string {
	if !c.policy.writable() {
		return nil
	}
	return c.policy.Domains
}

// Inspect rejects a manually changed file, a namesake in any other file, or
// taking over an existing site without its binding. Unbind only checks its own file.
func (s RuleSite) Inspect(snapshot *Snapshot, existing, remove bool) (bool, error) {
	if !snapshot.Writable || snapshot.Version == "" {
		return false, errors.New("入口未开启站点发布")
	}
	content, err := s.Config()
	if err != nil {
		return false, err
	}
	present := false
	for _, file := range snapshot.Files {
		if file.Name == s.File() {
			if !existing || file.Content != content {
				return false, errors.New("站点文件已存在或被外部修改，已保留原文，请核对入口配置")
			}
			present = true
		} else if !remove && slices.ContainsFunc(file.Hosts, func(host string) bool { return strings.EqualFold(strings.Trim(host, "\"'"), s.Name) }) {
			return false, fmt.Errorf("域名已在 %s 中使用，保留现有站点", file.Name)
		}
	}
	return present, nil
}
