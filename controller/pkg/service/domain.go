package service

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/dns"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

const cloudflareTokenEnv = "STANDER_CLOUDFLARE_API_TOKEN"

func cloudflare() *dns.Cloudflare {
	return dns.NewCloudflare(os.Getenv(cloudflareTokenEnv))
}

func listDomains(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListDomainsResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	rows, err := dal.Domain.WithContext(ctx).Order(dal.Domain.ID.Desc()).Find()
	if err != nil {
		return nil, err
	}
	res := &resp.ListDomainsResp{
		Domains:              make([]resp.DomainVO, 0, len(rows)),
		CloudflareConfigured: strings.TrimSpace(os.Getenv(cloudflareTokenEnv)) != "",
	}
	for _, row := range rows {
		mode := "lookup"
		if row.ZoneID != "" {
			mode = "cloudflare"
		}
		res.Domains = append(res.Domains, resp.DomainVO{
			ID: row.ID, Name: row.Name, Remark: row.Remark, Mode: mode, CreatedAt: row.CreatedAt,
		})
	}
	return res, nil
}

func domainByID(ctx context.Context, c *app.RequestContext, id int64) (*entity.Domain, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	row, err := dal.Domain.WithContext(ctx).Where(dal.Domain.ID.Eq(id)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("域名不存在")
	}
	return row, err
}

// 已接入的区域只改备注时复用原 ID，避免意外切换到同名的另一个区域。
func domainSettings(ctx context.Context, row *entity.Domain, mode, remark string) error {
	row.Remark = strings.TrimSpace(remark)
	if utf8.RuneCountInString(row.Remark) > 255 {
		return errors.New("备注不能超过 255 个字符")
	}
	switch mode {
	case "lookup":
		row.ZoneID = ""
	case "cloudflare":
		if row.ZoneID == "" {
			id, err := cloudflare().ZoneID(ctx, row.Name)
			if err != nil {
				return err
			}
			row.ZoneID = id
		}
	default:
		return errors.New("域名接入方式无效")
	}
	return nil
}

func addDomain(ctx context.Context, c *app.RequestContext, r *req.AddDomainReq) (*resp.AddDomainResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	name, err := dns.DomainName(r.Name)
	if err != nil {
		return nil, err
	}
	row := &entity.Domain{Name: name}
	if err := domainSettings(ctx, row, r.Mode, r.Remark); err != nil {
		return nil, err
	}
	if err := dal.Domain.WithContext(ctx).Create(row); err != nil {
		if isDuplicate(err) {
			return nil, errors.New("该域名已添加")
		}
		return nil, err
	}
	return &resp.AddDomainResp{ID: row.ID}, nil
}

func editDomain(ctx context.Context, c *app.RequestContext, r *req.EditDomainReq) (*resp.EmptyResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	row, err := domainByID(ctx, c, r.ID)
	if err != nil {
		return nil, err
	}
	oldZone, oldRemark := row.ZoneID, row.Remark
	if err := domainSettings(ctx, row, r.Mode, r.Remark); err != nil {
		return nil, err
	}
	if oldZone == row.ZoneID && oldRemark == row.Remark {
		return &resp.EmptyResp{}, nil
	}
	if oldZone != row.ZoneID {
		if err := rejectBound(ctx, "domain_id = ?", r.ID); err != nil {
			return nil, err
		}
	}
	// 匹配区域需要网络请求，期间可能有其他管理员修改或移除了登记。
	d := dal.Domain
	info, err := d.WithContext(ctx).Where(d.ID.Eq(row.ID), d.ZoneID.Eq(oldZone), d.Remark.Eq(oldRemark)).
		UpdateSimple(d.ZoneID.Value(row.ZoneID), d.Remark.Value(row.Remark))
	if err != nil {
		return nil, err
	}
	if info.RowsAffected == 0 {
		return nil, errors.New("域名信息已变更，请刷新后重试")
	}
	return &resp.EmptyResp{}, nil
}

func deleteDomain(ctx context.Context, c *app.RequestContext, r *req.DeleteDomainReq) (*resp.EmptyResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	if err := rejectBound(ctx, "domain_id = ?", r.ID); err != nil {
		return nil, err
	}
	_, err := dal.Domain.WithContext(ctx).Where(dal.Domain.ID.Eq(r.ID)).Delete()
	return &resp.EmptyResp{}, err
}

func resolveDomain(ctx context.Context, c *app.RequestContext, r *req.ResolveDomainReq) (*resp.ResolveDomainResp, error) {
	row, err := domainByID(ctx, c, r.DomainId)
	if err != nil {
		return nil, err
	}
	name, err := dns.RecordName(row.Name, r.Host)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(name, "*.") {
		return nil, errors.New("验证泛解析时，请将 * 替换为具体的子域名")
	}
	return &resp.ResolveDomainResp{Name: name, Results: dns.Resolve(ctx, net.DefaultResolver, name)}, nil
}

// 客户端只传本地 ID，所有记录操作从这条登记读取区域 ID。
func managedDomain(ctx context.Context, c *app.RequestContext, id int64) (*entity.Domain, error) {
	row, err := domainByID(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if row.ZoneID == "" {
		return nil, errors.New("请先为该域名接入 Cloudflare")
	}
	return row, nil
}

func listDNSRecords(ctx context.Context, c *app.RequestContext, r *req.ListDNSRecordsReq) (*resp.ListDNSRecordsResp, error) {
	row, err := managedDomain(ctx, c, r.DomainId)
	if err != nil {
		return nil, err
	}
	records, total, err := cloudflare().List(ctx, row.ZoneID, r.Name, r.PageNo, r.PageSize)
	if err != nil {
		return nil, err
	}
	return &resp.ListDNSRecordsResp{Records: records, TotalCount: total}, nil
}

func addDNSRecord(ctx context.Context, c *app.RequestContext, r *req.DNSRecordReq) (*resp.EmptyResp, error) {
	return writeDNSRecord(ctx, c, r, cloudflare().Add)
}

func editDNSRecord(ctx context.Context, c *app.RequestContext, r *req.DNSRecordReq) (*resp.EmptyResp, error) {
	return writeDNSRecord(ctx, c, r, cloudflare().Edit)
}

func writeDNSRecord(ctx context.Context, c *app.RequestContext, r *req.DNSRecordReq, write func(context.Context, string, dns.Record) error) (*resp.EmptyResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	row, err := managedDomain(ctx, c, r.DomainId)
	if err != nil {
		return nil, err
	}
	name, err := dns.RecordName(row.Name, r.Host)
	if err != nil {
		return nil, err
	}
	if r.RecordId != "" {
		if err := rejectBound(ctx, "domain_id = ? AND record_id = ?", row.ID, r.RecordId); err != nil {
			return nil, err
		}
	}
	if r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME" {
		if err := rejectBound(ctx, "name = ?", name); err != nil {
			return nil, err
		}
	}
	record := dns.Record{
		ID: r.RecordId, Name: name, Type: r.Type, Content: r.Content,
		TTL: r.TTL, Priority: r.Priority, Proxied: r.Proxied,
	}
	return &resp.EmptyResp{}, write(ctx, row.ZoneID, record)
}

func deleteDNSRecord(ctx context.Context, c *app.RequestContext, r *req.DeleteDNSRecordReq) (*resp.EmptyResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	row, err := managedDomain(ctx, c, r.DomainId)
	if err != nil {
		return nil, err
	}
	if err := rejectBound(ctx, "domain_id = ? AND record_id = ?", row.ID, r.RecordId); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, cloudflare().Delete(ctx, row.ZoneID, r.RecordId)
}
