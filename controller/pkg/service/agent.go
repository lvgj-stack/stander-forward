package service

// agent 侧的 action 实现：只操作本机转发（manager），不访问数据库。
// 这些接口是与已部署 agent 的线上协议，见 spec.Actions 中 From == Controller / Gost 的条目。

import (
	"context"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/manager"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/utils"
)

func listenAddr(port int32) string {
	return config.GetAgentConfig().ListenIp + ":" + strconv.Itoa(int(port))
}

func connectorType(t string) common.ConnectorType {
	if t == "" {
		return common.TCPConnector
	}
	return common.ConnectorType(t)
}

func agentAddRule(_ context.Context, _ *app.RequestContext, r *req.AddRuleReq) (*resp.AddRuleResp, error) {
	if err := manager.AddRule(listenAddr(r.ListenPort), r.ChainAddr, r.RemoteAddr, connectorType(r.ChainType)); err != nil {
		hlog.Errorf("add rule failed, err: %s", err.Error())
		return nil, err
	}
	return &resp.AddRuleResp{}, nil
}

func agentDelRule(_ context.Context, _ *app.RequestContext, r *req.DelRuleReq) (*resp.DelRuleResp, error) {
	hlog.Infof("del rule, port: %d", r.Port)
	if err := manager.DelPort(r.Port, manager.ServicePortType); err != nil {
		return nil, err
	}
	return &resp.DelRuleResp{}, nil
}

func agentModifyRule(_ context.Context, _ *app.RequestContext, r *req.ModifyRuleReq) (*resp.ModifyRuleResp, error) {
	if err := manager.DelPort(r.OldListenPort, manager.ServicePortType); err != nil {
		hlog.Errorf("del rule failed, port: %d, err: %s", r.OldListenPort, err.Error())
	}
	if err := manager.AddRule(listenAddr(r.ListenPort), r.ChainAddr, r.RemoteAddr, common.ConnectorType(r.ChainType)); err != nil {
		return nil, err
	}
	return &resp.ModifyRuleResp{}, nil
}

func agentTestRule(_ context.Context, _ *app.RequestContext, r *req.TestRuleReq) (*resp.TestRuleResp, error) {
	ping, err := utils.HandleTcpping(r.Destination)
	if err != nil {
		return nil, err
	}
	return &resp.TestRuleResp{Ping: ping}, nil
}

func agentAddChain(_ context.Context, _ *app.RequestContext, r *req.AddChainReq) (*resp.AddChainResp, error) {
	if err := manager.AddChain(r.Port, connectorType(r.ChainType)); err != nil {
		hlog.Errorf("add chain failed, err: %s", err.Error())
		return nil, err
	}
	return &resp.AddChainResp{}, nil
}

func agentDelChain(_ context.Context, _ *app.RequestContext, r *req.DelChainReq) (*resp.DelChainResp, error) {
	if err := manager.DelPort(r.Port, manager.ChainPortType); err != nil {
		hlog.Errorf("delete port failed, err: %s", err.Error())
		return nil, err
	}
	return &resp.DelChainResp{}, nil
}

// agentObserveTraffic 接收 gost observer 回调，把各转发服务的流量转报给控制面。
// gost 要求响应为 {"ok": true}，因此不走统一的 {"Result"} 格式。
func agentObserveTraffic(_ context.Context, c *app.RequestContext) {
	defer c.JSON(200, map[string]bool{"ok": true})
	var r req.ObserverNetworkTrafficReq
	if err := c.BindAndValidate(&r); err != nil {
		hlog.Errorf("[ObserverNetworkTraffic] err: %v", err)
		return
	}
	hlog.Infof("[ObserverNetworkTraffic] req: %v", r)
	cfg := config.GetAgentConfig()
	for _, event := range r.Events {
		if strings.Contains(event.Service, "udp") || strings.Contains(event.Service, "chain") {
			continue
		}
		// 服务名形如 xxx-{port}
		port, _ := strconv.Atoi(event.Service[strings.LastIndex(event.Service, "-")+1:])
		_, err := client.Call[resp.ReportNetworkTrafficResp](cfg.ControllerAddr, "data", "ReportNetworkTraffic", cfg.NodeKey,
			&req.ReportNetworkTrafficReq{Port: int32(port), Traffic: event.Stats.InputBytes + event.Stats.OutputBytes})
		if err != nil {
			hlog.Errorf("[ObserverNetworkTraffic] ReportNetworkTraffic err: %v", err)
			return
		}
	}
}
