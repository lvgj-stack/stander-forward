package api

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
)

const (
	// InternalTokenEnv 控制面内部令牌的环境变量。调用 /api/v1 管理接口（运维脚本等）时需在 InternalTokenHeader 里带上同一个值。
	InternalTokenEnv    = "STANDER_INTERNAL_TOKEN"
	InternalTokenHeader = "X-Internal-Token"
)

// agentActions 是 agent 调用的接口（spec 中 From == Agent），它们用节点密钥（X-Key）鉴权，不需要内部令牌。
// key 为请求路径，value 为该路径下允许免令牌的 Action。
var agentActions = func() map[string]map[string]bool {
	m := map[string]map[string]bool{}
	for _, a := range spec.For(spec.OnController) {
		if a.From != spec.Agent {
			continue
		}
		path := "/api/v1/" + a.Group
		if m[path] == nil {
			m[path] = map[string]bool{}
		}
		m[path][a.Name] = true
	}
	return m
}()

// internalAuth 校验内部令牌：/api/v1 信任 X-Role-Id / X-User-Id 请求头，只能由持有令牌的调用方使用。前端不走 /api/v1，而是走控制台路由（pkg/console，JWT 鉴权）。
// token 为空时不校验（兼容未配置令牌的旧部署），并打印警告。
func internalAuth(token string) app.HandlerFunc {
	if token == "" {
		hlog.Warnf("%s 未设置，控制面 /api/v1 不校验内部令牌，任何能访问本端口的人都可以伪造管理员身份", InternalTokenEnv)
		return func(c context.Context, ctx *app.RequestContext) {}
	}
	want := []byte(token)
	return func(c context.Context, ctx *app.RequestContext) {
		// 与 service 层使用同样的 ctx.Query("Action") 取值，避免重复参数时两边解析不一致
		if agentActions[string(ctx.Path())][ctx.Query("Action")] {
			return
		}
		if subtle.ConstantTimeCompare(ctx.GetHeader(InternalTokenHeader), want) != 1 {
			ctx.AbortWithStatusJSON(http.StatusForbidden, map[string]any{"Error": "request forbidden"})
		}
	}
}
