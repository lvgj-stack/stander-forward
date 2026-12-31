//go:build mysql

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func TestMySQLDomains(t *testing.T) {
	setupMySQL(t)
	t.Setenv(cloudflareTokenEnv, "")
	ctx := t.Context()
	admin := webCtx(1, common.SUPER_ADMIN)
	db := model.GetDb()
	if err := db.Migrator().DropTable(&entity.Domain{}); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureDomainTable(db); err != nil {
		t.Fatal(err)
	}
	add := &req.AddDomainReq{Name: " Example.COM. ", Remark: " 入口 ", Mode: "lookup"}
	created, err := addDomain(ctx, admin, add)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	if err := model.EnsureDomainTable(db); err != nil {
		t.Fatal(err)
	}
	add.Name = "example.com"
	if _, err := addDomain(ctx, admin, add); err == nil || !strings.Contains(err.Error(), "已添加") {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := editDomain(ctx, admin, &req.EditDomainReq{ID: id, Mode: "cloudflare", Remark: "新备注"}); err == nil {
		t.Fatal("bound without token")
	}
	list, err := listDomains(ctx, admin, &req.EmptyReq{})
	if err != nil || list.CloudflareConfigured || len(list.Domains) != 1 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	d := list.Domains[0]
	if d.ID != id || d.Name != "example.com" || d.Remark != "入口" || d.Mode != "lookup" || d.CreatedAt.IsZero() {
		t.Fatalf("domain %+v", d)
	}
	if _, err := resolveDomain(ctx, admin, &req.ResolveDomainReq{DomainId: id, Host: "*.edge"}); err == nil || !strings.Contains(err.Error(), "泛解析") {
		t.Fatalf("wildcard lookup: %v", err)
	}
	if _, err := listDNSRecords(ctx, admin, &req.ListDNSRecordsReq{DomainId: id}); err == nil || !strings.Contains(err.Error(), "先为该域名") {
		t.Fatalf("unmanaged domain: %v", err)
	}
	zoneID := strings.Repeat("a", 32)
	if err := db.Model(&entity.Domain{}).Where("id = ?", id).Update("zone_id", zoneID).Error; err != nil {
		t.Fatal(err)
	}
	update := &req.EditDomainReq{ID: id, Mode: "cloudflare", Remark: "新备注"}
	if _, err := editDomain(ctx, admin, update); err != nil {
		t.Fatal(err)
	}
	var record dns.Record
	_, err = writeDNSRecord(ctx, admin, &req.DNSRecordReq{DomainId: id, Host: "EU", Type: "A", Content: "192.0.2.1", TTL: 1},
		func(_ context.Context, zone string, r dns.Record) error {
			if zone != zoneID {
				t.Fatalf("zone %s", zone)
			}
			record = r
			return nil
		})
	if err != nil || record.Name != "eu.example.com" || record.Content != "192.0.2.1" {
		t.Fatalf("record %+v, %v", record, err)
	}
	if _, err := editDomain(ctx, admin, &req.EditDomainReq{ID: id, Mode: "lookup"}); err != nil {
		t.Fatal(err)
	}
	row, err := domainByID(ctx, admin, id)
	if err != nil || row.ZoneID != "" || row.Remark != "" {
		t.Fatalf("detach: %+v, %v", row, err)
	}
	if _, err := deleteDomain(ctx, admin, &req.DeleteDomainReq{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := domainByID(ctx, admin, id); err == nil {
		t.Fatal("deleted domain still available")
	}
	if again, err := addDomain(ctx, admin, add); err != nil || again.ID == id {
		t.Fatalf("re-add: %+v, %v", again, err)
	}
}
