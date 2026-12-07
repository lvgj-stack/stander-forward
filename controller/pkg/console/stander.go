package console

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

// stander 执行 POST /stander/{group}?Action={name}：只放行 spec 中 From == Web 的 action，
// 以登录用户的身份在进程内执行，结果按 spec 中的 View 整形。新增前端接口只需在 spec 登记，这里无需改动。
func (s *Console) stander(ctx context.Context, c *app.RequestContext) {
	group, name := c.Param("group"), c.Query("Action")
	a, ok := spec.Lookup(spec.OnController, group, name)
	h := s.handlers[a.Key()]
	if !ok || a.From != spec.Web || h == nil {
		fail(c, codeFailed, "action not found: "+group+"/"+name)
		return
	}
	// 与 /api/v1 的身份中间件写入同样的键，service 层用 callerOf(c) 读取
	claims := claimsOf(c)
	c.Set(common.HeaderUserKey, int32(claims.UID))
	c.Set(common.HeaderRoleKey, claims.CurrentRoleCode)

	result, err := rpc.Invoke(ctx, c, h)
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	data, err := a.View.Apply(raw)
	if err != nil {
		fail(c, codeFailed, err.Error())
		return
	}
	succ(c, data)
}
