package sysinfo

import (
	"testing"
	"time"
)

// 假时钟 + 假采集：每次 collect 网卡累计字节按 rx += 1000、tx += 500 增长。
func TestLiveSample(t *testing.T) {
	now := time.Unix(1000, 0)
	var rx, tx int64
	calls, slept := 0, time.Duration(0)
	l := &Live{
		collect: func() Stats {
			calls++
			rx, tx = rx+1000, tx+500
			return Stats{CPUs: 4, NetRx: rx, NetTx: tx}
		},
		now:   func() time.Time { return now },
		sleep: func(d time.Duration) { slept += d; now = now.Add(d) },
	}

	// 首次：先采一次，等 1 秒再采，速率按这 1 秒计算
	s := l.Sample()
	if calls != 2 || slept != time.Second || s.RxRate != 1000 || s.TxRate != 500 || s.CPUs != 4 {
		t.Fatalf("first sample: calls=%d slept=%v %+v", calls, slept, s)
	}

	// 1 秒内重复调用返回缓存，不再采集
	now = now.Add(500 * time.Millisecond)
	if s2 := l.Sample(); calls != 2 || s2 != s {
		t.Fatalf("cached sample: calls=%d %+v", calls, s2)
	}

	// 5 秒后：以上次采样为起点，窗口 5.5 秒，不再等待
	now = now.Add(5 * time.Second)
	s = l.Sample()
	if calls != 3 || slept != time.Second || s.RxRate != 181 { // 1000 / 5.5
		t.Fatalf("windowed sample: calls=%d slept=%v %+v", calls, slept, s)
	}

	// 超过 30 秒没人看：重新以 1 秒为窗口
	now = now.Add(time.Minute)
	s = l.Sample()
	if calls != 5 || slept != 2*time.Second || s.RxRate != 1000 {
		t.Fatalf("stale sample: calls=%d slept=%v %+v", calls, slept, s)
	}
}

func TestRateOf(t *testing.T) {
	cases := []struct {
		prev, cur int64
		dt        time.Duration
		want      int64
	}{
		{100, 1100, time.Second, 1000},
		{100, 1100, 2 * time.Second, 500},
		{1100, 100, time.Second, 0}, // 回绕
		{100, 1100, 0, 0},
	}
	for _, c := range cases {
		if got := rateOf(c.prev, c.cur, c.dt); got != c.want {
			t.Errorf("rateOf(%d, %d, %v) = %d, want %d", c.prev, c.cur, c.dt, got, c.want)
		}
	}
}
