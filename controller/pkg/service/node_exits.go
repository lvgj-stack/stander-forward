package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 入口可选出口（spec 0020）：表 node_allowed_exits（DDL 见 model/node_exits.go）不经 gorm gen，用原生 SQL。
// 「入口」指规则所在的节点（出口节点上也可以建规则），「出口」指中转链所在的节点。某入口没有配置 = 不限制。

const outboundNodeType = "outbound"

// allowedExits 返回节点上的规则可以使用的出口节点集合；nil 表示不限制。
// 只算未删除的出口：配置的出口全部被删后与未配置一致。
// 表不存在（启动时建表失败）时不可能有配置，视为不限制；其它读失败返回错误，调用方不应放行。
func allowedExits(ctx context.Context, nodeID int64) (map[int64]bool, error) {
	var ids []int64
	err := model.GetDb().WithContext(ctx).Raw(`SELECT a.exit_node_id FROM node_allowed_exits a
JOIN nodes e ON e.id = a.exit_node_id AND e.deleted_at IS NULL
WHERE a.node_id = ?`, nodeID).Scan(&ids).Error
	if model.IsTableMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取节点 %d 的可选出口失败：%w", nodeID, err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// exitAllowed 判断 exitNodeID 是否在可选出口集合内；set 为 nil（未配置）时总是允许。
func exitAllowed(set map[int64]bool, exitNodeID int64) bool {
	return set == nil || set[exitNodeID]
}

// checkChainExit 校验节点 node 上的规则能否使用中转链 chain（落在出口 chain.NodeID 上）。
func checkChainExit(ctx context.Context, node *entity.Node, chain *entity.Chain) error {
	set, err := allowedExits(ctx, node.ID)
	if err != nil {
		return err
	}
	if exitAllowed(set, chain.NodeID) {
		return nil
	}
	exitName := fmt.Sprintf("#%d", chain.NodeID)
	if exit, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(chain.NodeID)).First(); err == nil {
		exitName = nodeNameOf(exit)
	}
	return fmt.Errorf("入口「%s」不能使用出口「%s」的隧道（管理员已限制该入口的可选出口）", nodeNameOf(node), exitName)
}

func nodeNameOf(n *entity.Node) string {
	if n.NodeName == nil || *n.NodeName == "" {
		return fmt.Sprintf("#%d", n.ID)
	}
	return *n.NodeName
}

// normalizeExitIDs 去重并升序排列出口 ID；出现无效 ID 或节点自身时报错。
func normalizeExitIDs(nodeID int64, ids []int64) ([]int64, error) {
	out := slices.Clone(ids)
	slices.Sort(out)
	out = slices.Compact(out)
	for _, id := range out {
		if id <= 0 {
			return nil, fmt.Errorf("出口节点 ID %d 无效", id)
		}
		if id == nodeID {
			return nil, errors.New("不能把节点自身设为出口")
		}
	}
	return out, nil
}

// nodeExitRow 是 node_allowed_exits 的一行。
type nodeExitRow struct {
	NodeID     int64
	ExitNodeID int64
}

// groupNodeExits 把按 (node_id, exit_node_id) 排好序的行聚合成每个入口一条。
func groupNodeExits(rows []nodeExitRow) []*resp.NodeExitsVO {
	out := []*resp.NodeExitsVO{}
	for _, r := range rows {
		if n := len(out); n > 0 && out[n-1].NodeId == r.NodeID {
			out[n-1].ExitNodeIds = append(out[n-1].ExitNodeIds, r.ExitNodeID)
			continue
		}
		out = append(out, &resp.NodeExitsVO{NodeId: r.NodeID, ExitNodeIds: []int64{r.ExitNodeID}})
	}
	return out
}

func listNodeExits(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListNodeExitsResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	var rows []nodeExitRow
	if err := model.GetDb().WithContext(ctx).Raw(`SELECT a.node_id, a.exit_node_id FROM node_allowed_exits a
JOIN nodes n ON n.id = a.node_id AND n.deleted_at IS NULL
JOIN nodes e ON e.id = a.exit_node_id AND e.deleted_at IS NULL
ORDER BY a.node_id, a.exit_node_id`).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return &resp.ListNodeExitsResp{Nodes: groupNodeExits(rows)}, nil
}

func setNodeExits(ctx context.Context, c *app.RequestContext, r *req.SetNodeExitsReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	ids, err := normalizeExitIDs(r.NodeId, r.ExitNodeIds)
	if err != nil {
		return nil, err
	}
	if _, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.NodeId)).First(); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("节点 %d 不存在", r.NodeId)
		}
		return nil, err
	}
	if len(ids) > 0 {
		var found []int64
		if err := dal.Node.WithContext(ctx).Select(dal.Node.ID).
			Where(dal.Node.ID.In(ids...), dal.Node.NodeType.Eq(outboundNodeType)).Scan(&found); err != nil {
			return nil, err
		}
		for _, id := range ids {
			if !slices.Contains(found, id) {
				return nil, fmt.Errorf("出口节点 %d 不存在或不是出口节点", id)
			}
		}
	}

	now := time.Now()
	err = model.GetDb().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM node_allowed_exits WHERE node_id = ?", r.NodeId).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		values := make([]string, 0, len(ids))
		args := make([]any, 0, len(ids)*3)
		for _, id := range ids {
			values = append(values, "(?, ?, ?)")
			args = append(args, r.NodeId, id, now)
		}
		return tx.Exec("INSERT INTO node_allowed_exits (node_id, exit_node_id, created_at) VALUES "+
			strings.Join(values, ", "), args...).Error
	})
	if err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

// deleteNodeExits 删除节点作为入口和作为出口的可选出口配置（删除节点时调用）。
func deleteNodeExits(ctx context.Context, nodeID int64) error {
	return model.GetDb().WithContext(ctx).
		Exec("DELETE FROM node_allowed_exits WHERE node_id = ? OR exit_node_id = ?", nodeID, nodeID).Error
}
