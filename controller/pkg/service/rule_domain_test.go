package service

import (
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

func TestEntryTarget(t *testing.T) {
	ip, remote := "192.0.2.30", "db.internal:4000"
	p, manager := int32(30080), int32(8123)
	r := &entity.Rule{Node: entity.Node{ID: 5, Ipv4: &ip, Port: &manager, ManagerIP: "10.1.2.3"}, ListenPort: &p, RemoteAddr: &remote}
	if got, err := entryTarget(r); err != nil || got.String() != "192.0.2.30:30080" {
		t.Fatal(got, err)
	}
	ip = "10.1.2.3"
	if _, err := entryTarget(r); err == nil {
		t.Fatal("accepted private IP")
	}
	ip = "2001:db8::1"
	if got, err := entryTarget(r); err != nil || got.String() != "[2001:db8::1]:30080" {
		t.Fatal(got, err)
	}
	p = manager
	if _, err := entryTarget(r); err == nil {
		t.Fatal("management port")
	}
	p = 30080
	r.Paused = true
	if _, err := entryTarget(r); err == nil {
		t.Fatal("paused")
	}
}

func TestBindingRecordConflict(t *testing.T) {
	const ip = "192.0.2.10"
	a := dns.Record{ID: "a", Type: "A", Content: ip}
	for _, rows := range [][]dns.Record{
		{a, a}, {a, {Type: "AAAA"}}, {{Type: "CNAME", Content: "proxy.example.org"}},
		{{Type: "A", Proxied: true, Content: ip}}, {{Type: "A", Content: "192.0.2.11"}},
	} {
		if _, err := planRecord(&entity.RuleDomain{Address: ip}, rows); err == nil {
			t.Error("accepted", rows)
		}
	}
	row := &entity.RuleDomain{Address: ip}
	if create, err := planRecord(row, []dns.Record{{Type: "TXT"}}); err != nil || !create {
		t.Fatal(create, err)
	}
	if create, err := planRecord(row, []dns.Record{a}); err != nil || create || !bindingView(row).Reused {
		t.Fatal(create, err)
	}
	row.ID = 1
	row.Owner = "not-mine"
	if _, err := planRecord(row, []dns.Record{a}); err == nil {
		t.Fatal("ignored ownership change")
	}
}
