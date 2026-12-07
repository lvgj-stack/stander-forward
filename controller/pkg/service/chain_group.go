package service

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/google/uuid"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func addChainGroup(ctx context.Context, _ *app.RequestContext, r *req.AddChainGroupReq) (*resp.AddChainGroupResp, error) {
	members := make(map[int64]req.ChainEntityForChainGroup, len(r.Chains))
	ids := make([]int64, 0, len(r.Chains))
	for _, m := range r.Chains {
		members[m.ID] = m
		ids = append(ids, m.ID)
	}
	chains, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.In(ids...)).Find()
	if err != nil {
		return nil, err
	}

	groupID := uuid.New().String()
	rows := make([]*entity.ChainGroup, 0, len(chains))
	for _, chain := range chains {
		m := members[chain.ID]
		rows = append(rows, &entity.ChainGroup{
			ChainID:        chain.ID,
			ChainGroupID:   groupID,
			ChainGroupName: &r.Name,
			Backup:         m.Backup,
			MaxFails:       &m.MaxFails,
			Timeout:        &m.Timeout,
			Weight:         &m.Weight,
			ChainName:      chain.ChainName,
		})
	}
	if err := dal.ChainGroup.WithContext(ctx).CreateInBatches(rows, 10); err != nil {
		return nil, err
	}
	return &resp.AddChainGroupResp{}, nil
}

func delChainGroup(ctx context.Context, _ *app.RequestContext, r *req.DelChainGroupReq) (*resp.EmptyResp, error) {
	if _, err := dal.ChainGroup.WithContext(ctx).
		Where(dal.ChainGroup.ChainGroupID.Eq(r.ChainGroupID)).Delete(&entity.ChainGroup{}); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

func listChainGroup(ctx context.Context, c *app.RequestContext, _ *req.ListChainGroupReq) (*resp.ListChainGroupsResp, error) {
	if !callerOf(c).superAdmin() {
		return &resp.ListChainGroupsResp{}, nil
	}
	groups, err := dal.ChainGroup.WithContext(ctx).
		Distinct(dal.ChainGroup.ChainGroupID, dal.ChainGroup.ChainGroupName).
		Select(dal.ChainGroup.ChainGroupID, dal.ChainGroup.ChainGroupName).Find()
	if err != nil {
		return nil, err
	}
	res := &resp.ListChainGroupsResp{}
	for _, g := range groups {
		res.ChainGroups = append(res.ChainGroups, &resp.ChainGroupVO{
			ChainGroupID:   g.ChainGroupID,
			ChainGroupName: *g.ChainGroupName,
		})
	}
	return res, nil
}
