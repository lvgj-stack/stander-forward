// Package dns 负责控制面的域名校验、解析查询与托管记录读写。
package dns

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

var (
	domainLabel  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	serviceLabel = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,62}$`)
	numericLabel = regexp.MustCompile(`^[0-9]+$`)
	errDomain    = errors.New("请输入有效域名，如 example.com")
)

// DomainName 统一为不带根点的小写 ASCII 名称，作为数据库唯一键和区域匹配条件。
func DomainName(input string) (string, error) {
	name, err := idna.Lookup.ToASCII(strings.TrimSpace(input))
	name = strings.TrimSuffix(name, ".")
	labels := strings.Split(name, ".")
	if err != nil || len(name) > 253 || len(labels) < 2 || numericLabel.MatchString(labels[len(labels)-1]) {
		return "", errDomain
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return "", errDomain
		}
	}
	return name, nil
}

// RecordName 只接受相对主机名，区域后缀始终取自已登记的域名。
func RecordName(domain, host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "@" {
		return domain, nil
	}
	labels := strings.Split(host, ".")
	for i, label := range labels {
		if i == 0 && label == "*" {
			continue
		}
		if strings.Contains(label, "_") && serviceLabel.MatchString(strings.ToLower(label)) {
			labels[i] = strings.ToLower(label)
			continue
		}
		ascii, err := idna.Lookup.ToASCII(label)
		if err != nil || !domainLabel.MatchString(ascii) {
			return "", errors.New("主机记录请填写 @、* 或相对主机名，如 www")
		}
		labels[i] = ascii
	}
	name := strings.Join(labels, ".") + "." + domain
	if len(name) > 253 {
		return "", errors.New("完整域名不能超过 253 字节")
	}
	return name, nil
}

// Record 只包含控制台使用的 Cloudflare 字段。更新时 PATCH 保留备注、标签等设置。
type Record struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Priority *int   `json:"priority,omitempty"`
	Proxied  bool   `json:"proxied"`
	Comment  string `json:"comment,omitempty"`
}

func (r *Record) normalize() error {
	if r.TTL != 1 && (r.TTL < 60 || r.TTL > 86400) {
		return errors.New("TTL 请选择自动或填写 60 至 86400 秒")
	}
	if r.Proxied && (r.TTL != 1 || r.Type == "MX" || r.Type == "TXT") {
		return errors.New("代理仅适用于自动 TTL 的 A、AAAA 或 CNAME 记录")
	}
	if r.Type != "MX" && r.Priority != nil {
		return errors.New("仅 MX 记录可设置优先级")
	}
	value := strings.TrimSpace(r.Content)
	switch r.Type {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Zone() != "" || ip.Is4In6() || ip.Is4() != (r.Type == "A") {
			return errors.New("A 记录需要 IPv4 地址，AAAA 记录需要 IPv6 地址")
		}
		r.Content = ip.String()
	case "CNAME", "MX":
		target, err := DomainName(value)
		if err != nil {
			return errors.New("记录值应为完整的目标域名")
		}
		if r.Type == "CNAME" && target == r.Name {
			return errors.New("CNAME 不能指向自身")
		}
		if r.Type == "MX" && (r.Priority == nil || *r.Priority < 0 || *r.Priority > 65535) {
			return errors.New("MX 优先级应为 0 至 65535")
		}
		r.Content = target
	case "TXT":
		if value == "" || strings.ContainsAny(r.Content, "\r\n\x00") {
			return errors.New("TXT 记录值请填写单行文本")
		}
		// 保留服务商返回的带引号（含多段）的 TXT，普通文本则转为 DNS 字符串。
		if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
			r.Content = value
		} else {
			r.Content = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(r.Content) + `"`
		}
	default:
		return errors.New("记录类型应为 A、AAAA、CNAME、MX 或 TXT")
	}
	return nil
}
