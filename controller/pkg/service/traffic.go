package service

import (
	"context"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

// userPlanUsage 缓存用户当前套餐周期已用流量（字节），key 为用户 ID，由 refreshUserPlanUsage 每 30 秒刷新。
var userPlanUsage = sync.Map{}

// usedTrafficBytes 返回用户当前套餐周期已用的计费流量（字节）。
func usedTrafficBytes(uid int32) int64 {
	if v, ok := userPlanUsage.Load(uid); ok {
		return v.(int64)
	}
	return 0
}

// usedTrafficGB 返回已用流量（GB，取整），只给旧字段兼容用。
func usedTrafficGB(uid int32) int64 { return usedTrafficBytes(uid) / gb }

// Setup 启动控制面后台任务。任务中的单次失败只记录日志，下个周期继续（spec 0011）。
func Setup(ctx context.Context) {
	resets := make(chan *entity.User, 10)
	go resetUserTraffic(ctx, resets)
	go every(ctx, 30*time.Second, "refresh user plan usage", func(ctx context.Context) error {
		return refreshUserPlanUsage(ctx, resets)
	})
	go every(ctx, time.Minute, "log user plan usage", logUserPlanUsage)
	go every(ctx, time.Hour, "cleanup stats", func(ctx context.Context) error { return cleanupStats(ctx, time.Now()) })
}

// every 每隔 interval 执行一次 fn，出错只记日志，直到 ctx 结束。
func every(ctx context.Context, interval time.Duration, name string, fn func(context.Context) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := fn(ctx); err != nil {
				hlog.Errorf("%s failed: %v", name, err)
			}
		}
	}
}

// resetUserTraffic 把周期已结束或流量超额的用户的流量重置时间顺延一个周期（未到期前）。
func resetUserTraffic(ctx context.Context, resets <-chan *entity.User) {
	for {
		select {
		case <-ctx.Done():
			return
		case user := <-resets:
			next := addPeriod(time.Now(), entity.PlanPeriod(*user.TrafficPlan.Period), 1, 0)
			if user.ExpirationTime == nil || !user.ExpirationTime.Add(5*time.Hour).After(next) {
				hlog.Warnf("user expired! user: %s", *user.Username)
				continue
			}
			if _, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(*user.ID)).Update(dal.User.ResetTrafficTime, next); err != nil {
				hlog.Errorf("failed to refresh user reset time, user: %v, err: %v", user, err)
			}
		}
	}
}

// refreshUserPlanUsage 统计每个用户当前套餐周期的用量写入 userPlanUsage；
// 周期已结束或流量超额的用户交给 resetUserTraffic 顺延流量重置时间。
func refreshUserPlanUsage(ctx context.Context, resets chan<- *entity.User) error {
	users, err := dal.User.WithContext(ctx).Preload(dal.User.TrafficPlan).Find()
	if err != nil {
		return err
	}
	for _, user := range users {
		if user.ResetTrafficTime == nil || user.TrafficPlan.Period == nil {
			continue
		}
		to := *user.ResetTrafficTime
		from := addPeriod(to, entity.PlanPeriod(*user.TrafficPlan.Period), -1, -1)
		var used struct{ Total int64 }
		if err := dal.UserDailyTraffic.WithContext(ctx).Select(dal.UserDailyTraffic.TotalTraffic.Sum().As("total")).
			Where(
				dal.UserDailyTraffic.UserID.Eq(*user.ID),
				dal.UserDailyTraffic.Date.Gte(from),
				dal.UserDailyTraffic.Date.Lte(to),
			).Scan(&used); err != nil {
			return err
		}
		if time.Now().After(to) || used.Total > user.TrafficPlan.TotalTraffic {
			select {
			case resets <- user:
			default: // 上一批还没处理完，下个周期再提交
			}
		}
		userPlanUsage.Store(*user.ID, used.Total)
	}
	return nil
}

// logUserPlanUsage 打印各用户的流量使用情况。
func logUserPlanUsage(ctx context.Context) error {
	users, err := dal.User.WithContext(ctx).Preload(dal.User.TrafficPlan).Find()
	if err != nil {
		return err
	}
	for _, user := range users {
		var resetTime time.Time
		if user.ResetTrafficTime != nil {
			resetTime = *user.ResetTrafficTime
		}
		hlog.Infof("UserPlanUsage: %8s, Traffic: %.2f/%d GB, %v", *user.Username,
			float64(usedTrafficBytes(*user.ID))/gb, user.TrafficPlan.TotalTraffic/gb, resetTime)
	}
	return nil
}
