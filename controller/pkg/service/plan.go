package service

import (
	"context"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func associatePlan(ctx context.Context, _ *app.RequestContext, r *req.AssociatePlanReq) (*resp.EmptyResp, error) {
	plan, err := dal.TrafficPlan.WithContext(ctx).Where(dal.TrafficPlan.ID.Eq(r.PlanId)).First()
	if err != nil {
		return nil, err
	}
	next := addPeriod(time.Now(), entity.PlanPeriod(*plan.Period), 1, 0)
	if _, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(r.UserId)).Updates(&entity.User{
		PlanID:           r.PlanId,
		ExpirationTime:   &next,
		ResetTrafficTime: &next,
	}); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

func listPlans(ctx context.Context, _ *app.RequestContext, _ *req.ListPlansReq) (*resp.ListPlansResp, error) {
	plans, err := dal.TrafficPlan.WithContext(ctx).Find()
	if err != nil {
		return nil, err
	}
	items := make([]*resp.PlanTo, 0, len(plans))
	for _, p := range plans {
		items = append(items, &resp.PlanTo{TrafficPlan: p})
	}
	return &resp.ListPlansResp{Plans: items}, nil
}

// AssociatePlan 是 plan/AssociatePlan 的进程内入口（控制台新建用户时调用）。
func AssociatePlan(ctx context.Context, userID int32, planID int64) error {
	_, err := associatePlan(ctx, nil, &req.AssociatePlanReq{UserId: userID, PlanId: planID})
	return err
}
