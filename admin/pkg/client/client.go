// Package client 调用 stander 控制面（STANDER_URL）的 action。
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"

	"go.uber.org/zap"
)

// Identity 是透传给控制面的登录用户。
type Identity struct {
	UserID   int
	RoleCode string
}

// Call 以 id 的身份调用 POST {STANDER_URL}/api/v1/{group}?Action={action}，body 原样转发，
// 返回控制面响应中的 Result（原始 JSON）。
func Call(ctx context.Context, id Identity, group, action string, body []byte) (json.RawMessage, error) {
	url := os.Getenv("STANDER_URL") + "/api/v1/" + group + "?Action=" + action
	zap.S().Infow("stander request", "group", group, "action", action, "uid", id.UserID, "role", id.RoleCode)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-User-Id", strconv.Itoa(id.UserID))
	req.Header.Set("X-Role-Id", id.RoleCode)
	// 控制面信任上面两个请求头，只接受带内部令牌的调用（与控制面的 STANDER_INTERNAL_TOKEN 相同）
	if token := os.Getenv("STANDER_INTERNAL_TOKEN"); token != "" {
		req.Header.Set("X-Internal-Token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		zap.S().Errorw("stander request failed", "err", err)
		return nil, err
	}
	defer res.Body.Close()
	bs, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	var out struct {
		Result json.RawMessage
		Error  string
	}
	if err := json.Unmarshal(bs, &out); err != nil {
		return nil, fmt.Errorf("stander %s/%s: status %d, decode response: %w", group, action, res.StatusCode, err)
	}
	if res.StatusCode != http.StatusOK {
		if out.Error == "" {
			out.Error = fmt.Sprintf("stander %s/%s: status %d", group, action, res.StatusCode)
		}
		return nil, errors.New(out.Error)
	}
	return out.Result, nil
}

// CallJSON 与 Call 相同，但先把 req 编码为 JSON。
func CallJSON(ctx context.Context, id Identity, group, action string, req any) (json.RawMessage, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return Call(ctx, id, group, action, body)
}
