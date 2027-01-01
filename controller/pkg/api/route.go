// Package api 把 spec 中的 action 挂到控制面 / agent 的 HTTP 服务上。
package api

import (
	"context"
	"net/http"
	"os"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/console"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
	"github.com/Mr-LvGJ/stander/pkg/service"
)

// InitControllerRoute 挂载控制面接口 /api/v1。控制面只在集群内暴露，除 agent 调用的接口外都要求内部令牌（见 auth.go）；
// 调用方通过 X-User-Id / X-Role-Id 透传身份，这里放进 RequestContext 供 service 读取。
// 前端不走这里，而是走 InitConsoleRoute 注册的控制台路由。
func InitControllerRoute(h *server.Hertz) {
	identity := func(_ context.Context, c *app.RequestContext) {
		uid, _ := strconv.Atoi(string(c.GetHeader(common.HeaderUserKey)))
		c.Set(common.HeaderUserKey, int32(uid))
		c.Set(common.HeaderRoleKey, string(c.GetHeader(common.HeaderRoleKey)))
	}
	g := h.Group("/api/v1", internalAuth(os.Getenv(InternalTokenEnv)), identity)
	if err := rpc.Mount(g, spec.For(spec.OnController), service.ControllerHandlers(), nil); err != nil {
		panic(err)
	}
	// agent 常驻 WebSocket（spec 0016）：不在 action 分组内，不要求内部令牌，用节点 key（X-Key）鉴权
	h.GET(agentlink.Path, agentlink.Handler(service.AgentHub(), service.NodeIDByKey))
}

// InitConsoleRoute 挂载控制台（web 前端）路由：登录 / 用户 / 角色与 POST /stander/{group}（见 pkg/console）。
// 未设置 JWT_SIGNING_KEY 时拒绝启动。必须在 InitControllerRoute 之后调用，CORS 中间件只作用于之后注册的路由。
func InitConsoleRoute(h *server.Hertz) {
	if m := console.CORS(os.Getenv(console.CORSOriginsEnv)); m != nil {
		h.Use(m)
	}
	s, err := console.New(console.Options{
		SigningKey:         os.Getenv(console.SigningKeyEnv),
		Handlers:           service.ControllerHandlers(),
		DB:                 model.GetDb,
		AssociatePlan:      service.AssociatePlan,
		Streams:            service.ConsoleStreams(),
		TurnstileSiteKey:   os.Getenv(console.TurnstileSiteKeyEnv),
		TurnstileSecretKey: os.Getenv(console.TurnstileSecretKeyEnv),
		TurnstileHostnames: os.Getenv(console.TurnstileHostnamesEnv),
	})
	if err != nil {
		panic(err)
	}
	s.Register(&h.RouterGroup)
}

// InitAgentRoute 挂载 agent 接口。请求必须携带本节点的 X-Key。
func InitAgentRoute(h *server.Hertz) {
	requireKey := func(spec.Action) app.HandlerFunc {
		return func(_ context.Context, c *app.RequestContext) {
			if string(c.GetHeader(common.KeyHeader)) != config.GetKey() {
				c.JSON(http.StatusForbidden, map[string]any{"Error": "request forbidden"})
				c.Abort()
			}
		}
	}
	if err := rpc.Mount(h.Group("/api/v1"), spec.For(spec.OnAgent), service.AgentHandlers(), requireKey); err != nil {
		panic(err)
	}
}
