package assistant

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestToolBoundary(t *testing.T) {
	task := Task{Mode: "diagnose", Facts: []Evidence{{Seq: 3, Text: "已暂停"}}}
	for _, s := range []Step{{Action: "resume", Analysis: "恢复", Evidence: []int64{3}}, {Action: "shell", Analysis: "运行", Evidence: []int64{3}}, {Action: "finish", Analysis: "推断", Evidence: []int64{9}}, {Action: "finish", Analysis: "token=abc", Evidence: []int64{3}}} {
		if task.Validate(s) == nil {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"192.0.2.1", "password:123", "https://example.com", "X-Key:abc", "密钥123", "2001:db8::1", "fe80::1", "::1", "2001:0db8:85a3:0000:0000:8a2e:0370:7334"} {
		if Safe(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"采样于 12:30:45，入口节点在线", "截至 2026-12-31T14:00:00+08:00 流量正常", "截至 2026-12-31T14:00:00Z 无流量样本"} {
		if !Safe(s) {
			t.Fatalf("timestamp falsely rejected: %s", s)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"Action\":\"finish\",\"Analysis\":\"推断\",\"Evidence\":[3],\"url\":\"x\"}"}}]}`)
	}))
	defer srv.Close()
	if _, err := (Model{Endpoint: srv.URL, Name: "test"}).Next(context.Background(), task); err == nil {
		t.Fatal("unknown field")
	}
}

func TestRunBudget(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, task := range []Task{{Deadline: now.Unix()}, {Deadline: now.Unix() + 1, Turns: 6}, {Deadline: now.Unix() + 1, Reserved: 15999}} {
		if task.Reserve(now) != ErrBudget {
			t.Fatal(task)
		}
	}
}
