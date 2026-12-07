package service

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/buildinfo"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// getVersion 返回控制面构建版本（spec 0008）。
func getVersion(_ context.Context, _ *app.RequestContext, _ *req.EmptyReq) (*resp.GetVersionResp, error) {
	return &resp.GetVersionResp{Version: buildinfo.Version}, nil
}
