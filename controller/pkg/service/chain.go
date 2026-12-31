package service

import (
	"context"
	"errors"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/thoas/go-funk"
	"gorm.io/gen"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// userChainIDs 返回直接授权给用户本人（即本人创建）的中转链 ID。
func userChainIDs(ctx context.Context, uid int32) ([]int64, error) {
	var ids []int64
	err := dal.UserRoleChainMapping.WithContext(ctx).Select(dal.UserRoleChainMapping.ChainID).
		Where(dal.UserRoleChainMapping.UserID.Eq(uid)).Scan(&ids)
	return ids, err
}

func checkUserChainPermission(ctx context.Context, c *app.RequestContext, chainIds ...int64) error {
	who := callerOf(c)
	if who.superAdmin() {
		return nil
	}
	available, err := userChainIDs(ctx, who.UserID)
	if err != nil {
		return permissionDenyError
	}
	for _, id := range chainIds {
		if !funk.ContainsInt64(available, id) {
			return permissionDenyError
		}
	}
	return nil
}

func addChain(ctx context.Context, c *app.RequestContext, r *req.AddChainReq) (*resp.AddChainResp, error) {
	if r.ChainType == "" {
		r.ChainType = string(common.TCPConnector)
	}
	if err := checkUserNodePermission(ctx, c, r.NodeId); err != nil {
		return nil, err
	}
	node, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.NodeId)).First()
	if err != nil {
		return nil, err
	}
	chainIP := *node.IP
	if r.PreferIpv6 {
		chainIP = *node.Ipv6
	}

	_, err = dal.Chain.WithContext(ctx).Where(
		dal.Chain.Port.Eq(r.Port), dal.Chain.NodeID.Eq(r.NodeId), dal.Chain.IP.Eq(chainIP)).First()
	if err == nil {
		return nil, errors.New("chain port exist")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// IPv4 / IPv6 中转链可以共用同一个端口，端口上还没有中转链时才需要 agent 开始监听。
	cnt, err := dal.Chain.WithContext(ctx).Where(dal.Chain.NodeID.Eq(node.ID), dal.Chain.Port.Eq(r.Port)).Count()
	if err != nil {
		return nil, err
	}
	if cnt == 0 {
		if _, err := callAgent[resp.AddChainResp](node, "chain", "AddChain", r); err != nil {
			return nil, err
		}
	}

	chain := &entity.Chain{ChainName: &r.Name, Port: &r.Port, IP: &chainIP, NodeID: r.NodeId, Protocol: &r.ChainType}
	if err := dal.Chain.WithContext(ctx).Create(chain); err != nil {
		if isDuplicate(err) {
			return nil, errors.New("the specified chain already exist")
		}
		return nil, err
	}
	uid := callerOf(c).UserID
	if err := dal.UserRoleChainMapping.WithContext(ctx).Create(&entity.UserRoleChainMapping{
		UserID:  &uid,
		ChainID: int32(chain.ID),
	}); err != nil {
		return nil, err
	}
	return &resp.AddChainResp{}, nil
}

func delChain(ctx context.Context, c *app.RequestContext, r *req.DelChainReq) (*resp.DelChainResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	who := callerOf(c)
	if !who.superAdmin() {
		_, err := dal.UserRoleChainMapping.WithContext(ctx).
			Where(dal.UserRoleChainMapping.UserID.Eq(who.UserID), dal.UserRoleChainMapping.ChainID.Eq(int32(r.ID))).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, permissionDenyError
		}
		if err != nil {
			return nil, err
		}
	}

	if err := rejectBound(ctx, "rule_id IN (SELECT id FROM rules WHERE chain_id = ? AND deleted_at IS NULL)", r.ID); err != nil {
		return nil, err
	}
	chain, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(r.ID)).Preload(dal.Chain.Node).First()
	if err != nil {
		return nil, err
	}
	// IPv4 / IPv6 中转链可能共用端口，只有端口上最后一条中转链被删时才通知 agent 关闭端口。
	cnt, err := dal.Chain.WithContext(ctx).Where(dal.Chain.NodeID.Eq(chain.NodeID), dal.Chain.Port.Eq(*chain.Port)).Count()
	if err != nil {
		return nil, err
	}
	switch {
	case cnt == 1 && chain.Node.Key != nil:
		r.Port = *chain.Port
		if _, err := callAgent[resp.DelChainResp](&chain.Node, "chain", "DeleteChain", r); err != nil {
			if !agentAlreadyRemoved(err) {
				return nil, err
			}
			hlog.Infof("del chain on agent failed, err: %s", err.Error())
		}
	case cnt > 1 && !who.superAdmin():
		// 共用端口的中转链只允许超级管理员删除。
		return nil, permissionDenyError
	}

	if _, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(r.ID)).Delete(&entity.Chain{}); err != nil {
		return nil, err
	}
	if _, err := dal.UserRoleChainMapping.WithContext(ctx).
		Where(dal.UserRoleChainMapping.ChainID.Eq(int32(r.ID))).Delete(&entity.UserRoleChainMapping{}); err != nil {
		return nil, err
	}
	return &resp.DelChainResp{ChainId: chain.ID}, nil
}

func listChain(ctx context.Context, c *app.RequestContext, r *req.ListChainReq) (*resp.ListChainResp, error) {
	who := callerOf(c)
	var q []gen.Condition
	if !who.superAdmin() {
		var chainIds []int64
		if err := dal.UserRoleChainMapping.WithContext(ctx).Select(dal.UserRoleChainMapping.ChainID).
			Where(dal.UserRoleChainMapping.UserID.Eq(who.UserID)).
			Or(dal.UserRoleChainMapping.RoleCode.Eq(who.Role)).Scan(&chainIds); err != nil {
			return nil, err
		}
		q = append(q, dal.Chain.ID.In(chainIds...))
	}
	if r.Protocol != "" {
		q = append(q, dal.Chain.Protocol.Eq(r.Protocol))
	}
	if r.ChainName != "" {
		q = append(q, dal.Chain.ChainName.Like("%"+r.ChainName+"%"))
	}
	offset, limit := pageOf(r.PageNo, r.PageSize)
	chains, cnt, err := dal.Chain.WithContext(ctx).Where(q...).Preload(dal.Chain.Node).
		Order(dal.Chain.UpdatedAt.Desc()).FindByPage(offset, limit)
	if err != nil {
		return nil, err
	}
	return &resp.ListChainResp{Chains: chains, TotalCount: cnt}, nil
}

func editChain(ctx context.Context, c *app.RequestContext, r *req.EditChainReq) (*resp.EditChainResp, error) {
	if err := checkUserChainPermission(ctx, c, r.ID); err != nil {
		return nil, err
	}
	if _, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(r.ID)).Update(dal.Chain.ChainName, r.ChainName); err != nil {
		return nil, err
	}
	return &resp.EditChainResp{}, nil
}

func getChainPermissions(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) ([]int64, error) {
	who := callerOf(c)
	if !who.superAdmin() {
		return userChainIDs(ctx, who.UserID)
	}
	var ids []int64
	err := dal.Chain.WithContext(ctx).Select(dal.Chain.ID).Scan(&ids)
	return ids, err
}
