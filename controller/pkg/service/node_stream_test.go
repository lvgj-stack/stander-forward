package service

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func TestParseStreamIDs(t *testing.T) {
	if got := parseStreamIDs("3, 1,,x,-2,0,3,2"); !reflect.DeepEqual(got, []int64{3, 1, 2}) {
		t.Fatalf("parse = %v", got)
	}
	if got := parseStreamIDs(""); got != nil {
		t.Fatalf("empty = %v", got)
	}
	long := "1"
	for i := 2; i <= 150; i++ {
		long += "," + strconv.Itoa(i)
	}
	if got := parseStreamIDs(long); len(got) != streamMaxIDs {
		t.Fatalf("cap: %d ids", len(got))
	}

	// 不可见的节点被忽略；不传时为全部可见节点（排序、上限）
	if got := streamIDs([]int64{5, 9, 1}, []int64{1, 5, 7}); !reflect.DeepEqual(got, []int64{5, 1}) {
		t.Fatalf("intersect = %v", got)
	}
	if got := streamIDs(nil, []int64{7, 1, 5}); !reflect.DeepEqual(got, []int64{1, 5, 7}) {
		t.Fatalf("all visible = %v", got)
	}
	if got := streamIDs([]int64{9}, nil); got != nil {
		t.Fatalf("nothing visible = %v", got)
	}
}

type fakeLive struct {
	mu       sync.Mutex
	latestOf map[int64]fakeLatest
	events   chan agentlink.Event
	ids      []int64
	canceled bool
}

type fakeLatest struct {
	st        *agentlink.Status
	at        time.Time
	connected bool
}

func (f *fakeLive) subscribe(ids []int64) (<-chan agentlink.Event, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = ids
	return f.events, func() { f.mu.Lock(); f.canceled = true; f.mu.Unlock() }
}

func (f *fakeLive) latest(id int64) (*agentlink.Status, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.latestOf[id]
	return l.st, l.at, l.connected
}

func (f *fakeLive) set(id int64, l fakeLatest) {
	f.mu.Lock()
	f.latestOf[id] = l
	f.mu.Unlock()
}

type sinkEvent struct {
	comment string
	vo      resp.NodeStatusVO
}

type chanSink chan sinkEvent

func (c chanSink) Event(_ string, data any) error {
	c <- sinkEvent{vo: data.(resp.NodeStatusVO)}
	return nil
}

func (c chanSink) Comment(text string) error { c <- sinkEvent{comment: text}; return nil }

func next(t *testing.T, c chanSink) sinkEvent {
	t.Helper()
	select {
	case e := <-c:
		return e
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
		return sinkEvent{}
	}
}

func expectVO(t *testing.T, c chanSink, id int64, source, liveErr string) resp.NodeStatusVO {
	t.Helper()
	e := next(t, c)
	if e.comment != "" || e.vo.NodeId != id || e.vo.Source != source || e.vo.LiveError != liveErr {
		t.Fatalf("got %+v, want node %d %s %q", e, id, source, liveErr)
	}
	return e.vo
}

func expectQuiet(t *testing.T, c chanSink) {
	t.Helper()
	select {
	case e := <-c:
		t.Fatalf("unexpected event %+v", e)
	case <-time.After(30 * time.Millisecond):
	}
}

// 实时优先、上报兜底（R6 / R7）：
// 节点 1 有新鲜推送 → live；2 在线未推送 → 等待后收到推送 → live；3 在线一直不推 → 等待超时 → report(no-data)；4 不在线 → report(not-connected)。
func TestNodeStatusStream(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	var nowMu sync.Mutex
	now := t0
	setNow := func(t time.Time) { nowMu.Lock(); now = t; nowMu.Unlock() }
	reportAt := t0.Add(-40 * time.Second)

	live := &fakeLive{events: make(chan agentlink.Event, 8), latestOf: map[int64]fakeLatest{
		1: {st: &agentlink.Status{CPUs: 4, CPUPercent: 12.5, AgentVersion: "v1.3.0"}, at: t0.Add(-2 * time.Second), connected: true},
		2: {connected: true},
		3: {connected: true},
	}}
	reports := 0
	waitC, tickC := make(chan time.Time), make(chan time.Time)
	s := nodeStream{
		live: live,
		reported: func(_ context.Context, ids []int64) (map[int64]resp.NodeStatusVO, error) {
			reports++
			out := map[int64]resp.NodeStatusVO{}
			for _, id := range ids {
				at := reportAt
				out[id] = resp.NodeStatusVO{NodeId: id, Status: "online", Source: sourceReport, LastReportAt: &at, CPUs: 2}
			}
			return out, nil
		},
		now:    func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return now },
		after:  func(d time.Duration) <-chan time.Time { return waitC },
		ticker: func(time.Duration) (<-chan time.Time, func()) { return tickC, func() {} },
	}
	sink := make(chanSink, 16)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.run(ctx, []int64{1, 2, 3, 4}, sink) }()

	vo := expectVO(t, sink, 1, sourceLive, "")
	if vo.Status != "online" || vo.CPUs != 4 || vo.CPUPercent != 12.5 || vo.AgentVersion != "v1.3.0" || vo.LastReportAt == nil || !vo.LastReportAt.Equal(reportAt) {
		t.Fatalf("live vo = %+v", vo)
	}
	vo = expectVO(t, sink, 4, sourceReport, liveNotConnected)
	if vo.CPUs != 2 || vo.LastReportAt == nil {
		t.Fatalf("report vo should carry reported metrics: %+v", vo)
	}
	expectQuiet(t, sink) // 2、3 在等待推送

	live.events <- agentlink.Event{NodeID: 2, Status: &agentlink.Status{CPUs: 8}, At: t0}
	if vo := expectVO(t, sink, 2, sourceLive, ""); vo.CPUs != 8 {
		t.Fatalf("pushed vo = %+v", vo)
	}
	waitC <- t0
	expectVO(t, sink, 3, sourceReport, liveNoData)
	expectQuiet(t, sink)

	// agent 1 断开 → report
	live.set(1, fakeLatest{})
	live.events <- agentlink.Event{NodeID: 1, At: t0}
	expectVO(t, sink, 1, sourceReport, liveNotConnected)

	// 刷新：非 live 的 1、3、4 重推 report（3 仍在线 → no-data），2 的实时状态仍新鲜
	setNow(t0.Add(5 * time.Second))
	tickC <- t0
	expectVO(t, sink, 1, sourceReport, liveNotConnected)
	expectVO(t, sink, 3, sourceReport, liveNoData)
	expectVO(t, sink, 4, sourceReport, liveNotConnected)
	expectQuiet(t, sink)

	// 2 超过 liveStale 没有更新 → 退回 report
	setNow(t0.Add(liveStale + time.Second))
	tickC <- t0
	expectVO(t, sink, 1, sourceReport, liveNotConnected)
	expectVO(t, sink, 2, sourceReport, liveNoData)
	expectVO(t, sink, 3, sourceReport, liveNoData)
	expectVO(t, sink, 4, sourceReport, liveNotConnected)
	if reports != 3 {
		t.Fatalf("reported() called %d times, want 3 (start + 2 refreshes)", reports)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run returned %v", err)
	}
	if !live.canceled || !reflect.DeepEqual(live.ids, []int64{1, 2, 3, 4}) {
		t.Fatalf("subscription not released: %+v", live)
	}
}

// 全部节点都是新鲜的 live 时，刷新只发注释保活；写失败（客户端断开）时结束。
func TestNodeStatusStreamPing(t *testing.T) {
	t0 := time.Now()
	live := &fakeLive{events: make(chan agentlink.Event), latestOf: map[int64]fakeLatest{
		1: {st: &agentlink.Status{}, at: t0, connected: true},
	}}
	tickC := make(chan time.Time)
	s := nodeStream{
		live: live,
		reported: func(context.Context, []int64) (map[int64]resp.NodeStatusVO, error) {
			return map[int64]resp.NodeStatusVO{}, nil
		},
		now:    func() time.Time { return t0 },
		ticker: func(time.Duration) (<-chan time.Time, func()) { return tickC, func() {} },
	}
	sink := make(chanSink, 4)
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), []int64{1}, failAfter{sink: sink, n: 2, writes: new(int)}) }()
	expectVO(t, sink, 1, sourceLive, "")
	tickC <- t0
	if e := next(t, sink); e.comment != "ping" {
		t.Fatalf("want ping, got %+v", e)
	}
	tickC <- t0
	if err := <-done; !errors.Is(err, errClientGone) {
		t.Fatalf("run returned %v, want write error", err)
	}
}

var errClientGone = errors.New("client gone")

// failAfter 前 n 次写成功，之后返回 errClientGone。
type failAfter struct {
	sink   chanSink
	n      int
	writes *int
}

func (f failAfter) fail() bool { *f.writes++; return *f.writes > f.n }

func (f failAfter) Event(name string, data any) error {
	if f.fail() {
		return errClientGone
	}
	return f.sink.Event(name, data)
}

func (f failAfter) Comment(text string) error {
	if f.fail() {
		return errClientGone
	}
	return f.sink.Comment(text)
}
