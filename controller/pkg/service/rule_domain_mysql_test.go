//go:build mysql

package service

import (
	"context"
	"errors"
	"fmt"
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
	records                                  []dns.Record
	files                                    []nginx.File
	version, previews, writes, adds, deletes int
	failSite, loseReply                      bool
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
func (f *bindingFixture) RuleDomains() []string { return []string{"example.org"} }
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
	f.version++
	f.writes++
	if remove {
		if len(f.files) != 1 || f.files[0].Name != s.File() {
			return errors.New("wrong file")
		}
		f.files = nil
		return nil
	}
	conf, err := s.Config()
	if err != nil {
		return err
	}
	f.files = append(f.files, nginx.File{Name: s.File(), Content: conf, Hosts: []string{s.Name}})
	return nil
}

func TestMySQLRuleDomains(t *testing.T) {
	setupMySQL(t)
	t.Setenv("STANDER_NGINX_CONFIGMAP", "")
	ctx := t.Context()
	admin := webCtx(1, common.SUPER_ADMIN)
	db := model.GetDb()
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
	f := &bindingFixture{}
	b := bindings{dns: f, edge: f, edgeIP: "192.0.2.20"}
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
		f.previews != 1 || f.writes+f.adds != 0 || p.Binding.Address != b.edgeIP || p.Binding.Name != "app.example.org" ||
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

	// DNS only: no ingress, no write on reuse. A subsequent external change
	// to a newly created record must also survive unbind.
	b.edge = nil
	input.Mode = "dns"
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
