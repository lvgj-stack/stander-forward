package service

import (
	"context"
	"errors"
	"slices"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/google/uuid"
	"github.com/thoas/go-funk"
	"gorm.io/gen"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// userNodeIDs 返回直接授权给用户本人的节点 ID。
func userNodeIDs(ctx context.Context, uid int32) ([]int64, error) {
	var ids []int64
	err := dal.UserRoleNodeMapping.WithContext(ctx).Select(dal.UserRoleNodeMapping.NodeID).
		Where(dal.UserRoleNodeMapping.UserID.Eq(uid)).Scan(&ids)
	return ids, err
}

func checkUserNodePermission(ctx context.Context, c *app.RequestContext, nodeIds ...int64) error {
	who := callerOf(c)
	if who.superAdmin() {
		return nil
	}
	available, err := userNodeIDs(ctx, who.UserID)
	if err != nil {
		return err
	}
	for _, id := range nodeIds {
		if !funk.ContainsInt64(available, id) {
			return permissionDenyError
		}
	}
	return nil
}

func addNode(ctx context.Context, c *app.RequestContext, r *req.AddNodeReq) (*resp.AddNodeResp, error) {
	who := callerOf(c)
	key := uuid.New().String()
	node := &entity.Node{NodeName: &r.NodeName, Key: &key, NodeType: &r.NodeType, Rate: r.Rate}
	if err := dal.Node.WithContext(ctx).Create(node); err != nil {
		return nil, err
	}
	// 超级管理员创建的节点授权给角色，其余用户授权给本人。
	mapping := &entity.UserRoleNodeMapping{NodeID: int32(node.ID)}
	if who.superAdmin() {
		mapping.RoleCode = &who.Role
	} else {
		mapping.UserID = &who.UserID
	}
	if err := dal.UserRoleNodeMapping.WithContext(ctx).Create(mapping); err != nil {
		return nil, err
	}
	return &resp.AddNodeResp{Key: key}, nil
}

func delNode(ctx context.Context, c *app.RequestContext, r *req.DelNodeReq) (*resp.DelNodeResp, error) {
	who := callerOf(c)
	if !who.superAdmin() {
		_, err := dal.UserRoleNodeMapping.WithContext(ctx).
			Where(dal.UserRoleNodeMapping.UserID.Eq(who.UserID), dal.UserRoleNodeMapping.NodeID.Eq(int32(r.ID))).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, permissionDenyError
		}
		if err != nil {
			return nil, err
		}
	}
	if _, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.ID)).Delete(&entity.Node{}); err != nil {
		return nil, err
	}
	if _, err := dal.UserRoleNodeMapping.WithContext(ctx).
		Where(dal.UserRoleNodeMapping.NodeID.Eq(int32(r.ID))).Delete(&entity.UserRoleNodeMapping{}); err != nil {
		return nil, err
	}
	// 可选出口配置读取时只算未删除的出口，清理失败不影响结果，只记日志（spec 0020）
	if err := deleteNodeExits(ctx, r.ID); err != nil {
		hlog.Warnf("Node: DeleteNode, delete allowed exits of node %d failed: %v", r.ID, err)
	}
	return &resp.DelNodeResp{ID: r.ID}, nil
}

func registerNode(ctx context.Context, c *app.RequestContext, r *req.RegisterNodeReq) (*resp.RegisterNodeResp, error) {
	key := string(c.GetHeader(common.KeyHeader))
	node, err := dal.Node.WithContext(ctx).Where(dal.Node.Key.Eq(key)).First()
	if err != nil {
		return nil, err
	}

	clientIP := r.Ipv4
	if r.PreferIpv6 {
		clientIP = r.Ipv6
	}
	if clientIP == "" {
		clientIP = c.ClientIP()
	}
	port := r.Port
	if port == 0 {
		port = 8123
	}
	managerIP := r.ManagerIp
	if managerIP == "" {
		managerIP = clientIP
	}
	hlog.Infof("Node: RegisterNode, ClientIP: %s, Port: %d", clientIP, port)

	rules, err := dal.Rule.WithContext(ctx).Where(dal.Rule.NodeID.Eq(node.ID)).Preload(dal.Rule.Chain).Find()
	if err != nil {
		return nil, err
	}
	chains, err := dal.Chain.WithContext(ctx).Where(dal.Chain.NodeID.Eq(node.ID)).Find()
	if err != nil {
		return nil, err
	}

	res := &resp.RegisterNodeResp{Chains: []*resp.ChainVO{}, Rules: []*resp.RuleVO{}}
	for _, chain := range chains {
		res.Chains = append(res.Chains, &resp.ChainVO{ChainType: *chain.Protocol, Port: *chain.Port})
	}
	for _, rule := range rules {
		res.Rules = append(res.Rules, &resp.RuleVO{
			ListenPort: *rule.ListenPort,
			RemoteAddr: *rule.RemoteAddr,
			ChainType:  *rule.Protocol,
			ChainAddr:  chainAddrOf(&rule.Chain),
		})
	}
	res.RelayTLS = relayTLSFor(relaytls.Current())

	_, err = dal.Node.WithContext(ctx).Where(dal.Node.Key.Eq(key)).Updates(entity.Node{
		IP:        &clientIP,
		Port:      &port,
		Ipv4:      &r.Ipv4,
		Ipv6:      &r.Ipv6,
		ManagerIP: managerIP,
	})
	if err != nil {
		return nil, err
	}
	// 单独更新版本：列缺失（迁移失败）时不影响注册；v1.1.0 不上报，记为空即「未知」
	if _, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(node.ID)).
		UpdateSimple(dal.Node.AgentVersion.Value(r.AgentVersion)); err != nil {
		hlog.Warnf("Node: RegisterNode, update agent version of node %d failed: %v", node.ID, err)
	}
	return res, nil
}

func listNode(ctx context.Context, c *app.RequestContext, r *req.ListNodeReq) (*resp.ListNodeResp, error) {
	who := callerOf(c)
	var q []gen.Condition
	if !who.superAdmin() {
		var nodeIds []int64
		switch r.Scene {
		case req.DefaultListNodeScene: // 本人或本角色被授权的节点
			if err := dal.UserRoleNodeMapping.WithContext(ctx).Select(dal.UserRoleNodeMapping.NodeID).
				Where(dal.UserRoleNodeMapping.UserID.Eq(who.UserID)).
				Or(dal.UserRoleNodeMapping.RoleCode.Eq(who.Role)).Scan(&nodeIds); err != nil {
				return nil, err
			}
		case req.AddChainScene: // 只能在自己的节点上建中转链
			ids, err := userNodeIDs(ctx, who.UserID)
			if err != nil {
				return nil, err
			}
			nodeIds = ids
		}
		q = append(q, dal.Node.ID.In(nodeIds...))
	}
	if r.NodeType != "" {
		q = append(q, dal.Node.NodeType.Eq(r.NodeType))
	}
	if r.NodeName != "" {
		q = append(q, dal.Node.NodeName.Like("%"+r.NodeName+"%"))
	}
	offset, limit := pageOf(r.PageNo, r.PageSize)
	nodes, cnt, err := dal.Node.WithContext(ctx).Where(q...).Order(dal.Node.UpdatedAt.Desc()).FindByPage(offset, limit)
	if err != nil {
		return nil, err
	}
	return &resp.ListNodeResp{Nodes: nodes, TotalCount: cnt}, nil
}

func editNode(ctx context.Context, c *app.RequestContext, r *req.EditNodeReq) (*resp.EditNodeResp, error) {
	if err := checkUserNodePermission(ctx, c, r.ID); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if r.NodeName != "" {
		fields["node_name"] = r.NodeName
	}
	if r.Rate >= 0 {
		fields["rate"] = r.Rate
	}
	if _, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.ID)).Updates(fields); err != nil {
		return nil, err
	}
	return &resp.EditNodeResp{}, nil
}

func listNodeChainRelationShips(ctx context.Context, c *app.RequestContext, r *req.ListNodeChainRelationShipsReq) (*resp.ListNodeChainRelationShipsResp, error) {
	who := callerOf(c)
	node, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.NodeId)).First()
	if err != nil {
		return nil, err
	}
	if node.Iepl != 0 {
		return &resp.ListNodeChainRelationShipsResp{}, nil
	}

	// (本人或本角色可用 ∩ 该节点可用) ∪ 本人创建的中转链
	var availableChainIds, nodeChainIds []int64
	if err := dal.UserRoleChainMapping.WithContext(ctx).Select(dal.UserRoleChainMapping.ChainID).
		Where(dal.UserRoleChainMapping.UserID.Eq(who.UserID)).
		Or(dal.UserRoleChainMapping.RoleCode.Eq(who.Role)).Scan(&availableChainIds); err != nil {
		return nil, err
	}
	if err := dal.NodeChainMapping.WithContext(ctx).Select(dal.NodeChainMapping.ChainID).
		Where(dal.NodeChainMapping.NodeID.Eq(r.NodeId)).Scan(&nodeChainIds); err != nil {
		return nil, err
	}
	ownChainIds, err := userChainIDs(ctx, who.UserID)
	if err != nil {
		return nil, err
	}

	chains, err := dal.Chain.WithContext(ctx).
		Where(dal.Chain.ID.In(availableChainIds...), dal.Chain.ID.In(nodeChainIds...)).
		Or(dal.Chain.ID.In(ownChainIds...)).Preload(dal.Chain.Node).Find()
	if err != nil {
		return nil, err
	}
	// 管理员限制了该节点的可选出口时，只保留落在这些出口上的中转链（spec 0020）
	exits, err := allowedExits(ctx, r.NodeId)
	if err != nil {
		return nil, err
	}
	chains = slices.DeleteFunc(chains, func(c *entity.Chain) bool { return !exitAllowed(exits, c.NodeID) })
	return &resp.ListNodeChainRelationShipsResp{Chains: chains}, nil
}

func getNodePermissions(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) ([]int64, error) {
	who := callerOf(c)
	if !who.superAdmin() {
		return userNodeIDs(ctx, who.UserID)
	}
	var ids []int64
	err := dal.Node.WithContext(ctx).Select(dal.Node.ID).Scan(&ids)
	return ids, err
}

// relayTLSFor 返回下发给 agent 的隧道证书；控制面没有证书时为 nil。
func relayTLSFor(b *relaytls.Bundle) *resp.RelayTLSVO {
	if b == nil {
		return nil
	}
	return &resp.RelayTLSVO{CA: b.CA, Cert: b.Cert, Key: b.Key, ServerName: b.ServerName}
}
