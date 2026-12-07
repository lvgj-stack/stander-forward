package gost

import (
	"context"
	"testing"

	"github.com/go-gost/core/observer"
	xstats "github.com/go-gost/x/observer/stats"
)

func TestObserverDelta(t *testing.T) {
	st := &testStats{}
	o := newTrafficObserver(func(int32) PortStats { return st })
	ev := func(svc string, total, cur, in, out, errs uint64) observer.Event {
		return xstats.StatsEvent{Service: svc, TotalConns: total, CurrentConns: cur, InputBytes: in, OutputBytes: out, TotalErrs: errs}
	}
	_ = o.Observe(context.Background(), []observer.Event{
		ev("tcp-8000", 3, 2, 100, 200, 1),
		ev("tcp-8000", 5, 1, 10, 20, 1), // 累计值求差：新建 2、失败 0
		ev("udp-8000", 4, 3, 7, 8, 0),
		ev("relay-9000", 9, 9, 999, 999, 9), // 中转链路服务不计
	})
	got := st.get()
	want := statVals{tcpUp: 110, tcpDown: 220, udpUp: 7, udpDown: 8, conns: 5, fails: 1, active: 1, sessions: 3}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// 服务删除后重建：累计值从 0 开始
	o.forget("tcp-8000")
	_ = o.Observe(context.Background(), []observer.Event{ev("tcp-8000", 2, 2, 0, 0, 0)})
	if got := st.get(); got.conns != 7 {
		t.Fatalf("conns after recreate = %d, want 7", got.conns)
	}
}
