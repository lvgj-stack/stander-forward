package api

import (
	"context"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/route"
)

func newEngine(token string) *route.Engine {
	e := route.NewEngine(config.NewOptions(nil))
	g := e.Group("/api/v1")
	g.Use(internalAuth(token))
	ok := func(c context.Context, ctx *app.RequestContext) { ctx.String(200, "ok") }
	g.POST("node", ok)
	g.POST("data", ok)
	g.POST("rule", ok)
	return e
}

func TestInternalAuth(t *testing.T) {
	e := newEngine("s3cret")
	cases := []struct {
		name, url, token string
		want             int
	}{
		{"管理接口无令牌", "/api/v1/node?Action=ListNodes", "", 403},
		{"管理接口错误令牌", "/api/v1/rule?Action=AddRule", "wrong", 403},
		{"管理接口正确令牌", "/api/v1/rule?Action=AddRule", "s3cret", 200},
		{"agent 注册免令牌", "/api/v1/node?Action=RegisterNode", "", 200},
		{"agent 上报免令牌", "/api/v1/data?Action=ReportNetworkTraffic", "", 200},
		{"agent 动作挂错路径", "/api/v1/data?Action=RegisterNode", "", 403},
		{"重复参数绕过", "/api/v1/node?Action=AddNode&Action=RegisterNode", "", 403},
		{"ObserverNetworkTraffic 需令牌", "/api/v1/data?Action=ObserverNetworkTraffic", "", 403},
	}
	for _, c := range cases {
		var hdr []ut.Header
		if c.token != "" {
			hdr = append(hdr, ut.Header{Key: InternalTokenHeader, Value: c.token})
		}
		got := ut.PerformRequest(e, "POST", c.url, nil, hdr...).Result().StatusCode()
		if got != c.want {
			t.Errorf("%s: %s 期望 %d，实际 %d", c.name, c.url, c.want, got)
		}
	}
}

func TestInternalAuthDisabled(t *testing.T) {
	e := newEngine("")
	if got := ut.PerformRequest(e, "POST", "/api/v1/rule?Action=AddRule", nil).Result().StatusCode(); got != 200 {
		t.Errorf("未配置令牌时应放行，实际 %d", got)
	}
}

// 免令牌的只能是 spec 中 agent 调用的接口（均用 X-Key 节点 key 鉴权），新增 agent 接口时这里需要同步确认。
// ReportStats：spec 0011，handler 通过 nodeByKey 校验 X-Key。
func TestAgentActionsFromSpec(t *testing.T) {
	want := map[string]map[string]bool{
		"/api/v1/node": {"RegisterNode": true},
		"/api/v1/data": {"ReportNetworkTraffic": true, "ReportStats": true},
	}
	if len(agentActions) != len(want) {
		t.Fatalf("agentActions = %v, want %v", agentActions, want)
	}
	for path, actions := range want {
		for a := range actions {
			if !agentActions[path][a] || len(agentActions[path]) != len(actions) {
				t.Fatalf("agentActions = %v, want %v", agentActions, want)
			}
		}
	}
}
