package nginx

import (
	"errors"
	"path"
	"regexp"
	"strings"
)

const (
	PresetStandard  = "standard"
	PresetStream    = "stream"
	PresetAIGateway = "ai-gateway"

	TLSModeWildcard = "wildcard"
	TLSModeACME     = "acme"

	HTTP2Directive = "directive"
	HTTP2Listen    = "listen"
	HTTP2Off       = "off"

	DriverK8s    = "k8s"
	DriverRemote = "remote"
)

var (
	edgeIDPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	originCertKey     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	safeSSLName       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.:-]{0,252}$`)
	safeAbsPath       = regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`)
	sslSessionCacheRe = regexp.MustCompile(`^(off|shared:[a-zA-Z0-9_]+:[1-8]m)$`)
	sslTimeoutRe      = regexp.MustCompile(`^[0-9]{1,4}[smhd]?$`)
)

// PresetInfo describes a built-in reverse proxy template selectable by admins.
type PresetInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Presets returns all supported rule-domain reverse proxy presets in display order.
func Presets() []PresetInfo {
	return []PresetInfo{
		{
			ID:          PresetStandard,
			Label:       "标准 Web",
			Description: "通用 HTTP/HTTPS 反向代理，适合常规网站和管理面板",
		},
		{
			ID:          PresetStream,
			Label:       "流式 / 长连接",
			Description: "关闭代理缓冲、1h 长超时、128m 请求体，适合 SSE、WebSocket 与远程桌面",
		},
		{
			ID:          PresetAIGateway,
			Label:       "AI 网关（Magpie）",
			Description: "流式长连接 + 关闭访问日志 + HSTS + /v1 与 /v1beta 剥离 Cookie",
		},
	}
}

// NormalizePreset validates and normalizes an optional preset identifier.
// Empty string maps to PresetStandard for backward compatibility.
func NormalizePreset(p string) (string, error) {
	switch strings.TrimSpace(p) {
	case "", PresetStandard:
		return PresetStandard, nil
	case PresetStream:
		return PresetStream, nil
	case PresetAIGateway:
		return PresetAIGateway, nil
	default:
		return "", errors.New("不支持的反代预设，可选 standard、stream 或 ai-gateway")
	}
}

// OriginCert identifies a pre-installed CA or pinned server certificate file on
// an edge host that HTTPS upstreams may verify against without weakening TLS.
type OriginCert struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

func validateSafePath(p, suffix string) (string, error) {
	p = strings.TrimSpace(p)
	if !safeAbsPath.MatchString(p) || strings.Contains(p, "..") {
		return "", errors.New("证书或配置路径无效")
	}
	clean := path.Clean(p)
	if clean != p || (suffix != "" && !strings.HasSuffix(clean, suffix)) {
		return "", errors.New("证书或配置路径无效")
	}
	return clean, nil
}

func validateOriginCert(key string, c OriginCert) (OriginCert, error) {
	if !originCertKey.MatchString(key) {
		return OriginCert{}, errors.New("回源证书标识仅支持小写字母、数字和 . _ -")
	}
	clean, err := validateSafePath(c.Path, "")
	if err != nil || (!strings.HasSuffix(clean, ".crt") && !strings.HasSuffix(clean, ".pem")) {
		return OriginCert{}, errors.New("回源证书路径必须为以 .crt 或 .pem 结尾的绝对路径")
	}
	name := strings.TrimSpace(c.Name)
	if name != "" && !safeSSLName.MatchString(name) {
		return OriginCert{}, errors.New("回源证书 SNI 名称无效")
	}
	return OriginCert{Path: clean, Name: name}, nil
}
