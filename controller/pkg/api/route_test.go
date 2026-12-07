package api

import (
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"

	"github.com/Mr-LvGJ/stander/pkg/console"
)

// 控制面与控制台路由能同时注册（无路由冲突），控制台在未配置签名密钥时拒绝启动。
func TestControllerAndConsoleRoutes(t *testing.T) {
	t.Setenv(console.SigningKeyEnv, "")
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("console without JWT_SIGNING_KEY should panic")
			}
		}()
		InitConsoleRoute(server.New())
	}()

	t.Setenv(console.SigningKeyEnv, "k")
	t.Setenv(console.CORSOriginsEnv, "http://localhost:3200")
	t.Setenv(InternalTokenEnv, "internal")
	h := server.New()
	InitControllerRoute(h)
	InitConsoleRoute(h)

	// 控制台跨域预检
	w := ut.PerformRequest(h.Engine, http.MethodOptions, "/user", nil,
		ut.Header{Key: "Origin", Value: "http://localhost:3200"}, ut.Header{Key: "Access-Control-Request-Method", Value: "GET"})
	if got := string(w.Header().Peek("Access-Control-Allow-Origin")); got != "http://localhost:3200" {
		t.Fatalf("preflight: %d allow-origin %q", w.Code, got)
	}
	// /api/v1 仍要求内部令牌
	if w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/node?Action=ListNodes", nil); w.Code != http.StatusForbidden {
		t.Fatalf("/api/v1 without internal token: %d", w.Code)
	}
}
