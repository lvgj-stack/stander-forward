package service

import (
	"context"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// Setup 启动控制面后台任务。任务中的单次失败只记录日志，下个周期继续（spec 0011）。
func Setup(ctx context.Context) {
	if planUsageReady.Load() {
		go func() {
			// 回填要在第一次顺延之前：停在过去的重置时间由回填按每日流量顺延，而不是直接清零（spec 0013）
			if planUsageBackfill {
				if err := backfillPlanUsage(ctx); err != nil {
					hlog.Errorf("backfill plan usage failed: %v", err)
				}
			}
			if err := rollPlanPeriods(ctx); err != nil {
				hlog.Errorf("roll plan periods failed: %v", err)
			}
			every(ctx, time.Minute, "roll plan periods", rollPlanPeriods)
		}()
	}
	setupNodeTraffic(ctx)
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
