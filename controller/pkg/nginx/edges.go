package nginx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
)

// EdgeConfig defines one managed edge Nginx node in STANDER_NGINX_EDGES (JSON).
type EdgeConfig struct {
	ID              string                `json:"id"`
	Name            string                `json:"name"`
	IP              string                `json:"ip"`
	Driver          string                `json:"driver"` // "k8s" | "remote"
	Default         bool                  `json:"default,omitempty"`
	ConfigMap       string                `json:"configMap,omitempty"`       // driver=k8s: namespace/name
	CheckURL        string                `json:"checkURL,omitempty"`        // driver=k8s: optional sidecar override
	Endpoint        string                `json:"endpoint,omitempty"`        // driver=remote: http(s)://host:port
	TokenEnv        string                `json:"tokenEnv,omitempty"`        // driver=remote: env var name holding bearer token
	CAFile          string                `json:"caFile,omitempty"`          // driver=remote: optional PEM CA / pinned cert path
	TLSMode         string                `json:"tlsMode,omitempty"`         // "" | "wildcard" | "acme"
	CertDir         string                `json:"certDir,omitempty"`         // tlsMode=acme: default /etc/nginx/ssl
	AcmeWebroot     string                `json:"acmeWebroot,omitempty"`     // tlsMode=acme: default /var/www/acme-challenge
	HTTP2Mode       string                `json:"http2Mode,omitempty"`       // "" | "directive" | "listen" | "off"
	ProxyHeadersInc string                `json:"proxyHeadersInc,omitempty"` // default /etc/nginx/conf.d/proxy_headers.inc
	Domains         []string              `json:"domains,omitempty"`
	Targets         []string              `json:"targets,omitempty"`
	OriginCerts     map[string]OriginCert `json:"originCerts,omitempty"`
}

// Registry holds all configured edge clients for this controller.
type Registry struct {
	ordered   []*Client
	byID      map[string]*Client
	defaultID string
}

// LoadRegistry builds the multi-edge registry from STANDER_NGINX_EDGES_FILE or
// STANDER_NGINX_EDGES, falling back to legacy single-edge environment variables
// when neither is set.
func LoadRegistry() (*Registry, error) {
	raw, err := loadEdgesJSON()
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return loadLegacyRegistry()
	}
	// The legacy /api/v1 route accepts role headers when its shared token is
	// absent. Never grant that compatibility mode access to any edge ingress.
	if strings.TrimSpace(os.Getenv("STANDER_INTERNAL_TOKEN")) == "" {
		return nil, errors.New("接入 Nginx 前请先设置 STANDER_INTERNAL_TOKEN")
	}
	var configs []EdgeConfig
	if err := json.Unmarshal(raw, &configs); err != nil {
		return nil, fmt.Errorf("STANDER_NGINX_EDGES JSON 格式无效：%w", err)
	}
	if len(configs) == 0 {
		return &Registry{byID: map[string]*Client{}}, nil
	}
	return buildRegistry(configs, nil)
}

func loadEdgesJSON() ([]byte, error) {
	if file := strings.TrimSpace(os.Getenv("STANDER_NGINX_EDGES_FILE")); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("无法读取 STANDER_NGINX_EDGES_FILE：%w", err)
		}
		return bytesTrimSpace(data), nil
	}
	if raw := strings.TrimSpace(os.Getenv("STANDER_NGINX_EDGES")); raw != "" {
		return []byte(raw), nil
	}
	return nil, nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func loadLegacyRegistry() (*Registry, error) {
	id := strings.TrimSpace(os.Getenv("STANDER_NGINX_CONFIGMAP"))
	if id == "" {
		return &Registry{byID: map[string]*Client{}}, nil
	}
	if strings.TrimSpace(os.Getenv("STANDER_INTERNAL_TOKEN")) == "" {
		return nil, errors.New("接入 Nginx 前请先设置 STANDER_INTERNAL_TOKEN")
	}
	edgeIP := ""
	if ip, err := netip.ParseAddr(strings.TrimSpace(os.Getenv("STANDER_NGINX_EDGE_IP"))); err == nil && PublicIP(ip) {
		edgeIP = ip.String()
	}
	cfg := EdgeConfig{
		ID:        "default",
		Name:      "默认边缘",
		IP:        edgeIP,
		Driver:    DriverK8s,
		Default:   true,
		ConfigMap: id,
		TLSMode:   TLSModeWildcard,
		HTTP2Mode: HTTP2Directive,
		Domains:   csv("STANDER_NGINX_DOMAINS"),
		Targets:   csv("STANDER_NGINX_TARGETS"),
	}
	return buildRegistry([]EdgeConfig{cfg}, nil)
}

// storeFactory is optional; nil uses production k8sStore / remoteStore.
func buildRegistry(configs []EdgeConfig, factory func(EdgeConfig) (store, error)) (*Registry, error) {
	reg := &Registry{
		ordered: make([]*Client, 0, len(configs)),
		byID:    make(map[string]*Client, len(configs)),
	}
	defaultIdx := -1
	for i, cfg := range configs {
		id := strings.TrimSpace(cfg.ID)
		if !edgeIDPattern.MatchString(id) {
			return nil, fmt.Errorf("边缘节点 ID %q 无效（仅支持小写字母、数字和短横线）", cfg.ID)
		}
		if _, dup := reg.byID[id]; dup {
			return nil, fmt.Errorf("边缘节点 ID %q 重复", id)
		}
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			name = id
		}
		ipStr := strings.TrimSpace(cfg.IP)
		if ipStr != "" {
			ip, err := netip.ParseAddr(ipStr)
			if err != nil || !PublicIP(ip) {
				return nil, fmt.Errorf("边缘节点 %q 的公网 IP %q 无效", id, cfg.IP)
			}
			ipStr = ip.String()
		}
		tlsMode := strings.TrimSpace(cfg.TLSMode)
		if tlsMode == "" {
			tlsMode = TLSModeWildcard
		}
		if tlsMode != TLSModeWildcard && tlsMode != TLSModeACME {
			return nil, fmt.Errorf("边缘节点 %q 的 tlsMode 仅支持 wildcard 或 acme", id)
		}
		http2Mode := strings.TrimSpace(cfg.HTTP2Mode)
		if http2Mode == "" {
			http2Mode = HTTP2Directive
		}
		if http2Mode != HTTP2Directive && http2Mode != HTTP2Listen && http2Mode != HTTP2Off {
			return nil, fmt.Errorf("边缘节点 %q 的 http2Mode 仅支持 directive、listen 或 off", id)
		}
		certDir := ""
		if strings.TrimSpace(cfg.CertDir) != "" {
			clean, err := validateSafePath(cfg.CertDir, "")
			if err != nil {
				return nil, fmt.Errorf("边缘节点 %q 的 certDir 无效：%w", id, err)
			}
			certDir = clean
		}
		acmeWebroot := ""
		if strings.TrimSpace(cfg.AcmeWebroot) != "" {
			clean, err := validateSafePath(cfg.AcmeWebroot, "")
			if err != nil {
				return nil, fmt.Errorf("边缘节点 %q 的 acmeWebroot 无效：%w", id, err)
			}
			acmeWebroot = clean
		}
		proxyInc := ""
		if strings.TrimSpace(cfg.ProxyHeadersInc) != "" {
			clean, err := validateSafePath(cfg.ProxyHeadersInc, ".inc")
			if err != nil {
				return nil, fmt.Errorf("边缘节点 %q 的 proxyHeadersInc 无效：%w", id, err)
			}
			proxyInc = clean
		}
		var originCerts map[string]OriginCert
		if len(cfg.OriginCerts) > 0 {
			originCerts = make(map[string]OriginCert, len(cfg.OriginCerts))
			for k, oc := range cfg.OriginCerts {
				validated, err := validateOriginCert(k, oc)
				if err != nil {
					return nil, fmt.Errorf("边缘节点 %q 的回源证书 %q 无效：%w", id, k, err)
				}
				originCerts[k] = validated
			}
		}

		driver := strings.TrimSpace(cfg.Driver)
		if driver == "" {
			driver = DriverK8s
		}
		var st store
		var err error
		if factory != nil {
			st, err = factory(cfg)
		} else {
			switch driver {
			case DriverK8s:
				st, err = newK8sStore(strings.TrimSpace(cfg.ConfigMap), cfg.CheckURL)
			case DriverRemote:
				tokenEnv := strings.TrimSpace(cfg.TokenEnv)
				if tokenEnv == "" {
					err = errors.New("远端边缘必须指定 tokenEnv（不接受明文令牌）")
				} else {
					st, err = newRemoteStore(cfg.Endpoint, os.Getenv(tokenEnv), cfg.CAFile)
				}
			default:
				err = fmt.Errorf("不支持的边缘驱动 %q", driver)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("边缘节点 %q 初始化失败：%w", id, err)
		}

		domains := cleanStrings(cfg.Domains)
		targets := cleanStrings(cfg.Targets)
		pol := Policy{
			Domains:         domains,
			Targets:         targets,
			TLSMode:         tlsMode,
			CertDir:         certDir,
			AcmeWebroot:     acmeWebroot,
			HTTP2Mode:       http2Mode,
			ProxyHeadersInc: proxyInc,
			OriginCerts:     originCerts,
		}
		summary := EdgeSummary{
			ID:          id,
			Name:        name,
			IP:          ipStr,
			Driver:      driver,
			TLSMode:     pol.tlsMode(),
			Domains:     domains,
			OriginCerts: pol.OriginCertNames(),
			Writable:    pol.writable(),
		}
		client := &Client{info: summary, policy: pol, store: st}
		reg.ordered = append(reg.ordered, client)
		reg.byID[id] = client
		if cfg.Default && defaultIdx == -1 {
			defaultIdx = i
		}
	}
	if len(reg.ordered) > 0 {
		if defaultIdx == -1 {
			defaultIdx = 0
		}
		reg.ordered[defaultIdx].info.Default = true
		reg.defaultID = reg.ordered[defaultIdx].info.ID
	}
	summaries := reg.Summaries()
	for _, c := range reg.ordered {
		c.edges = summaries
	}
	return reg, nil
}

func cleanStrings(in []string) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (r *Registry) Empty() bool {
	return r == nil || len(r.ordered) == 0
}

func (r *Registry) Default() *Client {
	if r == nil || len(r.ordered) == 0 {
		return &Client{}
	}
	return r.byID[r.defaultID]
}

func (r *Registry) Edge(id string) (*Client, error) {
	if r == nil || len(r.ordered) == 0 {
		if strings.TrimSpace(id) == "" {
			return &Client{}, nil
		}
		return nil, errors.New("未配置边缘节点")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return r.byID[r.defaultID], nil
	}
	c, ok := r.byID[id]
	if !ok {
		return nil, fmt.Errorf("边缘节点 %q 不存在", id)
	}
	return c, nil
}

func (r *Registry) Summaries() []EdgeSummary {
	if r == nil || len(r.ordered) == 0 {
		return nil
	}
	out := make([]EdgeSummary, 0, len(r.ordered))
	for _, c := range r.ordered {
		out = append(out, c.info)
	}
	return out
}

// AllRuleDomains returns the deduplicated union of root domains covered by all
// writable edges that have a public IP configured.
func (r *Registry) AllRuleDomains() []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, c := range r.ordered {
		if !c.info.Writable || c.info.IP == "" {
			continue
		}
		for _, d := range c.info.Domains {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

// ResolveForDomain picks the edge for a rule-domain binding:
//   - when edgeID != "", it must exist, be writable, have a public IP, and cover domain;
//   - when edgeID == "", it picks the default edge if it covers domain, else the first matching edge.
func (r *Registry) ResolveForDomain(edgeID, domain string) (*Client, error) {
	if r == nil || len(r.ordered) == 0 {
		return nil, errors.New("该域名未配置 HTTPS 入口和证书，请选择仅 DNS 或其它域名")
	}
	edgeID = strings.TrimSpace(edgeID)
	if edgeID != "" {
		c, ok := r.byID[edgeID]
		if !ok {
			return nil, fmt.Errorf("所选边缘节点 %q 不存在", edgeID)
		}
		if !c.info.Writable || c.info.IP == "" || !slices.Contains(c.info.Domains, domain) {
			return nil, fmt.Errorf("边缘节点 %q 未覆盖域名 %s 或未配置入口 IP", c.info.Name, domain)
		}
		return c, nil
	}
	if def := r.Default(); def != nil && def.info.Writable && def.info.IP != "" && slices.Contains(def.info.Domains, domain) {
		return def, nil
	}
	for _, c := range r.ordered {
		if c.info.Writable && c.info.IP != "" && slices.Contains(c.info.Domains, domain) {
			return c, nil
		}
	}
	return nil, errors.New("该域名未配置 HTTPS 入口和证书，请选择仅 DNS 或其它域名")
}
