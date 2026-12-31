package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/common"
)

// DoRequest 调用另一端（控制面或 agent）的 action，返回原始响应体字符串。
// 非 200 时返回包含响应体的错误。
func DoRequest(addr, group, action, key string, req any) (any, error) {
	bs, err := do(context.Background(), addr, group, action, key, req)
	if err != nil {
		return nil, err
	}
	return string(bs), nil
}

// Call 调用另一端的 action 并解析 {"Result": T}。
func Call[T any](addr, group, action, key string, req any) (*T, error) {
	return CallContext[T](context.Background(), addr, group, action, key, req)
}

func CallContext[T any](ctx context.Context, addr, group, action, key string, req any) (*T, error) {
	bs, err := do(ctx, addr, group, action, key, req)
	if err != nil {
		return nil, err
	}
	var out struct{ Result T }
	if err := json.Unmarshal(bs, &out); err != nil {
		return nil, fmt.Errorf("decode %s/%s response: %w", group, action, err)
	}
	return &out.Result, nil
}

// NormalizeControllerAddr 校验并规范化 agent 的 -a 参数。
// host:port（不含 "://"）原样返回，与 v1.0.3 行为一致；
// base URL 必须是 http/https、带 host、不带账号 / 查询串 / 片段，返回时去掉末尾的 "/"。
func NormalizeControllerAddr(addr string) (string, error) {
	if addr == "" {
		return "", errors.New("empty controller addr")
	}
	if !strings.Contains(addr, "://") {
		return addr, nil
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "", fmt.Errorf("invalid controller addr %q: %w", addr, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", fmt.Errorf("invalid controller addr %q: scheme must be http or https", addr)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid controller addr %q: missing host", addr)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(addr, "?#") {
		return "", fmt.Errorf("invalid controller addr %q: must not contain user info, query or fragment", addr)
	}
	return strings.TrimRight(addr, "/"), nil
}

// actionURL 拼出某个 action 的完整地址。addr 为 host:port 时默认 http（控制面调用 agent 也走这里），
// 为 base URL 时在其后拼 /api/v1/...。
func actionURL(addr, group, action string) string {
	base := addr
	if !strings.Contains(addr, "://") {
		base = "http://" + addr
	}
	return fmt.Sprintf("%s/api/v1/%s?Action=%s", strings.TrimRight(base, "/"), group, action)
}

func do(ctx context.Context, addr, group, action, key string, req any) ([]byte, error) {
	hlog.Debugf("do request, addr: %s, group: %s, action: %s, req: %v", addr, group, action, req)
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, actionURL(addr, group, action), bytes.NewBuffer(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set(common.KeyHeader, key)
	request.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	bs, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode, Addr: addr, Group: group, Action: action, Body: string(bs)}
	}
	if action == "RegisterNode" {
		// 注册响应包含下发给节点的隧道证书私钥，不能写日志
		hlog.Debugf("%s/%s ok, response %d bytes", group, action, len(bs))
	} else {
		hlog.Debug(string(bs))
	}
	return bs, nil
}

// StatusError 是对端返回非 200 时的错误。Error() 的文本与旧版一致（控制面按其中的响应体判断 agent 端错误）。
type StatusError struct {
	Code                int
	Addr, Group, Action string
	Body                string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("status not equal 200 failed, addr: %s, group: %s, action: %s, response: %s",
		e.Addr, e.Group, e.Action, e.Body)
}
