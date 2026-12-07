package console

import (
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
)

// 控制台响应的业务码。HTTP 状态恒为 200，前端看 code（与原 naive-admin-go 一致）。
const (
	codeOK           = 0
	codeFailed       = 20001
	codeUnauthorized = 401
	codeForbidden    = 403
)

type body struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	Data      any    `json:"data,omitempty"`
	Error     string `json:"error,omitempty"`
	OriginURL string `json:"originUrl"`
}

func succ(c *app.RequestContext, data any) {
	c.JSON(http.StatusOK, body{Code: codeOK, Message: "OK", Data: data, OriginURL: string(c.Path())})
}

func fail(c *app.RequestContext, code int, msg string) {
	c.JSON(http.StatusOK, body{Code: code, Message: msg, Error: "error some", OriginURL: string(c.Path())})
}

// abort 写错误响应并中止后续 handler（用于中间件 / 权限检查）。
func abort(c *app.RequestContext, code int, msg string) {
	fail(c, code, msg)
	c.Abort()
}
