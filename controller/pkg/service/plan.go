package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 套餐（spec 0013）：
//   - user.reset_traffic_time 是当前流量周期的结束时刻（= 下次重置），周期只按「锚点 + 整周期」推进，与到期时间无关；
//   - user.period_used 是当前周期已用的计费字节，与每日流量在同一个统计事务里累加（saveStats）；
//   - user.expiration_time 为空表示永不过期，只影响状态。
//
// 计算部分是不碰数据库的纯函数（planStatusOf / nextResetTime / editUserFields 等）。

// 套餐状态。
const (
	PlanStatusNone     = "none"     // 未绑定套餐
	PlanStatusActive   = "active"   // 正常
	PlanStatusExceeded = "exceeded" // 本周期流量已用完
	PlanStatusExpired  = "expired"  // 已过到期时间（优先于 exceeded）
)

const (
	colPlanID     = "plan_id"
	colExpiration = "expiration_time"
	colResetTime  = "reset_traffic_time"
	colPeriodUsed = "period_used"
)

// maxRollPeriods 是一次顺延最多跨过的周期数（月付约 100 年），防御异常的历史数据。
const maxRollPeriods = 1200

var (
	// planUsageReady 表示 user.period_used 列可用：不可用时统计事务不累加、周期不顺延，写用户时不写该列。
	planUsageReady atomic.Bool
	// planUsageBackfill 表示本副本刚加上 period_used 列，启动后台任务前要按每日流量回填一次。
	planUsageBackfill bool
)

// ConfigurePlanUsage 在 Setup 之前由控制面启动流程调用（见 pkg.RunController）。
func ConfigurePlanUsage(ready, backfill bool) {
	planUsageReady.Store(ready)
	planUsageBackfill = ready && backfill
	if !ready {
		hlog.Errorf("[plan] column user.period_used is missing, plan usage will not be metered")
	}
}

// periodOf 返回套餐周期；套餐不存在或周期值未知时 ok 为 false。
func periodOf(plan *entity.TrafficPlan) (entity.PlanPeriod, bool) {
	if plan == nil || plan.ID == 0 || plan.Period == nil {
		return 0, false
	}
	p := entity.PlanPeriod(*plan.Period)
	return p, p >= entity.Month && p <= entity.Year
}

// planStatusOf 计算用户的套餐状态（u.TrafficPlan 需已 Preload）。
func planStatusOf(u *entity.User, now time.Time) string {
	if u.PlanID == 0 || u.TrafficPlan.ID == 0 {
		return PlanStatusNone
	}
	if u.ExpirationTime != nil && !u.ExpirationTime.After(now) {
		return PlanStatusExpired
	}
	if total := u.TrafficPlan.TotalTraffic; total > 0 && u.PeriodUsed >= total {
		return PlanStatusExceeded
	}
	return PlanStatusActive
}

// nextResetTime 返回周期结束时刻 end 之后第一个晚于 now 的周期边界：从 end 起按整周期顺延，保持原有锚点；
// end 为空时为 now + 一个周期。end 已晚于 now 时原样返回。周期未知时 ok 为 false。
func nextResetTime(end *time.Time, period entity.PlanPeriod, now time.Time) (time.Time, bool) {
	if period < entity.Month || period > entity.Year {
		return time.Time{}, false
	}
	if end == nil {
		return addPeriod(now, period, 1, 0), true
	}
	next := *end
	for i := 0; !next.After(now); i++ {
		if i >= maxRollPeriods { // 异常旧数据：从现在重新起算
			return addPeriod(now, period, 1, 0), true
		}
		next = addPeriod(next, period, 1, 0)
	}
	return next, true
}

// startPeriodFields 是「从 now 开始新的流量周期」要写的列：已用清零，周期结束时刻为 now + 一个周期。
func startPeriodFields(period entity.PlanPeriod, now time.Time) map[string]any {
	return map[string]any{colPeriodUsed: int64(0), colResetTime: addPeriod(now, period, 1, 0)}
}

// editUserFields 计算 EditUser 要更新的列（u 需已 Preload 套餐）。newPlan 是 r.PlanId 指向的套餐，
// 只有 r.PlanId 非 0 且与当前套餐不同时才需要，查不到时传 nil。返回空 map 表示无需修改。
func editUserFields(u *entity.User, newPlan *entity.TrafficPlan, r *req.EditUserReq, now time.Time) (map[string]any, error) {
	fields := map[string]any{}
	switch {
	case r.ExpirationTime != nil && r.NeverExpire:
		return nil, errors.New("ExpirationTime 与 NeverExpire 不能同时设置")
	case r.ExpirationTime != nil:
		fields[colExpiration] = *r.ExpirationTime
	case r.NeverExpire:
		fields[colExpiration] = nil
	}

	planID, plan := u.PlanID, &u.TrafficPlan
	startNew := r.ResetTraffic
	if r.PlanId != nil && *r.PlanId != u.PlanID {
		if *r.PlanId == 0 { // 解绑
			fields[colPlanID] = int64(0)
			fields[colResetTime] = nil
			fields[colPeriodUsed] = int64(0)
			planID, plan = 0, nil
		} else {
			if newPlan == nil || newPlan.ID != *r.PlanId {
				return nil, fmt.Errorf("套餐 %d 不存在", *r.PlanId)
			}
			fields[colPlanID] = newPlan.ID
			// 原来没有进行中的周期时从现在开始；否则保留当前周期与已用，下次顺延按新套餐周期
			if u.PlanID == 0 || u.ResetTrafficTime == nil {
				startNew = true
			}
			planID, plan = newPlan.ID, newPlan
		}
	}
	if startNew {
		if planID == 0 {
			return nil, errors.New("用户未绑定套餐，无法开始新的流量周期")
		}
		period, ok := periodOf(plan)
		if !ok {
			return nil, fmt.Errorf("套餐 %d 的周期无效", planID)
		}
		maps.Copy(fields, startPeriodFields(period, now))
	}
	return fields, nil
}

// updateUser 按列更新用户；period_used 列不可用时跳过该列。
func updateUser(ctx context.Context, id int32, fields map[string]any) error {
	if !planUsageReady.Load() {
		delete(fields, colPeriodUsed)
	}
	if len(fields) == 0 {
		return nil
	}
	_, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(id)).Updates(fields)
	return err
}

// findPlan 查套餐，不存在时返回可读的错误。
func findPlan(ctx context.Context, id int64) (*entity.TrafficPlan, error) {
	plan, err := dal.TrafficPlan.WithContext(ctx).Where(dal.TrafficPlan.ID.Eq(id)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("套餐 %d 不存在", id)
	}
	return plan, err
}

// associatePlanFields 是新建用户绑定套餐要写的列：到期时间与周期结束时刻都是 now + 一个周期，已用清零。
func associatePlanFields(plan *entity.TrafficPlan, now time.Time) (map[string]any, error) {
	period, ok := periodOf(plan)
	if !ok {
		return nil, fmt.Errorf("套餐 %d 的周期无效", plan.ID)
	}
	fields := startPeriodFields(period, now)
	fields[colPlanID] = plan.ID
	fields[colExpiration] = fields[colResetTime]
	return fields, nil
}

func associatePlan(ctx context.Context, _ *app.RequestContext, r *req.AssociatePlanReq) (*resp.EmptyResp, error) {
	if r.PlanId == 0 { // 新建用户时不选套餐
		return &resp.EmptyResp{}, nil
	}
	plan, err := findPlan(ctx, r.PlanId)
	if err != nil {
		return nil, err
	}
	fields, err := associatePlanFields(plan, time.Now())
	if err != nil {
		return nil, err
	}
	if err := updateUser(ctx, r.UserId, fields); err != nil {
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

// maxPlanNameLen 是套餐名称的最大字符数（spec 0019）。
const maxPlanNameLen = 64

// planOf 校验并规范化套餐属性（名称去首尾空格），AddPlan 与 EditPlan 共用（spec 0019）。
func planOf(name string, total int64, period int32) (*entity.TrafficPlan, error) {
	name = strings.TrimSpace(name)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return nil, errors.New("套餐名称不能为空")
	case n > maxPlanNameLen:
		return nil, fmt.Errorf("套餐名称不能超过 %d 个字符", maxPlanNameLen)
	}
	if total <= 0 {
		return nil, errors.New("每周期流量必须大于 0")
	}
	if p := entity.PlanPeriod(period); p < entity.Month || p > entity.Year {
		return nil, fmt.Errorf("套餐周期 %d 无效（0 月 / 1 季 / 2 半年 / 3 年）", period)
	}
	return &entity.TrafficPlan{PlanName: &name, TotalTraffic: total, Period: &period}, nil
}

// checkPlanName 检查名称是否与其他未删除的套餐（id 以外）重名。
func checkPlanName(ctx context.Context, id int64, name string) error {
	n, err := dal.TrafficPlan.WithContext(ctx).Where(dal.TrafficPlan.PlanName.Eq(name), dal.TrafficPlan.ID.Neq(id)).Count()
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("套餐名称「%s」已存在", name)
	}
	return nil
}

// addPlan 新建套餐（仅超级管理员，spec 0019）。
func addPlan(ctx context.Context, c *app.RequestContext, r *req.AddPlanReq) (*resp.AddPlanResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	plan, err := planOf(r.PlanName, r.TotalTraffic, r.Period)
	if err != nil {
		return nil, err
	}
	if err := checkPlanName(ctx, 0, *plan.PlanName); err != nil {
		return nil, err
	}
	if err := dal.TrafficPlan.WithContext(ctx).Create(plan); err != nil {
		return nil, err
	}
	return &resp.AddPlanResp{ID: plan.ID}, nil
}

// editPlan 修改套餐名称 / 每周期流量 / 周期（仅超级管理员，spec 0019）。绑定该套餐的用户：名称与流量在查询时
// Preload，立即生效；用户的重置时间、到期时间与已用都在 user 表上，不动，周期变化从下一次顺延起生效。
func editPlan(ctx context.Context, c *app.RequestContext, r *req.EditPlanReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	plan, err := planOf(r.PlanName, r.TotalTraffic, r.Period)
	if err != nil {
		return nil, err
	}
	old, err := findPlan(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	// 名称不变时不查重，存量数据里已有的同名套餐仍可编辑
	if old.PlanName == nil || *old.PlanName != *plan.PlanName {
		if err := checkPlanName(ctx, r.ID, *plan.PlanName); err != nil {
			return nil, err
		}
	}
	if _, err := dal.TrafficPlan.WithContext(ctx).Where(dal.TrafficPlan.ID.Eq(r.ID)).Updates(map[string]any{
		dal.TrafficPlan.PlanName.ColumnName().String():     *plan.PlanName,
		dal.TrafficPlan.TotalTraffic.ColumnName().String(): plan.TotalTraffic,
		dal.TrafficPlan.Period.ColumnName().String():       *plan.Period,
	}); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

// deletePlan 软删除套餐（仅超级管理员，spec 0019）；仍有用户绑定时拒绝。
func deletePlan(ctx context.Context, c *app.RequestContext, r *req.DeletePlanReq) (*resp.EmptyResp, error) {
	if !callerOf(c).superAdmin() {
		return nil, permissionDenyError
	}
	if _, err := findPlan(ctx, r.ID); err != nil {
		return nil, err
	}
	n, err := dal.User.WithContext(ctx).Where(dal.User.PlanID.Eq(r.ID)).Count()
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("仍有 %d 位用户使用该套餐，请先为他们更换或解绑套餐", n)
	}
	if _, err := dal.TrafficPlan.WithContext(ctx).Where(dal.TrafficPlan.ID.Eq(r.ID)).Delete(); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

// AssociatePlan 是 plan/AssociatePlan 的进程内入口（控制台新建用户时调用），planID 为 0 时不绑定。
func AssociatePlan(ctx context.Context, userID int32, planID int64) error {
	_, err := associatePlan(ctx, nil, &req.AssociatePlanReq{UserId: userID, PlanId: planID})
	return err
}

// planUsers 返回绑定了套餐的用户（含套餐）。
func planUsers(ctx context.Context) ([]*entity.User, error) {
	return dal.User.WithContext(ctx).Where(dal.User.PlanID.Neq(0)).Preload(dal.User.TrafficPlan).Find()
}

// rollPlanPeriods 把周期已结束（或还没有周期）的用户顺延到下一个周期并清零已用。
// 条件更新（重置时间仍是读到的旧值）保证多副本并发时只生效一次。
func rollPlanPeriods(ctx context.Context) error {
	users, err := planUsers(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, u := range users {
		if u.ID == nil || (u.ResetTrafficTime != nil && u.ResetTrafficTime.After(now)) {
			continue
		}
		period, ok := periodOf(&u.TrafficPlan)
		if !ok {
			hlog.Warnf("[plan] user %d: plan %d has no valid period, skip rolling", *u.ID, u.PlanID)
			continue
		}
		next, _ := nextResetTime(u.ResetTrafficTime, period, now)
		q := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(*u.ID))
		if u.ResetTrafficTime == nil {
			q = q.Where(dal.User.ResetTrafficTime.IsNull())
		} else {
			q = q.Where(dal.User.ResetTrafficTime.Eq(*u.ResetTrafficTime))
		}
		res, err := q.UpdateSimple(dal.User.PeriodUsed.Value(0), dal.User.ResetTrafficTime.Value(next))
		if err != nil {
			return err
		}
		if res.RowsAffected > 0 {
			hlog.Infof("[plan] user %d: new traffic period until %s, last period used %d bytes", *u.ID, next.Format(time.DateTime), u.PeriodUsed)
		}
	}
	return nil
}

// backfillWindow 计算回填用的周期：end 为当前周期结束时刻（停在过去的先顺延），from 为该周期开始当天零点。
func backfillWindow(reset *time.Time, period entity.PlanPeriod, now time.Time) (end, from time.Time, ok bool) {
	end, ok = nextResetTime(reset, period, now)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	return end, dayOf(addPeriod(end, period, -1, 0)), true
}

// backfillPlanUsage 在刚加上 period_used 列后执行一次：按每日流量估算每个用户当前周期的已用（天粒度，
// 周期开始当天整天计入），并把停在过去的重置时间顺延到当前周期。
func backfillPlanUsage(ctx context.Context) error {
	users, err := planUsers(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, u := range users {
		if u.ID == nil {
			continue
		}
		period, ok := periodOf(&u.TrafficPlan)
		if !ok {
			continue
		}
		end, from, _ := backfillWindow(u.ResetTrafficTime, period, now)
		var used struct{ Total int64 }
		if err := dal.UserDailyTraffic.WithContext(ctx).Select(dal.UserDailyTraffic.TotalTraffic.Sum().As("total")).
			Where(dal.UserDailyTraffic.UserID.Eq(*u.ID), dal.UserDailyTraffic.Date.Gte(from)).Scan(&used); err != nil {
			return err
		}
		if err := updateUser(ctx, *u.ID, map[string]any{colResetTime: end, colPeriodUsed: used.Total}); err != nil {
			return err
		}
		hlog.Infof("[plan] backfill user %d: used %d bytes since %s, period ends %s", *u.ID, used.Total,
			from.Format(time.DateOnly), end.Format(time.DateTime))
	}
	return nil
}
