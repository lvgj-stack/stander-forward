// Package api 把 spec 中的 action 挂到控制面 / agent 的 HTTP 服务上。
package api

import (
	"context"
	"net/http"
	"os"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
	"github.com/Mr-LvGJ/stander/pkg/service"
)

// InitControllerRoute 挂载控制面接口。控制面只在集群内暴露，除 agent 调用的接口外都要求内部令牌（见 auth.go）；
// 登录用户由 admin 通过 X-User-Id / X-Role-Id 透传，这里放进 RequestContext 供 service 读取。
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
}

// InitAgentRoute 挂载 agent 接口。除 gost 本机回调外，请求必须携带本节点的 X-Key。
func InitAgentRoute(h *server.Hertz) {
	requireKey := func(a spec.Action) app.HandlerFunc {
		if a.From == spec.Gost {
			return nil
		}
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
