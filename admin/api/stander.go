package api

import (
	"io"

	"github.com/gin-gonic/gin"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"naive-admin-go/pkg/client"
)

// Stander 把前端的 POST /stander/{group}?Action={name} 代理到控制面。
// 只放行 spec 中 From == Web 的 action，请求体原样转发，返回值按 spec 中的 View 整形。
// 新增前端可调用的接口只需要在 controller/pkg/api/spec/actions.go 登记，这里无需改动。
func Stander(c *gin.Context) {
	group, name := c.Param("group"), c.Query("Action")
	a, ok := spec.Lookup(spec.OnController, group, name)
	if !ok || a.From != spec.Web {
		Resp.Err(c, 20001, "action not found: "+group+"/"+name)
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		Resp.Err(c, 20001, err.Error())
		return
	}
	if len(body) == 0 {
		body = []byte("{}")
	}
	result, err := client.Call(c, identityOf(c), group, name, body)
	if err != nil {
		Resp.Err(c, 20001, err.Error())
		return
	}
	data, err := a.View.Apply(result)
	if err != nil {
		Resp.Err(c, 20001, err.Error())
		return
	}
	Resp.Succ(c, data)
}

// identityOf 取 JWT 中间件写入的登录用户。
func identityOf(c *gin.Context) client.Identity {
	return client.Identity{UserID: c.GetInt("uid"), RoleCode: c.GetString("roleId")}
}
