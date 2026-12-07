package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/common"
)

// DoRequest 调用另一端（控制面或 agent）的 action，返回原始响应体字符串。
// 非 200 时返回包含响应体的错误。
func DoRequest(addr, group, action, key string, req any) (any, error) {
	bs, err := do(addr, group, action, key, req)
	if err != nil {
		return nil, err
	}
	return string(bs), nil
}

// Call 调用另一端的 action 并解析 {"Result": T}。
func Call[T any](addr, group, action, key string, req any) (*T, error) {
	bs, err := do(addr, group, action, key, req)
	if err != nil {
		return nil, err
	}
	var out struct{ Result T }
	if err := json.Unmarshal(bs, &out); err != nil {
		return nil, fmt.Errorf("decode %s/%s response: %w", group, action, err)
	}
	return &out.Result, nil
}

func do(addr, group, action, key string, req any) ([]byte, error) {
	hlog.Debugf("do request, addr: %s, group: %s, action: %s, req: %v", addr, group, action, req)
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://%s/api/v1/%s?Action=%s", addr, group, action),
		bytes.NewBuffer(body))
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
		return nil, fmt.Errorf("status not equal 200 failed, addr: %s, group: %s, action: %s, response: %s",
			addr, group, action, string(bs))
	}
	if action == "RegisterNode" {
		// 注册响应包含下发给节点的隧道证书私钥，不能写日志
		hlog.Debugf("%s/%s ok, response %d bytes", group, action, len(bs))
	} else {
		hlog.Debug(string(bs))
	}
	return bs, nil
}
