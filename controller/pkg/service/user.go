package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"gorm.io/gen"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// getUserPlanInfo 返回用户套餐信息；普通用户只能查自己（spec 0013）。
func getUserPlanInfo(ctx context.Context, c *app.RequestContext, r *req.GetUserPlanInfoReq) (*resp.GetUserPlanInfoResp, error) {
	if who := callerOf(c); !who.superAdmin() && who.UserID != r.UserId {
		return nil, permissionDenyError
	}
	user, err := findUser(ctx, r.UserId)
	if err != nil {
		return nil, err
	}
	daily, err := dal.UserDailyTraffic.WithContext(ctx).Where(dal.UserDailyTraffic.UserID.Eq(r.UserId)).
		Order(dal.UserDailyTraffic.Date.Desc()).Limit(30).Find()
	if err != nil {
		return nil, err
	}
	slices.Reverse(daily) // 按日期升序

	res := planInfoOf(user, time.Now())
	for _, d := range daily {
		res.DailyTraffics = append(res.DailyTraffics, resp.DailyTraffic{Date: d.Date, Traffic: int32(d.TotalTraffic / gb), Bytes: d.TotalTraffic})
	}
	return res, nil
}

// planInfoOf 把用户（含套餐）转换为 GetUserPlanInfo 的返回（不含每日流量）。
func planInfoOf(u *entity.User, now time.Time) *resp.GetUserPlanInfoResp {
	res := &resp.GetUserPlanInfoResp{Status: planStatusOf(u, now)}
	if u.Username != nil {
		res.Username = *u.Username
	}
	if res.Status == PlanStatusNone {
		return res
	}
	p := &u.TrafficPlan
	res.PlanId = p.ID
	if p.PlanName != nil {
		res.PlanName = *p.PlanName
	}
	if p.Period != nil {
		res.PlanPeriod = *p.Period
	}
	res.ExpirationTime, res.ResetTrafficTime = u.ExpirationTime, u.ResetTrafficTime
	res.PlanBytes, res.UsedBytes = p.TotalTraffic, u.PeriodUsed
	res.PlanTraffic, res.UsedTraffic = int32(p.TotalTraffic/gb), int32(u.PeriodUsed/gb)
	return res
}

// userTo 把用户（含套餐）转换为 ListUsers 的一行：不返回密码哈希；未绑定套餐时已用为 0。
func userTo(u *entity.User, now time.Time) *resp.UserTo {
	u.Password = nil
	status := planStatusOf(u, now)
	used := u.PeriodUsed
	if status == PlanStatusNone {
		used = 0
	}
	return &resp.UserTo{User: u, Status: status, UsedTraffic: used / gb, UsedBytes: used}
}

func findUser(ctx context.Context, id int32) (*entity.User, error) {
	user, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(id)).Preload(dal.User.TrafficPlan).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("用户 %d 不存在", id)
	}
	return user, err
}

// listUsers 分页列出用户及套餐状态（仅超级管理员）。
func listUsers(ctx context.Context, c *app.RequestContext, r *req.ListUsersReq) (*resp.ListUsersResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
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
	now := time.Now()
	items := make([]*resp.UserTo, 0, len(users))
	for _, user := range users {
		items = append(items, userTo(user, now))
	}
	return &resp.ListUsersResp{PageSize: r.PageSize, PageNumber: r.PageNo, TotalCount: count, Users: items}, nil
}

// editUser 修改用户套餐：到期时间、更换 / 解绑套餐、开始新周期（仅超级管理员，spec 0013）。
func editUser(ctx context.Context, c *app.RequestContext, r *req.EditUserReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	user, err := findUser(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	var newPlan *entity.TrafficPlan
	if r.PlanId != nil && *r.PlanId != 0 && *r.PlanId != user.PlanID {
		if newPlan, err = findPlan(ctx, *r.PlanId); err != nil {
			return nil, err
		}
	}
	fields, err := editUserFields(user, newPlan, r, time.Now())
	if err != nil {
		return nil, err
	}
	if err := updateUser(ctx, r.ID, fields); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}
