package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gen"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func getUserPlanInfo(ctx context.Context, _ *app.RequestContext, r *req.GetUserPlanInfoReq) (*resp.GetUserPlanInfoResp, error) {
	user, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(r.UserId)).Preload(dal.User.TrafficPlan).First()
	if err != nil {
		return nil, err
	}
	daily, err := dal.UserDailyTraffic.WithContext(ctx).Where(dal.UserDailyTraffic.UserID.Eq(*user.ID)).
		Order(dal.UserDailyTraffic.Date.Desc()).Limit(30).Find()
	if err != nil {
		return nil, err
	}
	slices.Reverse(daily) // 按日期升序

	res := &resp.GetUserPlanInfoResp{
		Username:         *user.Username,
		ExpirationTime:   time.Now(),
		ResetTrafficTime: time.Now(),
		PlanTraffic:      int32(user.TrafficPlan.TotalTraffic / gb),
		UsedTraffic:      int32(usedTrafficGB(*user.ID)),
		PlanBytes:        user.TrafficPlan.TotalTraffic,
		UsedBytes:        usedTrafficBytes(*user.ID),
		PlanName:         "测试套餐",
	}
	if user.ExpirationTime != nil {
		res.ExpirationTime = *user.ExpirationTime
	}
	if user.ResetTrafficTime != nil {
		res.ResetTrafficTime = *user.ResetTrafficTime
	}
	if user.TrafficPlan.PlanName != nil {
		res.PlanName = *user.TrafficPlan.PlanName
	}
	for _, d := range daily {
		res.DailyTraffics = append(res.DailyTraffics, resp.DailyTraffic{Date: d.Date, Traffic: int32(d.TotalTraffic / gb), Bytes: d.TotalTraffic})
	}
	return res, nil
}

func listUsers(ctx context.Context, _ *app.RequestContext, r *req.ListUsersReq) (*resp.ListUsersResp, error) {
	var q []gen.Condition
	if r.Username != "" {
		q = append(q, dal.User.Username.Like(fmt.Sprintf("%%%s%%", r.Username)))
	}
	order := dal.User.ExpirationTime.Asc()
	if field, ok := dal.User.GetFieldByName(r.OrderBy); ok && r.OrderBy != "" {
		order = field.Desc()
		if r.Asc {
			order = field.Asc()
		}
	}
	users, count, err := dal.User.WithContext(ctx).Where(q...).Order(order).Preload(dal.User.TrafficPlan).
		FindByPage(r.PageSize*(r.PageNo-1), r.PageSize)
	if err != nil {
		return nil, err
	}
	items := make([]*resp.UserTo, 0, len(users))
	for _, user := range users {
		user.Password = nil // 不把密码哈希返回给前端
		items = append(items, &resp.UserTo{User: user, UsedTraffic: usedTrafficGB(*user.ID), UsedBytes: usedTrafficBytes(*user.ID)})
	}
	return &resp.ListUsersResp{PageSize: r.PageSize, PageNumber: r.PageNo, TotalCount: count, Users: items}, nil
}

func editUser(ctx context.Context, _ *app.RequestContext, r *req.EditUserReq) (*resp.EmptyResp, error) {
	fields := map[string]any{}
	if r.ExpirationTime != nil {
		fields["expiration_time"] = r.ExpirationTime
	}
	if _, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(r.ID)).Updates(fields); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}
