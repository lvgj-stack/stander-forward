package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/google/uuid"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/nginx"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// One controller serves the console. Serialize binding commits with local
// mutations of the same resources. Remote writes also use ownership checks
// and Kubernetes resourceVersion / edge-agent content-hash versions.
// Never hold a SQL transaction over the network.
var bindingMu sync.RWMutex

const (
	bindingPending  = "pending"
	bindingActive   = "active"
	bindingRemoving = "removing"
)

type bindingDNS interface {
	Exact(context.Context, string, string) ([]dns.Record, error)
	CreateBinding(context.Context, string, dns.Record) (string, error)
	Delete(context.Context, string, string) error
}

type bindingEdge interface {
	Info() nginx.EdgeSummary
	List(context.Context) (*nginx.Snapshot, error)
	RuleConfig(nginx.RuleSite) (string, error)
	InspectRule(*nginx.Snapshot, nginx.RuleSite, bool, bool) (bool, error)
	ApplyRule(context.Context, nginx.RuleSite, string, int32, bool, bool) error
	RuleDomains() []string
}

type edgeResolver interface {
	Default() bindingEdge
	Edge(id string) (bindingEdge, error)
	ResolveForDomain(edgeID, domain string) (bindingEdge, error)
	Summaries() []nginx.EdgeSummary
	AllRuleDomains() []string
}

type nginxRegistryAdapter struct{ reg *nginx.Registry }

func (a nginxRegistryAdapter) Default() bindingEdge {
	if a.reg == nil || a.reg.Empty() {
		return nil
	}
	return a.reg.Default()
}

func (a nginxRegistryAdapter) Edge(id string) (bindingEdge, error) {
	if a.reg == nil || a.reg.Empty() {
		return nil, errors.New("未配置边缘节点")
	}
	return a.reg.Edge(id)
}

func (a nginxRegistryAdapter) ResolveForDomain(edgeID, domain string) (bindingEdge, error) {
	if a.reg == nil || a.reg.Empty() {
		return nil, errors.New("该域名未配置 HTTPS 入口和证书，请选择仅 DNS 或其它域名")
	}
	return a.reg.ResolveForDomain(edgeID, domain)
}

func (a nginxRegistryAdapter) Summaries() []nginx.EdgeSummary {
	if a.reg == nil {
		return nil
	}
	return a.reg.Summaries()
}

func (a nginxRegistryAdapter) AllRuleDomains() []string {
	if a.reg == nil {
		return nil
	}
	return a.reg.AllRuleDomains()
}

type bindings struct {
	dns   bindingDNS
	edges edgeResolver
}

func bindingClients(c *app.RequestContext, web bool) (bindings, error) {
	if !callerOf(c).superAdmin() {
		return bindings{}, permissionDenyError
	}
	c.Response.Header.Set("Cache-Control", "no-store")
	b := bindings{dns: cloudflare()}
	if web {
		reg, err := nginx.LoadRegistry()
		if err != nil {
			return b, err
		}
		b.edges = nginxRegistryAdapter{reg: reg}
	}
	return b, nil
}

func siteOf(row *entity.RuleDomain) nginx.RuleSite {
	return nginx.RuleSite{
		RuleID:     row.RuleID,
		Name:       row.Name,
		Target:     row.Target,
		Mode:       row.Mode,
		Preset:     row.Preset,
		OriginCert: row.OriginCert,
	}
}

func edgeMetaMap(r edgeResolver) (map[string]nginx.EdgeSummary, nginx.EdgeSummary) {
	m := make(map[string]nginx.EdgeSummary)
	var def nginx.EdgeSummary
	if r == nil {
		return m, def
	}
	for _, s := range r.Summaries() {
		m[s.ID] = s
		if s.Default {
			def = s
		}
	}
	return m, def
}

func bindingView(row *entity.RuleDomain) resp.RuleDomainVO {
	preset := row.Preset
	if row.Mode != "dns" && preset == "" {
		preset = nginx.PresetStandard
	}
	v := resp.RuleDomainVO{
		ID:         row.ID,
		RuleId:     row.RuleID,
		DomainId:   row.DomainID,
		Name:       row.Name,
		Mode:       row.Mode,
		EdgeId:     row.EdgeID,
		Preset:     preset,
		OriginCert: row.OriginCert,
		Address:    row.Address,
		Target:     row.Target,
		State:      row.State,
		Reused:     row.Owner == "" && row.RecordID != "",
	}
	if row.Mode != "dns" {
		v.File = siteOf(row).File()
	}
	return v
}

func listRuleDomains(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListRuleDomainsResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	// 入口配置暂不可用时仍可查看绑定、使用仅 DNS 模式。
	b, _ := bindingClients(c, true)
	res := &resp.ListRuleDomainsResp{
		Bindings: []resp.RuleDomainVO{},
		Presets:  nginx.Presets(),
	}
	edgeMap, defEdge := edgeMetaMap(b.edges)
	if b.edges != nil {
		res.Edges = b.edges.Summaries()
		res.Domains = b.edges.AllRuleDomains()
		res.EdgeIP = defEdge.IP
	}
	rows, err := dal.RuleDomain.WithContext(ctx).Order(dal.RuleDomain.ID.Desc()).Find()
	if err != nil || len(rows) == 0 {
		return res, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.RuleID)
	}
	rules, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.In(ids...)).Preload(dal.Rule.Node).Find()
	if err != nil {
		return nil, err
	}
	targets := make(map[int64]string, len(rules))
	for _, r := range rules {
		r.Paused = false // 暂停不改变所预留的端口
		if target, err := entryTarget(r); err == nil {
			targets[r.ID] = target.String()
		}
	}
	for _, row := range rows {
		v := bindingView(row)
		edgeIP := defEdge.IP
		if row.Mode != "dns" {
			if row.EdgeID != "" {
				if info, ok := edgeMap[row.EdgeID]; ok {
					v.EdgeName = info.Name
					edgeIP = info.IP
				} else {
					v.EdgeName = row.EdgeID
					edgeIP = ""
				}
			} else if defEdge.ID != "" {
				v.EdgeId = defEdge.ID
				v.EdgeName = defEdge.Name
				edgeIP = defEdge.IP
			}
		}
		v.Stale = targets[row.RuleID] != row.Target || (row.Mode != "dns" && edgeIP != "" && edgeIP != row.Address)
		res.Bindings = append(res.Bindings, v)
	}
	return res, nil
}

func previewRuleDomain(ctx context.Context, c *app.RequestContext, r *req.RuleDomainReq) (*resp.RuleDomainPlan, error) {
	b, err := bindingClients(c, r.Mode != "dns")
	if err != nil {
		return nil, err
	}
	p, err := b.prepare(ctx, c, r, true)
	if err != nil {
		return nil, err
	}
	return &p.RuleDomainPlan, nil
}

func bindRuleDomain(ctx context.Context, c *app.RequestContext, r *req.RuleDomainReq) (*resp.RuleDomainVO, error) {
	b, err := bindingClients(c, r.Mode != "dns")
	if err != nil {
		return nil, err
	}
	if r.Revision == "" {
		return nil, errors.New("请先预览域名绑定")
	}
	bindingMu.Lock()
	defer bindingMu.Unlock()
	return b.bind(ctx, c, r)
}

func (b bindings) bind(ctx context.Context, c *app.RequestContext, r *req.RuleDomainReq) (*resp.RuleDomainVO, error) {
	p, err := b.prepare(ctx, c, r, false)
	if err != nil {
		return nil, err
	}
	if r.Revision != p.Revision {
		return nil, errors.New("规则、解析或入口已变更，请重新预览")
	}
	return b.commit(ctx, p, callerOf(c).UserID)
}

func unbindRuleDomain(ctx context.Context, c *app.RequestContext, r *req.UnbindRuleDomainReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	bindingMu.Lock()
	defer bindingMu.Unlock()
	row, err := dal.RuleDomain.WithContext(ctx).Where(dal.RuleDomain.ID.Eq(r.ID)).First()
	if err != nil {
		return nil, err
	}
	d, err := managedDomain(ctx, c, row.DomainID)
	if err != nil {
		return nil, err
	}
	b, err := bindingClients(c, row.Mode != "dns")
	if err != nil {
		return nil, err
	}
	if err = b.remove(ctx, row, d.ZoneID, callerOf(c).UserID); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

func entryTarget(rule *entity.Rule) (netip.AddrPort, error) {
	if rule.Paused {
		return netip.AddrPort{}, errors.New("请先启动转发规则")
	}
	port := deref(rule.ListenPort)
	if rule.Node.ID == 0 || port <= 0 || port > 65535 || deref(rule.Node.Port) == port {
		return netip.AddrPort{}, errors.New("规则入口或监听端口无效")
	}
	for _, v := range []*string{rule.Node.Ipv4, rule.Node.IP, rule.Node.Ipv6} {
		ip, err := netip.ParseAddr(deref(v))
		if err == nil && nginx.PublicIP(ip) {
			return netip.AddrPortFrom(ip, uint16(port)), nil
		}
	}
	return netip.AddrPort{}, errors.New("入口节点没有可用的公网 IP")
}

type bindingPlan struct {
	resp.RuleDomainPlan
	row     *entity.RuleDomain
	edge    bindingEdge
	zone    string
	version string
}

// planRecord never overwrites a namesake. An exact, unproxied address can
// be reused, but only a comment from our durable intent establishes ownership.
func planRecord(row *entity.RuleDomain, records []dns.Record) (bool, error) {
	var found *dns.Record
	for i, r := range records {
		switch r.Type {
		case "A", "AAAA", "CNAME":
			if found != nil || r.Proxied || r.Content != row.Address || r.Type != recordType(row.Address) {
				return false, errors.New("已有同名解析与所需地址不一致或开启了代理，未覆盖原记录")
			}
			found = &records[i]
		}
	}
	if found == nil {
		if row.RecordID != "" {
			return false, errors.New("原解析已被移除，请解绑后重新绑定")
		}
		return true, nil
	}
	if row.ID != 0 && ((row.RecordID != "" && row.RecordID != found.ID) || (row.Owner != "" && found.Comment != "stander:"+row.Owner)) {
		return false, errors.New("解析归属已改变，请核对原记录")
	}
	row.RecordID = found.ID
	return false, nil
}

func recordType(ip string) string {
	if strings.Contains(ip, ":") {
		return "AAAA"
	}
	return "A"
}

func sameOption(a, b, def string) bool {
	if a == "" {
		a = def
	}
	if b == "" {
		b = def
	}
	return a == b
}

func (b bindings) prepare(ctx context.Context, c *app.RequestContext, r *req.RuleDomainReq, preview bool) (*bindingPlan, error) {
	d, err := managedDomain(ctx, c, r.DomainId)
	if err != nil {
		return nil, err
	}
	rule, err := ownRule(ctx, c, r.RuleId)
	if err != nil {
		return nil, err
	}
	target, err := entryTarget(rule)
	if err != nil {
		return nil, err
	}
	if deref(rule.ChainID) > 0 && rule.Chain.ID == 0 {
		return nil, errors.New("规则的中转隧道已移除，请先修复转发规则")
	}
	name, err := dns.DomainName(strings.TrimSpace(r.Host) + "." + d.Name)
	_, suffix, _ := strings.Cut(name, ".")
	if err != nil || suffix != d.Name {
		return nil, errors.New("请填写一个子域名，例如 files")
	}

	originCert := strings.TrimSpace(r.OriginCert)
	row := &entity.RuleDomain{
		RuleID:   rule.ID,
		DomainID: d.ID,
		NodeID:   rule.Node.ID,
		Name:     name,
		Mode:     r.Mode,
		Address:  target.Addr().String(),
		Target:   target.String(),
		State:    bindingPending,
	}

	var edge bindingEdge
	var edgeInfo nginx.EdgeSummary
	switch r.Mode {
	case "dns":
		if strings.TrimSpace(r.EdgeId) != "" || strings.TrimSpace(r.Preset) != "" || originCert != "" {
			return nil, errors.New("仅 DNS 模式不支持选择边缘节点、反代预设或回源证书")
		}
	case "http", "https":
		preset, err := nginx.NormalizePreset(r.Preset)
		if err != nil {
			return nil, err
		}
		if originCert != "" && r.Mode != "https" {
			return nil, errors.New("仅 HTTPS 回源可指定固定回源证书")
		}
		if b.edges == nil {
			return nil, errors.New("该域名未配置 HTTPS 入口和证书，请选择仅 DNS 或其它域名")
		}
		edge, err = b.edges.ResolveForDomain(r.EdgeId, d.Name)
		if err != nil {
			return nil, err
		}
		edgeInfo = edge.Info()
		if row.Address == edgeInfo.IP && (target.Port() == 443 || target.Port() == 80) {
			return nil, errors.New("该端口会回到边缘入口自身")
		}
		row.Address = edgeInfo.IP
		row.EdgeID = edgeInfo.ID
		row.Preset = preset
		row.OriginCert = originCert
	default:
		return nil, errors.New("请选择 HTTP、HTTPS 回源或仅 DNS")
	}

	found, err := dal.RuleDomain.WithContext(ctx).Where(dal.RuleDomain.Name.Eq(name)).Limit(1).Find()
	if err != nil {
		return nil, err
	}
	if len(found) != 0 {
		old := found[0]
		sameEdge := row.Mode == "dns" || old.EdgeID == row.EdgeID || (old.EdgeID == "" && edgeInfo.Default)
		if old.RuleID != row.RuleID || old.DomainID != row.DomainID || old.Mode != row.Mode ||
			old.Target != row.Target || old.Address != row.Address || old.State == bindingRemoving ||
			!sameEdge || !sameOption(old.Preset, row.Preset, nginx.PresetStandard) || old.OriginCert != row.OriginCert {
			return nil, errors.New("该域名已有其他绑定或入口已变化，请先解绑")
		}
		row = old
	}
	p := &bindingPlan{row: row, edge: edge, zone: d.ZoneID}
	p.EdgeName = edgeInfo.Name
	p.TLSMode = edgeInfo.TLSMode
	p.RemoteAddr = deref(rule.RemoteAddr)
	p.ChainName = deref(rule.Chain.ChainName)
	if p.ChainName == "" && deref(rule.ChainID) > 0 {
		p.ChainName = fmt.Sprintf("隧道 #%d", *rule.ChainID)
	}
	records, err := b.dns.Exact(ctx, d.ZoneID, name)
	if err != nil {
		return nil, err
	}
	if p.CreateRecord, err = planRecord(row, records); err != nil {
		return nil, err
	}

	if r.Mode != "dns" {
		snapshot, err := edge.List(ctx)
		if err != nil {
			return nil, err
		}
		site := siteOf(row)
		present, err := edge.InspectRule(snapshot, site, row.ID != 0, false)
		if err != nil {
			return nil, err
		}
		p.version = snapshot.Version
		p.CreateSite = !present
		p.Config, err = edge.RuleConfig(site)
		if err != nil {
			return nil, err
		}
		if preview && p.CreateSite {
			if err = edge.ApplyRule(ctx, site, p.version, callerOf(c).UserID, false, false); err != nil {
				return nil, err
			}
		}
	}
	p.Binding = bindingView(row)
	if r.Mode != "dns" {
		if p.Binding.EdgeId == "" {
			p.Binding.EdgeId = edgeInfo.ID
		}
		p.Binding.EdgeName = edgeInfo.Name
	}
	// Bind the confirmation to what was actually reviewed, including changes
	// that keep the same listen address but switch the destination or chain.
	data, err := json.Marshal([]any{p.RuleDomainPlan, p.version, p.zone, row.RecordID, rule.ChainID})
	if err != nil {
		return nil, err
	}
	p.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
	return p, nil
}

func (b bindings) commit(ctx context.Context, p *bindingPlan, uid int32) (*resp.RuleDomainVO, error) {
	row := p.row
	q := dal.RuleDomain
	if row.ID == 0 {
		if p.CreateRecord {
			row.Owner = uuid.NewString()
		}
		if err := q.WithContext(ctx).Create(row); err != nil {
			return nil, err
		}
	}

	acmeFirst := p.edge != nil && p.edge.Info().TLSMode == nginx.TLSModeACME
	if acmeFirst {
		// ACME HTTP-01 requires the DNS record to resolve to this edge before
		// the edge-agent requests a certificate from Let's Encrypt.
		if p.CreateRecord {
			id, err := b.dns.CreateBinding(ctx, p.zone, dns.Record{Name: row.Name, Type: recordType(row.Address), Content: row.Address, TTL: 1, Comment: "stander:" + row.Owner})
			if err != nil {
				return nil, fmt.Errorf("解析提交未确认，已保留绑定，可重新预览重试或解绑：%w", err)
			}
			row.RecordID = id
			// Persist RecordID immediately so a retry or unbind after cert failure owns the record.
			_, _ = q.WithContext(ctx).Where(q.ID.Eq(row.ID)).UpdateSimple(q.RecordID.Value(row.RecordID))
		}
		if p.CreateSite {
			if err := p.edge.ApplyRule(ctx, siteOf(row), p.version, uid, false, true); err != nil {
				return nil, fmt.Errorf("解析已提交，站点发布或证书签发未完成（可等待 DNS 生效后重试或解绑）：%w", err)
			}
		}
	} else {
		if p.CreateSite {
			if err := p.edge.ApplyRule(ctx, siteOf(row), p.version, uid, false, true); err != nil {
				return nil, fmt.Errorf("站点提交未确认，已保留绑定，可重新预览重试或解绑：%w", err)
			}
			// nginx -t may take several seconds. Recheck the name before creating
			// a record, so a concurrent external edit cannot become round-robin DNS.
			records, err := b.dns.Exact(ctx, p.zone, row.Name)
			if err != nil {
				return nil, fmt.Errorf("站点已提交，解析待重试：%w", err)
			}
			if p.CreateRecord, err = planRecord(row, records); err != nil {
				return nil, fmt.Errorf("站点已提交，解析未改动：%w", err)
			}
		}
		if p.CreateRecord {
			id, err := b.dns.CreateBinding(ctx, p.zone, dns.Record{Name: row.Name, Type: recordType(row.Address), Content: row.Address, TTL: 1, Comment: "stander:" + row.Owner})
			if err != nil {
				return nil, fmt.Errorf("解析提交未确认，已保留绑定，可重新预览重试或解绑：%w", err)
			}
			row.RecordID = id
		}
	}

	row.State = bindingActive
	if _, err := q.WithContext(ctx).Where(q.ID.Eq(row.ID)).UpdateSimple(q.State.Value(row.State), q.RecordID.Value(row.RecordID)); err != nil {
		return nil, fmt.Errorf("外部配置已提交，绑定状态未保存，请重试：%w", err)
	}
	out := bindingView(row)
	if p.edge != nil {
		if out.EdgeId == "" {
			out.EdgeId = p.edge.Info().ID
		}
		out.EdgeName = p.edge.Info().Name
	}
	return &out, nil
}

func (b bindings) remove(ctx context.Context, row *entity.RuleDomain, zone string, uid int32) error {
	q := dal.RuleDomain
	var removeSite bool
	var version string
	var edge bindingEdge
	if row.Mode != "dns" {
		if b.edges == nil {
			return errors.New("未配置边缘节点")
		}
		var err error
		edge, err = b.edges.Edge(row.EdgeID)
		if err != nil {
			return err
		}
		snapshot, err := edge.List(ctx)
		if err != nil {
			return err
		}
		removeSite, err = edge.InspectRule(snapshot, siteOf(row), true, true)
		if err != nil {
			return err
		}
		version = snapshot.Version
	}
	if _, err := q.WithContext(ctx).Where(q.ID.Eq(row.ID)).UpdateSimple(q.State.Value(bindingRemoving)); err != nil {
		return err
	}
	if row.Owner != "" {
		records, err := b.dns.Exact(ctx, zone, row.Name)
		if err != nil {
			return err
		}
		for _, r := range records {
			if r.Comment == "stander:"+row.Owner && (row.RecordID == "" || r.ID == row.RecordID) &&
				r.Type == recordType(row.Address) && r.Content == row.Address && !r.Proxied && r.TTL == 1 {
				if err = b.dns.Delete(ctx, zone, r.ID); err != nil {
					return err
				}
				break
			}
		}
	}
	if removeSite {
		if err := edge.ApplyRule(ctx, siteOf(row), version, uid, true, true); err != nil {
			return fmt.Errorf("解析已处理，站点移除未确认，请重试解绑：%w", err)
		}
	}
	_, err := q.WithContext(ctx).Where(q.ID.Eq(row.ID)).Delete()
	return err
}

var errBound = errors.New("已有域名绑定，请先在转发规则中解绑")

func rejectBound(ctx context.Context, where string, args ...any) error {
	var n int64
	err := model.GetDb().WithContext(ctx).Model(&entity.RuleDomain{}).Where(where, args...).Count(&n).Error
	if model.IsTableMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if n != 0 {
		return errBound
	}
	return nil
}
