package agentlink

import (
	"testing"
	"time"
)

func TestURL(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4:8123":             "ws://1.2.3.4:8123/api/v1/agent/ws",
		"[2001:db8::1]:8123":       "ws://[2001:db8::1]:8123/api/v1/agent/ws",
		"http://sf.example.com":    "ws://sf.example.com/api/v1/agent/ws",
		"https://sf.example.com/":  "wss://sf.example.com/api/v1/agent/ws",
		"https://x.example.com/sf": "wss://x.example.com/sf/api/v1/agent/ws",
	}
	for in, want := range cases {
		if got, err := URL(in); err != nil || got != want {
			t.Errorf("URL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := URL("ftp://x"); err == nil {
		t.Error("ftp scheme should be rejected")
	}
}

func TestClampInterval(t *testing.T) {
	for in, want := range map[int]int{-1: 0, 0: 0, 5: 5, 60: 60, 3600: 60} {
		if got := clampInterval(in); got != want {
			t.Errorf("clampInterval(%d) = %d, want %d", in, got, want)
		}
	}
}

func wantOf(t *testing.T, h *Hub, s *session, want int, kicked bool) {
	t.Helper()
	if got := h.wantOf(s); got != want {
		t.Fatalf("want = %d, expected %d", got, want)
	}
	select {
	case <-s.kick:
		if !kicked {
			t.Fatal("unexpected kick")
		}
	default:
		if kicked {
			t.Fatal("expected kick")
		}
	}
}

// 订阅数 0→1 时开始推送，1→0 时停止；agent 在有订阅时才连上也要立即开始（R3）。
func TestHubWatch(t *testing.T) {
	h := NewHub()
	s := h.attach(1, func() {})
	wantOf(t, h, s, 0, false) // 没人看：不推送

	a := h.Subscribe([]int64{1, 2})
	wantOf(t, h, s, DefaultInterval, true)
	b := h.Subscribe([]int64{1})
	wantOf(t, h, s, DefaultInterval, false) // 已在推送，不重复通知

	a.Close()
	wantOf(t, h, s, DefaultInterval, false) // 还有 b
	b.Close()
	b.Close() // 可重复调用
	wantOf(t, h, s, 0, true)

	// 节点 2 先有订阅、agent 后连上
	c := h.Subscribe([]int64{2})
	s2 := h.attach(2, func() {})
	wantOf(t, h, s2, DefaultInterval, true)

	// 推送分发给订阅者，Latest 返回最新状态
	h.onStatus(s2, &Status{CPUs: 8})
	ev := <-c.C
	if ev.NodeID != 2 || ev.Status == nil || ev.Status.CPUs != 8 {
		t.Fatalf("event = %+v", ev)
	}
	if st, _, ok := h.Latest(2); !ok || st == nil || st.CPUs != 8 {
		t.Fatalf("latest = %+v, %v", st, ok)
	}

	// 断开：订阅者收到 Status == nil，Latest 不再在线
	h.detach(s2)
	if ev := <-c.C; ev.NodeID != 2 || ev.Status != nil {
		t.Fatalf("disconnect event = %+v", ev)
	}
	if st, _, ok := h.Latest(2); ok || st != nil {
		t.Fatalf("latest after detach = %+v, %v", st, ok)
	}
	c.Close()
	h.detach(s)
	if len(h.nodes) != 0 {
		t.Fatalf("nodes not cleaned: %v", h.nodes)
	}
}

// 同一节点的新连接替换旧连接：旧连接被关闭，之后旧连接的推送 / 断开都不影响新连接（R2）。
func TestHubReplace(t *testing.T) {
	h := NewHub()
	sub := h.Subscribe([]int64{7})
	defer sub.Close()

	oldClosed := false
	old := h.attach(7, func() { oldClosed = true })
	cur := h.attach(7, func() {})
	if !oldClosed {
		t.Fatal("old connection not closed")
	}
	wantOf(t, h, cur, DefaultInterval, true)

	h.onStatus(old, &Status{CPUs: 1}) // 旧连接残留的推送被忽略
	h.detach(old)                     // 旧连接退出不影响新连接
	select {
	case ev := <-sub.C:
		t.Fatalf("unexpected event from old connection: %+v", ev)
	default:
	}
	if _, _, ok := h.Latest(7); !ok {
		t.Fatal("new connection should still be online")
	}
	h.onStatus(cur, &Status{CPUs: 2})
	if ev := <-sub.C; ev.Status == nil || ev.Status.CPUs != 2 {
		t.Fatalf("event = %+v", ev)
	}
}

// 订阅者缓冲满时丢弃事件而不是阻塞 agent 连接。
func TestHubSlowSubscriber(t *testing.T) {
	h := NewHub()
	sub := h.Subscribe([]int64{1})
	defer sub.Close()
	s := h.attach(1, func() {})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 200; i++ {
			h.onStatus(s, &Status{Goroutines: i})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("onStatus blocked on a slow subscriber")
	}
	if n := len(sub.C); n != cap(sub.c) {
		t.Fatalf("buffered %d events, want %d", n, cap(sub.c))
	}
}
