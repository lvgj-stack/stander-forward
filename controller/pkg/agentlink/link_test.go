package agentlink

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/gorilla/websocket"
)

// startServer 起一个真实的 Hertz 服务（默认 netpoll 传输层，与控制面相同）。hub 为 nil 时不注册 WS 路由，模拟旧控制面。
func startServer(t *testing.T, hub *Hub, lookup LookupFunc) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	h := server.New(server.WithHostPorts(addr), server.WithExitWaitTime(10*time.Millisecond))
	PrepareEngine(h.Engine)
	if hub != nil {
		h.GET(Path, Handler(hub, lookup))
	}
	go func() { _ = h.Run() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = h.Shutdown(ctx)
	})
	waitFor(t, 3*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	})
	return addr
}

func waitFor(t *testing.T, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func testHub() *Hub {
	h := NewHub()
	h.interval = 1 // × 客户端 intervalUnit(50ms)
	h.pingPeriod = 50 * time.Millisecond
	h.readTimeout = 500 * time.Millisecond
	return h
}

func testClient(addr, key string, samples *atomic.Int64) *Client {
	u, _ := URL(addr)
	return &Client{
		URL: u, Key: key,
		Sample:             func() Status { return Status{Goroutines: int(samples.Add(1)), AgentVersion: "test"} },
		minBackoff:         20 * time.Millisecond,
		maxBackoff:         100 * time.Millisecond,
		unsupportedBackoff: 100 * time.Millisecond,
		readTimeout:        300 * time.Millisecond, // > hub.pingPeriod：只要有 ping 就不会超时
		intervalUnit:       50 * time.Millisecond,
	}
}

func keyLookup(connects *atomic.Int64) LookupFunc {
	return func(_ context.Context, key string) (int64, bool, error) {
		if key != "k1" {
			return 0, false, nil
		}
		if connects != nil {
			connects.Add(1)
		}
		return 1, true, nil
	}
}

func recvStatus(t *testing.T, sub *Sub) Event {
	t.Helper()
	select {
	case ev := <-sub.C:
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
		return Event{}
	}
}

// 端到端：没人看时不推送；订阅后推送；取消订阅后停止；空闲期间靠 ping 保持连接（R1 / R3 / R5）。
func TestAgentLinkEndToEnd(t *testing.T) {
	hub := testHub()
	var connects, samples atomic.Int64
	addr := startServer(t, hub, keyLookup(&connects))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go testClient(addr, "k1", &samples).Run(ctx)

	waitFor(t, 3*time.Second, func() bool { _, _, ok := hub.Latest(1); return ok })
	time.Sleep(200 * time.Millisecond)
	if n := samples.Load(); n != 0 {
		t.Fatalf("agent pushed %d samples without watchers", n)
	}

	sub := hub.Subscribe([]int64{1})
	for i := 0; i < 3; i++ {
		ev := recvStatus(t, sub)
		if ev.NodeID != 1 || ev.Status == nil || ev.Status.AgentVersion != "test" {
			t.Fatalf("event = %+v", ev)
		}
	}
	sub.Close()
	time.Sleep(150 * time.Millisecond) // 等 watch 0 到达
	n := samples.Load()
	time.Sleep(600 * time.Millisecond) // 远大于推送间隔与 agent 读超时：应既不推送也不重连
	if got := samples.Load(); got != n {
		t.Fatalf("agent kept pushing after unsubscribe: %d -> %d", n, got)
	}
	if c := connects.Load(); c != 1 {
		t.Fatalf("connection was re-established %d times while idle (ping keepalive broken)", c-1)
	}
}

// 控制面关闭连接后 agent 自动重连，重连后已有的订阅立即生效（R1 / R3）。
func TestAgentLinkReconnect(t *testing.T) {
	hub := testHub()
	var connects, samples atomic.Int64
	addr := startServer(t, hub, keyLookup(&connects))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go testClient(addr, "k1", &samples).Run(ctx)

	sub := hub.Subscribe([]int64{1})
	defer sub.Close()
	recvStatus(t, sub)

	hub.mu.Lock()
	hub.nodes[1].sess.closeConn()
	hub.mu.Unlock()

	// 断开事件，然后重连后继续收到推送
	for {
		if ev := recvStatus(t, sub); ev.Status == nil {
			break
		}
	}
	if ev := recvStatus(t, sub); ev.Status == nil {
		t.Fatalf("expected status after reconnect, got %+v", ev)
	}
	if c := connects.Load(); c != 2 {
		t.Fatalf("connects = %d, want 2", c)
	}
}

// key 不存在 / 未带 key 时拒绝升级（403），agent 视为不支持并长间隔重试（R2）。
func TestAgentWSAuth(t *testing.T) {
	addr := startServer(t, testHub(), keyLookup(nil))
	var samples atomic.Int64
	for _, key := range []string{"wrong", ""} {
		c := testClient(addr, key, &samples)
		c.defaults()
		if err := c.session(context.Background()); !errors.Is(err, ErrUnsupported) || !containsStatus(err, http.StatusForbidden) {
			t.Fatalf("key %q: err = %v, want ErrUnsupported (403)", key, err)
		}
	}
}

// 旧控制面没有该路由（404）：agent 视为不支持（R1）。
func TestAgentLinkUnsupported(t *testing.T) {
	addr := startServer(t, nil, nil)
	var samples atomic.Int64
	c := testClient(addr, "k1", &samples)
	c.defaults()
	if err := c.session(context.Background()); !errors.Is(err, ErrUnsupported) || !containsStatus(err, http.StatusNotFound) {
		t.Fatalf("err = %v, want ErrUnsupported (404)", err)
	}
}

// agent 不回 pong（假死）时，控制面在 readTimeout 后断开它（R5）。
func TestHubClosesSilentAgent(t *testing.T) {
	hub := testHub()
	addr := startServer(t, hub, keyLookup(nil))
	u, _ := URL(addr)
	conn, _, err := websocket.DefaultDialer.Dial(u, http.Header{"X-Key": {"k1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetPingHandler(func(string) error { return nil }) // 收到 ping 不回 pong
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	waitFor(t, 3*time.Second, func() bool { _, _, ok := hub.Latest(1); return ok })
	waitFor(t, 3*time.Second, func() bool { _, _, ok := hub.Latest(1); return !ok })
}

func containsStatus(err error, code int) bool {
	return err != nil && strings.Contains(err.Error(), "http "+strconv.Itoa(code))
}
