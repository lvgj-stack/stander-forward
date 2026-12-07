package service

import (
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func TestBuildStatsWrites(t *testing.T) {
	hour := time.Date(2026, 12, 7, 18, 0, 0, 0, time.Local)
	rules := map[int32]ruleInfo{
		8000: {ID: 1, NodeID: 9, UserID: 3, Rate: rateOf(1)},
		8001: {ID: 2, NodeID: 9, UserID: 3, Rate: rateOf(1.5, 0.5)}, // 入口 1.5 + 中转 0.5
		8002: {ID: 3, NodeID: 9, UserID: 0, Rate: rateOf(1.1)},      // 无归属用户
		8003: {ID: 4, NodeID: 9, UserID: 4, Rate: rateOf(1)},        // 本批次空闲
	}
	ports := []req.RulePortStats{
		{Port: 8000, TCPUp: 100, TCPDown: 300, UDPUp: 10, UDPDown: 30, Conns: 2, DialOK: 2, DialMillis: 40, ActiveConns: 1, UDPSessions: 1},
		{Port: 8001, TCPUp: 1000, TCPDown: 0},
		{Port: 8002, TCPDown: 1 << 30},
		{Port: 9999, TCPUp: 5}, // 没有规则：丢弃
	}
	w := buildStatsWrites(ports, rules, hour, 60, false)

	// 计费 = round(原始 × 倍率)，规则 / 用户日 / 小时三处一致（R1）；UDP 计入（R5）
	wantRule := map[int64]int64{1: 440, 2: 2000, 3: 1181116006}
	if len(w.RuleTraffic) != len(wantRule) {
		t.Fatalf("rule traffic = %v", w.RuleTraffic)
	}
	for id, v := range wantRule {
		if w.RuleTraffic[id] != v {
			t.Fatalf("rule %d billed = %d, want %d", id, w.RuleTraffic[id], v)
		}
	}
	if w.UserDaily[3] != 2440 || len(w.UserDaily) != 1 {
		t.Fatalf("user daily = %v", w.UserDaily)
	}
	if len(w.Hourly) != 3 {
		t.Fatalf("hourly rows = %d, want 3 (unknown port dropped)", len(w.Hourly))
	}
	h := w.Hourly[0]
	if h.RuleID != 1 || h.Up != 110 || h.Down != 330 || h.Raw != 440 || h.Billed != 440 || h.Conns != 2 ||
		h.DialOK != 2 || h.DialMillis != 40 || h.PeakConns != 1 || !h.Hour.Equal(hour) || h.UserID != 3 || h.NodeID != 9 {
		t.Fatalf("hourly row = %+v", h)
	}
	// 实时状态：出现的规则带速率，空闲规则清零（共 4 条）
	if len(w.Status) != 4 {
		t.Fatalf("status rows = %+v", w.Status)
	}
	if s := w.Status[0]; s.RuleID != 1 || s.UpRate != 110/60 || s.DownRate != 330/60 || s.ActiveConns != 1 || s.UDPSessions != 1 {
		t.Fatalf("status = %+v", s)
	}
	if s := w.Status[3]; s.RuleID != 4 || s.ActiveConns != 0 || s.UpRate != 0 {
		t.Fatalf("idle status = %+v", s)
	}
	if w.ActiveConns != 1 || w.UDPSessions != 1 {
		t.Fatalf("node gauges = %d/%d", w.ActiveConns, w.UDPSessions)
	}

	// 旧接口：只有合计，不拆上下行、不更新实时状态（R8）
	lw := buildStatsWrites([]req.RulePortStats{{Port: 8001, TCPUp: 1000}}, rules, hour, 0, true)
	if lw.RuleTraffic[2] != 2000 || lw.UserDaily[3] != 2000 || len(lw.Status) != 0 {
		t.Fatalf("legacy writes = %+v", lw)
	}
	if r := lw.Hourly[0]; r.Raw != 1000 || r.Billed != 2000 || r.Up != 0 || r.Down != 0 {
		t.Fatalf("legacy hourly = %+v", r)
	}
}

func TestRateOf(t *testing.T) {
	// float32(1.1) 直接转 float64 是 1.100000023841858，按四位小数取整后计费不会多出零头
	if got := billedOf(1<<40, rateOf(1.1)); got != 1209462790554 {
		t.Fatalf("billed = %d", got)
	}
	if got := rateOf(0.3, 0.7); got != 1 {
		t.Fatalf("rate = %v", got)
	}
}

func TestNodeRates(t *testing.T) {
	at := time.Unix(1000, 0)
	now := at.Add(60 * time.Second)
	if rx, tx := nodeRates(1000, 2000, &at, 61000, 8000, now); rx != 1000 || tx != 100 {
		t.Fatalf("rates = %d/%d", rx, tx)
	}
	if rx, tx := nodeRates(1000, 2000, nil, 61000, 8000, now); rx != 0 || tx != 0 {
		t.Fatal("first report must be 0")
	}
	if rx, _ := nodeRates(1000, 2000, &at, 10, 8000, now); rx != 0 { // 节点重启，计数变小
		t.Fatalf("counter reset rate = %d", rx)
	}
	if rx, _ := nodeRates(1000, 2000, &at, 61000, 8000, at.Add(time.Hour)); rx != 0 { // 间隔太久
		t.Fatalf("stale rate = %d", rx)
	}
}

func TestNodeOnline(t *testing.T) {
	now := time.Now()
	recent, old := now.Add(-time.Minute), now.Add(-4*time.Minute)
	for _, c := range []struct {
		at   *time.Time
		want string
	}{{nil, "unknown"}, {&recent, "online"}, {&old, "offline"}} {
		if got := nodeStatusOf(c.at, now); got != c.want {
			t.Fatalf("status(%v) = %s, want %s", c.at, got, c.want)
		}
	}
	if reportAgeOf(-5) != 0 || reportAgeOf(120) != 2*time.Minute || reportAgeOf(1<<40) != maxReportAge {
		t.Fatal("reportAgeOf")
	}
}

func TestFillSeries(t *testing.T) {
	from := time.Date(2026, 12, 7, 10, 0, 0, 0, time.Local)
	rows := []resp.TrafficPoint{
		{Time: from.Add(time.Hour), Raw: 5},
		{Time: from.Add(3 * time.Hour), Raw: 7},
		{Time: from.Add(10 * time.Hour), Raw: 9}, // 超出范围
	}
	got := fillSeries(rows, from, 4)
	if len(got) != 4 {
		t.Fatalf("len = %d", len(got))
	}
	for i, want := range []int64{0, 5, 0, 7} {
		if got[i].Raw != want || !got[i].Time.Equal(from.Add(time.Duration(i)*time.Hour)) {
			t.Fatalf("point %d = %+v", i, got[i])
		}
	}
	if hoursOf(0) != 24 || hoursOf(10000) != 744 || hoursOf(6) != 6 {
		t.Fatal("hoursOf")
	}
	if avgDialMs(3, 100) != 33.3 || avgDialMs(0, 100) != 0 {
		t.Fatal("avgDialMs")
	}
}

func TestPlaceholders(t *testing.T) {
	if got := placeholders(2, 3); got != "(?, ?, ?), (?, ?, ?)" {
		t.Fatalf("placeholders = %q", got)
	}
}
