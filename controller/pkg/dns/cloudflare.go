package dns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Cloudflare struct {
	token  string
	client *http.Client
}

func NewCloudflare(token string) *Cloudflare {
	return &Cloudflare{
		token: strings.TrimSpace(token),
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

var cloudflareID = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// request 始终访问固定地址。只透出 HTTP 状态和错误码，避免回显请求头或原始响应。
func (cf *Cloudflare) request(ctx context.Context, method, path string, record *Record, result any) (int, error) {
	if cf.token == "" {
		return 0, errors.New("控制面尚未配置 Cloudflare API 令牌")
	}
	var body io.Reader
	if record != nil {
		data, err := json.Marshal(record)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.cloudflare.com/client/v4/zones"+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+cf.token)
	if record != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := cf.client.Do(req)
	if err != nil {
		return 0, errors.New("Cloudflare 请求失败，请检查网络并刷新确认结果")
	}
	defer res.Body.Close()
	var envelope struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code int `json:"code"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
		Info   struct {
			Total int `json:"total_count"`
		} `json:"result_info"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&envelope)
	switch {
	case res.StatusCode == 401 || res.StatusCode == 403:
		return 0, errors.New("Cloudflare 拒绝访问，请检查令牌及区域权限")
	case res.StatusCode == 429:
		return 0, errors.New("Cloudflare 请求过于频繁，请稍后重试")
	case err != nil:
		return 0, fmt.Errorf("Cloudflare 响应异常（HTTP %d），请刷新确认结果", res.StatusCode)
	case res.StatusCode < 200 || res.StatusCode >= 300 || !envelope.Success:
		if len(envelope.Errors) > 0 {
			return 0, fmt.Errorf("Cloudflare 请求失败（HTTP %d，错误码 %d）", res.StatusCode, envelope.Errors[0].Code)
		}
		return 0, fmt.Errorf("Cloudflare 请求失败（HTTP %d）", res.StatusCode)
	case len(envelope.Result) == 0 || string(envelope.Result) == "null":
		return 0, errors.New("Cloudflare 响应异常，请刷新确认结果")
	}
	if result != nil {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return 0, errors.New("Cloudflare 返回的数据格式异常")
		}
	}
	return envelope.Info.Total, nil
}

func (cf *Cloudflare) ZoneID(ctx context.Context, domain string) (string, error) {
	var zones []struct{ ID, Name string }
	total, err := cf.request(ctx, http.MethodGet, "?name="+url.QueryEscape(domain), nil, &zones)
	if err != nil {
		return "", err
	}
	if len(zones) != 1 || total > 1 || !strings.EqualFold(zones[0].Name, domain) || !cloudflareID.MatchString(zones[0].ID) {
		return "", errors.New("请确认令牌可访问唯一且同名的 Cloudflare 区域")
	}
	return zones[0].ID, nil
}

func (cf *Cloudflare) List(ctx context.Context, zoneID, filter string, page, size int32) ([]Record, int, error) {
	if !cloudflareID.MatchString(zoneID) {
		return nil, 0, errors.New("Cloudflare 区域 ID 无效")
	}
	if page < 0 || size < 0 || size > 100 {
		return nil, 0, errors.New("页码或每页条数无效")
	}
	if size == 0 {
		size = 10
	}
	params := url.Values{
		"page":     {strconv.Itoa(int(max(1, page)))},
		"per_page": {strconv.Itoa(int(size))},
		"order":    {"name"},
	}
	if filter = strings.TrimSpace(filter); filter != "" {
		params.Set("name.contains", filter)
	}
	var records []Record
	total, err := cf.request(ctx, http.MethodGet, "/"+zoneID+"/dns_records?"+params.Encode(), nil, &records)
	for i := range records {
		records[i].Comment = "" // 编辑器只展示原有记录字段。
	}
	return records, total, err
}

func (cf *Cloudflare) Add(ctx context.Context, zoneID string, record Record) error {
	if !cloudflareID.MatchString(zoneID) || record.ID != "" {
		return errors.New("区域或记录 ID 无效")
	}
	if err := record.normalize(); err != nil {
		return err
	}
	_, err := cf.request(ctx, http.MethodPost, "/"+zoneID+"/dns_records", &record, nil)
	return err
}

// Exact 只按完整域名查找，不能拿模糊匹配的第一页判断记录是否存在。
func (cf *Cloudflare) Exact(ctx context.Context, zoneID, name string) ([]Record, error) {
	if !cloudflareID.MatchString(zoneID) || name == "" {
		return nil, errors.New("区域 ID 或域名无效")
	}
	var rows []Record
	total, err := cf.request(ctx, http.MethodGet, "/"+zoneID+"/dns_records?name="+url.QueryEscape(name)+"&per_page=100", nil, &rows)
	if err != nil {
		return nil, err
	}
	if total > len(rows) {
		return nil, errors.New("同名解析记录过多，请先在域名管理核对")
	}
	for _, r := range rows {
		if !strings.EqualFold(r.Name, name) || !cloudflareID.MatchString(r.ID) {
			return nil, errors.New("Cloudflare 返回的记录与域名不符")
		}
	}
	return rows, nil
}

// CreateBinding 保留 Cloudflare 返回的记录 ID。响应丢失时可用预先持久化的 comment 识别。
func (cf *Cloudflare) CreateBinding(ctx context.Context, zoneID string, record Record) (string, error) {
	if !cloudflareID.MatchString(zoneID) || record.ID != "" || record.Comment == "" {
		return "", errors.New("绑定记录信息不完整")
	}
	if err := record.normalize(); err != nil {
		return "", err
	}
	var created Record
	if _, err := cf.request(ctx, http.MethodPost, "/"+zoneID+"/dns_records", &record, &created); err != nil {
		return "", err
	}
	if !cloudflareID.MatchString(created.ID) || created.Comment != record.Comment || created.Name != record.Name ||
		created.Type != record.Type || created.Content != record.Content || created.Proxied {
		return "", errors.New("Cloudflare 未确认绑定记录，请重试核对")
	}
	return created.ID, nil
}

func (cf *Cloudflare) Edit(ctx context.Context, zoneID string, record Record) error {
	if !cloudflareID.MatchString(zoneID) || !cloudflareID.MatchString(record.ID) {
		return errors.New("区域或记录 ID 无效")
	}
	if err := record.normalize(); err != nil {
		return err
	}
	path := "/" + zoneID + "/dns_records/" + record.ID
	record.ID = ""
	_, err := cf.request(ctx, http.MethodPatch, path, &record, nil)
	return err
}

func (cf *Cloudflare) Delete(ctx context.Context, zoneID, recordID string) error {
	if !cloudflareID.MatchString(zoneID) || !cloudflareID.MatchString(recordID) {
		return errors.New("区域或记录 ID 无效")
	}
	_, err := cf.request(ctx, http.MethodDelete, "/"+zoneID+"/dns_records/"+recordID, nil, nil)
	return err
}
