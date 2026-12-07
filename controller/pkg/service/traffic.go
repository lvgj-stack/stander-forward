package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gorm/clause"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/utils/cron"
)

// userPlanUsage 缓存用户当前套餐周期已用流量（字节），key 为用户 ID，由 trackUserPlanUsage 每 30 秒刷新。
var userPlanUsage = sync.Map{}

func usedTrafficGB(uid int32) int64 {
	if v, ok := userPlanUsage.Load(uid); ok {
		return v.(int64) / gb
	}
	return 0
}

// Setup 启动控制面后台任务。
func Setup(ctx context.Context) {
	go func() {
		if err := trackUserPlanUsage(ctx); err != nil {
			hlog.Errorf("trackUserPlanUsage failed, err: %v", err)
		}
	}()
}

func reportNetworkTraffic(ctx context.Context, c *app.RequestContext, r *req.ReportNetworkTrafficReq) (*resp.ReportNetworkTrafficResp, error) {
	key := string(c.GetHeader(common.KeyHeader))
	if key == "" {
		return nil, errors.New("header key not found")
	}
	node, err := dal.Node.WithContext(ctx).Where(dal.Node.Key.Eq(key)).First()
	if err != nil {
		return nil, err
	}
	rule, err := dal.Rule.WithContext(ctx).Where(dal.Rule.NodeID.Eq(node.ID), dal.Rule.ListenPort.Eq(r.Port)).First()
	if err != nil {
		return nil, err
	}

	// 计费流量 = 原始流量 × (入口节点倍率 + 中转节点倍率)
	rate := node.Rate
	if *rule.ChainID != 0 {
		chain, err := dal.Chain.WithContext(ctx).Preload(dal.Chain.Node).Where(dal.Chain.ID.Eq(*rule.ChainID)).First()
		if err != nil {
			return nil, err
		}
		rate += chain.Node.Rate
	}
	billed := int64(float32(r.Traffic) * rate)
	hlog.Infof("report traffic, ruleName: %s, rate: %.2f, addtraffic: %d", *rule.RuleName, rate, billed)

	if _, err := dal.Rule.WithContext(ctx).Where(dal.Rule.NodeID.Eq(node.ID), dal.Rule.ListenPort.Eq(r.Port)).
		UpdateColumn(dal.Rule.Traffic, dal.Rule.Traffic.Add(billed)); err != nil {
		return nil, err
	}
	today, _ := time.Parse(time.DateOnly, time.Now().Format(time.DateOnly))
	if err := dal.UserDailyTraffic.WithContext(ctx).Clauses(clause.OnConflict{
		DoUpdates: clause.Assignments(map[string]any{"total_traffic": dal.UserDailyTraffic.TotalTraffic.Add(billed)}),
	}).Create(&entity.UserDailyTraffic{
		Date:         today,
		TotalTraffic: r.Traffic,
		UserID:       *rule.UserID,
	}); err != nil {
		return nil, err
	}
	return &resp.ReportNetworkTrafficResp{}, nil
}

// trackUserPlanUsage 每 30 秒统计每个用户当前套餐周期的用量写入 userPlanUsage；
// 周期已结束或流量超额的用户会被顺延流量重置时间（未到期前）。
func trackUserPlanUsage(ctx context.Context) error {
	resets := make(chan *entity.User, 10)
	go func() {
		for user := range resets {
			next := addPeriod(time.Now(), entity.PlanPeriod(*user.TrafficPlan.Period), 1, 0)
			if !user.ExpirationTime.Add(5 * time.Hour).After(next) {
				hlog.Warnf("user expired! user: %s", *user.Username)
				continue
			}
			if _, err := dal.User.WithContext(ctx).Where(dal.User.ID.Eq(*user.ID)).Update(dal.User.ResetTrafficTime, next); err != nil {
				hlog.Errorf("failed to refresh user reset time, user: %v, err: %v", user, err)
			}
		}
	}()
	go logUserPlanUsage(ctx)

	refresh := func(ctx context.Context) error {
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
			daily, err := dal.UserDailyTraffic.WithContext(ctx).Select(dal.UserDailyTraffic.TotalTraffic).
				Where(
					dal.UserDailyTraffic.UserID.Eq(*user.ID),
					dal.UserDailyTraffic.Date.Gte(from),
					dal.UserDailyTraffic.Date.Lte(to),
				).Find()
			if err != nil {
				return err
			}
			var used int64
			for _, d := range daily {
				used += d.TotalTraffic
			}
			if time.Now().After(to) || used > user.TrafficPlan.TotalTraffic {
				resets <- user
			}
			userPlanUsage.Store(*user.ID, used)
		}
		return nil
	}
	return cron.New(30*time.Second).Do(ctx, refresh)
}

// logUserPlanUsage 每分钟打印一次各用户的流量使用情况。
func logUserPlanUsage(ctx context.Context) {
	for {
		time.Sleep(time.Minute)
		users, err := dal.User.WithContext(ctx).Preload(dal.User.TrafficPlan).Find()
		if err != nil {
			hlog.Errorf("logUserPlanUsage get user from db failed, err: %v", err)
			return
		}
		for _, user := range users {
			var resetTime time.Time
			if user.ResetTrafficTime != nil {
				resetTime = *user.ResetTrafficTime
			}
			hlog.Infof("UserPlanUsage: %8s, Taffic: %10s GB, %v", *user.Username,
				fmt.Sprintf("%d/%d", usedTrafficGB(*user.ID), user.TrafficPlan.TotalTraffic/gb), resetTime)
		}
	}
}
