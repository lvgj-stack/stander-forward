package sysinfo

import (
	"sync"
	"time"
)

const (
	// liveMinWindow 是实时指标的最短采样窗口；该时间内的重复调用直接返回缓存。
	liveMinWindow = time.Second
	// liveMaxWindow 之前的采样太旧（没人在看），重新以 liveMinWindow 为窗口采样。
	liveMaxWindow = 30 * time.Second
)

// LiveStats 是一次实时采样：CPUPercent 与 RxRate / TxRate 是最近一个采样窗口的平均。
type LiveStats struct {
	Stats
	RxRate, TxRate int64 // B/s
}

// Live 为控制台实时展示采样（spec 0016），与上报用的 Collector 相互独立，不影响上报的统计窗口。并发安全。
type Live struct {
	mu       sync.Mutex
	collect  func() Stats // 默认 c.Collect（CPU 使用率相对上一次 collect 计算）
	now      func() time.Time
	sleep    func(time.Duration)
	c        Collector
	last     Stats
	lastAt   time.Time
	cached   LiveStats
	cachedAt time.Time
}

// Sample 返回当前实时指标。上次采样不超过 30 秒时以它为窗口起点；否则先采一次、等 1 秒再采（首次调用约耗时 1 秒）。
func (l *Live) Sample() LiveStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.collect == nil {
		l.collect = l.c.Collect
	}
	if l.now == nil {
		l.now = time.Now
	}
	if l.sleep == nil {
		l.sleep = time.Sleep
	}

	now := l.now()
	if !l.cachedAt.IsZero() && now.Sub(l.cachedAt) < liveMinWindow {
		return l.cached
	}
	if l.lastAt.IsZero() || now.Sub(l.lastAt) > liveMaxWindow {
		l.last, l.lastAt = l.collect(), now
		l.sleep(liveMinWindow)
		now = l.now()
	}
	cur := l.collect()
	dt := now.Sub(l.lastAt)
	out := LiveStats{Stats: cur, RxRate: rateOf(l.last.NetRx, cur.NetRx, dt), TxRate: rateOf(l.last.NetTx, cur.NetTx, dt)}
	l.last, l.lastAt = cur, now
	l.cached, l.cachedAt = out, now
	return out
}

// rateOf 由两次累计值计算每秒速率；计数回绕（网卡重置）或时间差不足时返回 0。
func rateOf(prev, cur int64, dt time.Duration) int64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return int64(float64(cur-prev) / dt.Seconds())
}
