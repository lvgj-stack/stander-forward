package service

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/nginx"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func nginxClient(c *app.RequestContext, edgeID string) (*nginx.Client, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	c.Response.Header.Set("Cache-Control", "no-store")
	reg, err := nginx.LoadRegistry()
	if err != nil {
		return nil, err
	}
	return reg.Edge(edgeID)
}

func listNginxConfigs(ctx context.Context, c *app.RequestContext, r *req.ListNginxConfigsReq) (*resp.ListNginxConfigsResp, error) {
	client, err := nginxClient(c, r.EdgeId)
	if err != nil {
		return nil, err
	}
	snapshot, err := client.List(ctx)
	return (*resp.ListNginxConfigsResp)(snapshot), err
}

func checkNginxConfig(ctx context.Context, c *app.RequestContext, r *req.NginxConfigReq) (*resp.EmptyResp, error) {
	client, err := nginxClient(c, r.EdgeId)
	if err != nil {
		return nil, err
	}
	_, err = client.Apply(ctx, nginx.Change(*r), callerOf(c).UserID, false)
	return &resp.EmptyResp{}, err
}

func publishNginxConfig(ctx context.Context, c *app.RequestContext, r *req.NginxConfigReq) (*resp.ListNginxConfigsResp, error) {
	client, err := nginxClient(c, r.EdgeId)
	if err != nil {
		return nil, err
	}
	snapshot, err := client.Apply(ctx, nginx.Change(*r), callerOf(c).UserID, true)
	return (*resp.ListNginxConfigsResp)(snapshot), err
}
