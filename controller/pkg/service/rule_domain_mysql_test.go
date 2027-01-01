//go:build mysql

package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/nginx"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

type bindingFixture struct {
	info                                     nginx.EdgeSummary
	originCerts                              map[string]nginx.OriginCert
	records                                  []dns.Record
	files                                    []nginx.File
	version, previews, writes, adds, deletes int
	failSite, loseReply                      bool
	events                                   []string
}

func (f *bindingFixture) Info() nginx.EdgeSummary { return f.info }
func (f *bindingFixture) renderOpts(oc string) (nginx.RuleRenderOptions, error) {
	opts := nginx.RuleRenderOptions{TLSMode: f.info.TLSMode}
	if oc != "" {
		c, ok := f.originCerts[oc]
		if !ok {
			return opts, errors.New("unknown origin cert")
		}
		opts.OriginCert = &c
	}
	return opts, nil
}
func (f *bindingFixture) RuleConfig(s nginx.RuleSite) (string, error) {
	opts, err := f.renderOpts(s.OriginCert)
	if err != nil {
		return "", err
	}
	return s.ConfigWith(opts)
}
func (f *bindingFixture) InspectRule(snap *nginx.Snapshot, s nginx.RuleSite, existing, remove bool) (bool, error) {
	opts, err := f.renderOpts(s.OriginCert)
	if err != nil {
		return false, err
	}
	return s.InspectWith(snap, opts, existing, remove)
}
func (f *bindingFixture) Exact(_ context.Context, zone, name string) ([]dns.Record, error) {
	if zone != "zone" {
		return nil, errors.New("wrong zone")
	}
	var res []dns.Record
	for _, r := range f.records {
		if r.Name == name {
			res = append(res, r)
		}
	}
	return res, nil
}
func (f *bindingFixture) CreateBinding(_ context.Context, _ string, r dns.Record) (string, error) {
	f.adds++
	f.events = append(f.events, "dns-add")
	r.ID = fmt.Sprintf("%032d", f.adds)
	f.records = append(f.records, r)
	if f.loseReply {
		return "", errors.New("lost response")
	}
	return r.ID, nil
}
func (f *bindingFixture) Delete(_ context.Context, _ string, id string) error {
	for i, r := range f.records {
		if r.ID == id {
			f.records = append(f.records[:i], f.records[i+1:]...)
			f.deletes++
			return nil
		}
	}
	return errors.New("absent record")
}
func (f *bindingFixture) RuleDomains() []string { return f.info.Domains }
func (f *bindingFixture) List(context.Context) (*nginx.Snapshot, error) {
	return &nginx.Snapshot{Files: f.files, Version: fmt.Sprint(f.version), Writable: true}, nil
}
func (f *bindingFixture) ApplyRule(_ context.Context, s nginx.RuleSite, version string, user int32, remove, publish bool) error {
	if version != fmt.Sprint(f.version) || user != 1 || f.failSite {
		return errors.New("site conflict")
	}
	if !publish {
		f.previews++
		return nil
	}
	f.events = append(f.events, "site-write")
	f.version++
	f.writes++
	if remove {
		for i, file := range f.files {
			if file.Name == s.File() {
				f.files = append(f.files[:i], f.files[i+1:]...)
				return nil
			}
		}
		return errors.New("wrong file")
	}
	conf, err := f.RuleConfig(s)
	if err != nil {
		return err
	}
	f.files = append(f.files, nginx.File{Name: s.File(), Content: conf, Hosts: []string{s.Name}})
	return nil
}

type fixtureResolver struct {
	edges []*bindingFixture
}

func (r *fixtureResolver) Default() bindingEdge {
	for _, e := range r.edges {
		if e.info.Default {
			return e
		}
	}
	if len(r.edges) > 0 {
		return r.edges[0]
	}
	return nil
}
func (r *fixtureResolver) Edge(id string) (bindingEdge, error) {
	if id == "" {
		return r.Default(), nil
	}
	for _, e := range r.edges {
		if e.info.ID == id {
			return e, nil
		}
	}
	return nil, errors.New("edge not found")
}
func (r *fixtureResolver) ResolveForDomain(edgeID, domain string) (bindingEdge, error) {
	if edgeID != "" {
		e, err := r.Edge(edgeID)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(e.Info().Domains, domain) {
			return nil, errors.New("domain not covered")
		}
		return e, nil
	}
	def := r.Default()
	if def != nil && slices.Contains(def.Info().Domains, domain) {
		return def, nil
	}
	for _, e := range r.edges {
		if slices.Contains(e.info.Domains, domain) {
			return e, nil
		}
	}
	return nil, errors.New("no edge")
}
func (r *fixtureResolver) Summaries() []nginx.EdgeSummary {
	out := make([]nginx.EdgeSummary, 0, len(r.edges))
	for _, e := range r.edges {
		out = append(out, e.info)
	}
	return out
}
func (r *fixtureResolver) AllRuleDomains() []string {
	var out []string
	for _, e := range r.edges {
		for _, d := range e.info.Domains {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

func TestMySQLRuleDomains(t *testing.T) {
	setupMySQL(t)
	t.Setenv("STANDER_NGINX_CONFIGMAP", "")
	t.Setenv("STANDER_NGINX_EDGES", "")
	t.Setenv("STANDER_NGINX_EDGES_FILE", "")
	ctx := t.Context()
	admin := webCtx(1, common.SUPER_ADMIN)
	db := model.GetDb()
	if err := db.Migrator().DropTable(&entity.RuleDomain{}); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureRuleDomains(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&entity.Domain{}); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureDomainTable(db); err != nil {
		t.Fatal(err)
	}
	node := &entity.Node{Ipv4: ptr("192.0.2.10"), ManagerIP: "10.0.0.1", Port: ptr(int32(8123))}
	d := &entity.Domain{Name: "example.org", ZoneID: "zone"}
	chain := &entity.Chain{ChainName: ptr("relay"), NodeID: 90}
	r := &entity.Rule{NodeID: &node.ID, ListenPort: ptr(int32(30080)), RemoteAddr: ptr("backend:8080"), Protocol: ptr("TCP"), ChainID: &chain.ID}
	for _, x := range []any{node, d, chain, r} {
		if err := db.Create(x).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 1. Wildcard edge (default) lifecycle
	f := &bindingFixture{
		info: nginx.EdgeSummary{
			ID: "hk", Name: "香港", IP: "192.0.2.20", Driver: nginx.DriverK8s,
			TLSMode: nginx.TLSModeWildcard, Domains: []string{"example.org"}, Writable: true, Default: true,
		},
	}
	b := bindings{dns: f, edges: &fixtureResolver{edges: []*bindingFixture{f}}}
	input := req.RuleDomainReq{RuleId: r.ID, DomainId: d.ID, Host: "App", Mode: "http"}
	for _, h := range []string{"@", "a.b", "*", "bad;", ""} {
		bad := input
		bad.Host = h
		if _, err := b.prepare(ctx, admin, &bad, true); err == nil {
			t.Fatal(h)
		}
	}
	preview := func() *bindingPlan {
		t.Helper()
		p, err := b.prepare(ctx, admin, &input, true)
		if err != nil {
			t.Fatal(err)
		}
		input.Revision = p.Revision
		return p
	}
	p := preview()
	if !p.CreateSite || !p.CreateRecord || p.ChainName != "relay" || p.RemoteAddr != "backend:8080" ||
		f.previews != 1 || f.writes+f.adds != 0 || p.Binding.Address != f.info.IP || p.Binding.Name != "app.example.org" ||
		!strings.Contains(p.Config, "proxy_pass http://192.0.2.10:30080;") || strings.Contains(p.Config, "backend") {
		t.Fatalf("bad preview %+v", p)
	}
	f.version++
	if _, err := b.bind(ctx, admin, &input); err == nil || f.writes+f.adds != 0 {
		t.Fatal("stale version")
	}
	preview()
	f.failSite = true
	if _, err := b.bind(ctx, admin, &input); err == nil || f.adds != 0 {
		t.Fatal("DNS changed on nginx error")
	}
	f.failSite = false
	preview()
	f.loseReply = true
	if _, err := b.bind(ctx, admin, &input); err == nil || f.writes != 1 || f.adds != 1 {
		t.Fatal("expected lost reply", err)
	}
	current, err := listRuleDomains(ctx, admin, &req.EmptyReq{})
	if err != nil || len(current.Bindings) != 1 || current.Bindings[0].State != bindingPending {
		t.Fatal(current, err)
	}
	f.loseReply = false
	preview()
	result, err := b.bind(ctx, admin, &input)
	if err != nil || result.Reused || result.State != bindingActive || f.writes != 1 || f.adds != 1 {
		t.Fatal(result, err)
	}
	if _, err = delRule(ctx, admin, &req.DelRuleReq{ID: r.ID}); err != errBound {
		t.Fatal(err)
	}
	if _, err = modifyRule(ctx, admin, &req.ModifyRuleReq{ID: r.ID, ListenPort: 30123}); err != errBound {
		t.Fatal(err)
	}
	if _, err = delNode(ctx, admin, &req.DelNodeReq{ID: node.ID}); err != errBound {
		t.Fatal(err)
	}
	if _, err = delNode(ctx, admin, &req.DelNodeReq{ID: chain.NodeID}); err != errBound {
		t.Fatal(err)
	}
	if _, err = delChain(ctx, admin, &req.DelChainReq{ID: chain.ID}); err != errBound {
		t.Fatal(err)
	}
	if err = db.Model(node).Update("ipv4", "192.0.2.11").Error; err != nil {
		t.Fatal(err)
	}
	if list, err := listRuleDomains(ctx, admin, &req.EmptyReq{}); err != nil || !list.Bindings[0].Stale {
		t.Fatal("changed node address", list, err)
	}
	if err = db.Model(node).Update("ipv4", "192.0.2.10").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = deleteDomain(ctx, admin, &req.DeleteDomainReq{ID: d.ID}); err != errBound {
		t.Fatal(err)
	}
	if _, err = editDomain(ctx, admin, &req.EditDomainReq{ID: d.ID, Mode: "lookup"}); err != errBound {
		t.Fatal(err)
	}
	if _, err = deleteDNSRecord(ctx, admin, &req.DeleteDNSRecordReq{DomainId: d.ID, RecordId: f.records[0].ID}); err != errBound {
		t.Fatal(err)
	}
	loadRow := func() *entity.RuleDomain {
		t.Helper()
		var row entity.RuleDomain
		if err := db.First(&row).Error; err != nil {
			t.Fatal(err)
		}
		return &row
	}
	f.files[0].Content += "changed"
	if err = b.remove(ctx, loadRow(), d.ZoneID, 1); err == nil || f.deletes != 0 {
		t.Fatal("removed modified site")
	}
	f.files[0].Content = p.Config
	f.failSite = true
	if err = b.remove(ctx, loadRow(), d.ZoneID, 1); err == nil || f.deletes != 1 || loadRow().State != bindingRemoving {
		t.Fatal("partial unbind", err)
	}
	f.failSite = false
	if err = b.remove(ctx, loadRow(), d.ZoneID, 1); err != nil || f.deletes != 1 || len(f.files) != 0 {
		t.Fatal(err)
	}

	// 2. ACME remote edge with AI-gateway preset & pinned origin cert:
	// DNS must be created and persisted BEFORE site/cert publish, and retry must reuse the DNS record.
	eu := &bindingFixture{
		info: nginx.EdgeSummary{
			ID: "eu", Name: "欧洲", IP: "198.51.100.23", Driver: nginx.DriverRemote,
			TLSMode: nginx.TLSModeACME, Domains: []string{"example.org"}, OriginCerts: []string{"origin"}, Writable: true,
		},
		originCerts: map[string]nginx.OriginCert{
			"origin": {Path: "/etc/nginx/ssl/backend-origin.crt", Name: "203.0.113.91"},
		},
	}
	bACME := bindings{dns: eu, edges: &fixtureResolver{edges: []*bindingFixture{f, eu}}}
	acmeReq := req.RuleDomainReq{
		RuleId: r.ID, DomainId: d.ID, Host: "gateway", Mode: "https",
		EdgeId: "eu", Preset: nginx.PresetAIGateway, OriginCert: "origin",
	}
	p2, err := bACME.prepare(ctx, admin, &acmeReq, true)
	if err != nil {
		t.Fatal(err)
	}
	if p2.TLSMode != nginx.TLSModeACME || p2.EdgeName != "欧洲" || p2.Binding.Address != "198.51.100.23" ||
		!strings.Contains(p2.Config, "proxy_ssl_trusted_certificate /etc/nginx/ssl/backend-origin.crt;") ||
		!strings.Contains(p2.Config, `location ~ ^/v1(beta)?(/|$)`) {
		t.Fatalf("unexpected acme preview: %+v", p2)
	}
	acmeReq.Revision = p2.Revision
	// First commit fails during cert/site publish -> DNS record created and persisted, state remains pending
	eu.failSite = true
	if _, err := bACME.bind(ctx, admin, &acmeReq); err == nil {
		t.Fatal("expected site failure")
	}
	if eu.adds != 1 || len(eu.records) != 1 || loadRow().RecordID == "" || loadRow().State != bindingPending {
		t.Fatalf("expected DNS persisted on ACME site failure: adds=%d row=%+v", eu.adds, loadRow())
	}
	// Retry after DNS propagation: must NOT create duplicate DNS record, completes site write and marks active
	eu.failSite = false
	p2Retry, err := bACME.prepare(ctx, admin, &acmeReq, true)
	if err != nil || p2Retry.CreateRecord || !p2Retry.CreateSite {
		t.Fatalf("unexpected retry plan: %+v err=%v", p2Retry, err)
	}
	acmeReq.Revision = p2Retry.Revision
	res2, err := bACME.bind(ctx, admin, &acmeReq)
	if err != nil || res2.State != bindingActive || res2.EdgeId != "eu" || res2.Preset != nginx.PresetAIGateway || res2.OriginCert != "origin" || eu.adds != 1 || eu.writes != 1 {
		t.Fatalf("retry bind failed: res=%+v adds=%d writes=%d err=%v", res2, eu.adds, eu.writes, err)
	}
	if !slices.Equal(eu.events, []string{"dns-add", "site-write"}) {
		t.Fatalf("expected dns-add before site-write on ACME edge, got %v", eu.events)
	}
	if err = bACME.remove(ctx, loadRow(), d.ZoneID, 1); err != nil || eu.deletes != 1 || len(eu.files) != 0 {
		t.Fatalf("acme unbind failed: err=%v deletes=%d files=%d", err, eu.deletes, len(eu.files))
	}

	// 3. DNS only: no ingress, no write on reuse. A subsequent external change
	// to a newly created record must also survive unbind.
	b.edges = nil
	input = req.RuleDomainReq{RuleId: r.ID, DomainId: d.ID, Host: "App", Mode: "dns"}
	f.records = []dns.Record{{ID: "prior", Name: "app.example.org", Type: "A", Content: *node.Ipv4}}
	p = preview()
	if p.Config != "" || !p.Binding.Reused || p.Binding.Address != *node.Ipv4 {
		t.Fatal(p)
	}
	if _, err = b.bind(ctx, admin, &input); err != nil {
		t.Fatal(err)
	}
	if err = b.remove(ctx, loadRow(), d.ZoneID, 1); err != nil || f.deletes != 1 || f.adds != 1 {
		t.Fatal(err)
	}
	f.records = nil
	preview()
	if _, err = b.bind(ctx, admin, &input); err != nil {
		t.Fatal(err)
	}
	f.records[0].Content = "192.0.2.99"
	if err = b.remove(ctx, loadRow(), d.ZoneID, 1); err != nil || f.deletes != 1 || len(f.records) != 1 {
		t.Fatal(err)
	}
	if _, err = delRule(ctx, admin, &req.DelRuleReq{ID: r.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestMySQLRuleDomainsLegacyMigration(t *testing.T) {
	setupMySQL(t)
	db := model.GetDb()
	if err := db.Exec("DROP TABLE IF EXISTS rule_domains").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE rule_domains (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  rule_id    BIGINT UNSIGNED NOT NULL,
  domain_id  BIGINT UNSIGNED NOT NULL,
  node_id    BIGINT UNSIGNED NOT NULL,
  name       VARCHAR(253) CHARACTER SET ascii NOT NULL,
  mode       VARCHAR(8) NOT NULL,
  address    VARCHAR(45) NOT NULL,
  target     VARCHAR(64) NOT NULL,
  record_id  VARCHAR(32) NOT NULL DEFAULT '',
  owner      VARCHAR(36) NOT NULL DEFAULT '',
  state      VARCHAR(16) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  UNIQUE KEY uk_rule_domains_name (name)
) DEFAULT CHARSET = utf8mb4`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO rule_domains (rule_id, domain_id, node_id, name, mode, address, target, state, created_at)
VALUES (1, 1, 1, 'legacy.example.org', 'http', '192.0.2.20', '192.0.2.10:30080', 'active', NOW(3))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureRuleDomains(db); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureRuleDomains(db); err != nil {
		t.Fatalf("second EnsureRuleDomains failed: %v", err)
	}
	var row entity.RuleDomain
	if err := db.Where("name = ?", "legacy.example.org").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.EdgeID != "" || row.Preset != "" || row.OriginCert != "" {
		t.Fatalf("unexpected defaults: %+v", row)
	}
}
