package console

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/sse"
)

// startConsole 起一个真实的 Hertz 服务（流式响应需要真实连接）。
func startConsole(t *testing.T, streams map[string]StreamFunc) (string, *Console) {
	t.Helper()
	s, err := New(Options{SigningKey: testKey, Handlers: fakeHandlers, Streams: streams})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	h := server.New(server.WithHostPorts(addr), server.WithExitWaitTime(10*time.Millisecond))
	s.Register(&h.RouterGroup)
	go func() { _ = h.Run() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = h.Shutdown(ctx)
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "http://" + addr, s
}

func get(t *testing.T, url, tok string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

// 未登录 / 未知流返回普通 JSON；已登录时按 event-stream 逐条写出，身份与 /stander 相同；流返回错误时补一条 error 事件（R9）。
func TestStreamRoute(t *testing.T) {
	gate := make(chan struct{})
	base, s := startConsole(t, map[string]StreamFunc{
		"echo": func(ctx context.Context, c *app.RequestContext, w *sse.Writer) error {
			if err := w.Event("who", map[string]any{"uid": c.GetInt32(common.HeaderUserKey), "role": c.GetString(common.HeaderRoleKey), "ids": c.Query("ids")}); err != nil {
				return err
			}
			<-gate // 第一条事件应在流结束前就到达客户端（不被缓冲）
			return nil
		},
		"boom": func(context.Context, *app.RequestContext, *sse.Writer) error { return errors.New("db down") },
	})
	tok := token(t, s, 7, "USER", "USER")

	res, body := get(t, base+"/stream/echo", "")
	if ct := res.Header.Get("Content-Type"); strings.Contains(ct, "event-stream") || !strings.Contains(body, `"code":401`) {
		t.Fatalf("no token: %s %q", ct, body)
	}
	_, body = get(t, base+"/stream/nope", tok)
	if !strings.Contains(body, "stream not found") {
		t.Fatalf("unknown stream: %q", body)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/stream/echo?ids=1,2", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: %v", res.Header)
	}
	got := readUntil(t, res.Body, "\n\nevent: who\ndata: ")
	line := readUntil(t, res.Body, "\n\n")
	var who struct {
		UID  int32
		Role string
		IDs  string
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &who); err != nil || who.UID != 7 || who.Role != "USER" || who.IDs != "1,2" {
		t.Fatalf("who = %+v (%v), prefix %q, line %q", who, err, got, line)
	}
	close(gate)
	if rest, _ := io.ReadAll(res.Body); len(rest) != 0 {
		t.Fatalf("unexpected tail %q", rest)
	}

	_, body = get(t, base+"/stream/boom", tok)
	if !strings.Contains(body, "event: error\ndata: {\"message\":\"db down\"}") {
		t.Fatalf("boom: %q", body)
	}
}

// readUntil 读到 sep 为止（含），返回读到的内容；3 秒内读不到即失败。
func readUntil(t *testing.T, r io.Reader, sep string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		var sb strings.Builder
		b := make([]byte, 1)
		for !strings.HasSuffix(sb.String(), sep) {
			if _, err := r.Read(b); err != nil {
				break
			}
			sb.WriteByte(b[0])
		}
		done <- sb.String()
	}()
	select {
	case s := <-done:
		if !strings.HasSuffix(s, sep) {
			t.Fatalf("stream ended before %q: %q", sep, s)
		}
		return s
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for %q", sep)
		return ""
	}
}

// 客户端断开后，流的下一次写入应失败并结束（netpoll 下靠写失败发现断开，服务端据此释放订阅，R9）。
func TestStreamClientGone(t *testing.T) {
	ended := make(chan error, 1)
	base, s := startConsole(t, map[string]StreamFunc{
		"tick": func(ctx context.Context, _ *app.RequestContext, w *sse.Writer) error {
			for {
				if err := w.Comment("ping"); err != nil {
					ended <- err
					return err
				}
				select {
				case <-ctx.Done():
					ended <- ctx.Err()
					return nil
				case <-time.After(50 * time.Millisecond):
				}
			}
		},
	})
	req, _ := http.NewRequest(http.MethodGet, base+"/stream/tick", nil)
	req.Header.Set("Authorization", "Bearer "+token(t, s, 1, "USER", "USER"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readUntil(t, res.Body, ": ping\n\n")
	_ = res.Body.Close() // 断开
	select {
	case err := <-ended:
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stream ended with %v, want write error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream kept running after client disconnected")
	}
}
