package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
)

// agentHub 维护各节点 agent 的常驻 WebSocket 与实时状态（spec 0016）。控制面单副本，放在进程内存。
var agentHub = agentlink.NewHub()

// AgentHub 返回控制面进程内的 agent 连接中心（挂载 agentlink.Path 路由用）。
func AgentHub() *agentlink.Hub { return agentHub }

// NodeIDByKey 按节点 key 查节点 ID（agent WebSocket 鉴权）。
func NodeIDByKey(ctx context.Context, key string) (int64, bool, error) {
	node, err := dal.Node.WithContext(ctx).Select(dal.Node.ID).Where(dal.Node.Key.Eq(key)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return node.ID, true, nil
}
