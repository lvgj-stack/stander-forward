package pkg

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/client"
)

// 网关 / 旧控制面拦截 ReportStats 时 agent 必须退回旧接口，否则计费会卡住（spec 0011）。
func TestStatsUnsupported(t *testing.T) {
	status := func(code int, body string) error {
		return fmt.Errorf("wrapped: %w", &client.StatusError{Code: code, Group: "data", Action: "ReportStats", Body: body})
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"old controller", status(http.StatusInternalServerError, `{"Error":"action not found"}`), true},
		{"gateway forbidden", status(http.StatusForbidden, "<html>403 Forbidden</html>"), true},
		{"proxy not found", status(http.StatusNotFound, "404 page not found"), true},
		{"controller error", status(http.StatusInternalServerError, `{"Error":"Error 1146: table doesn't exist"}`), false},
		{"network", errors.New("dial tcp: connection refused"), false},
	}
	for _, c := range cases {
		if got := statsUnsupported(c.err); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// 错误文本保持旧格式：控制面按响应体匹配 agent 端「服务不存在」
	if got := (&client.StatusError{Addr: "1.2.3.4:18123", Group: "rule", Action: "DeleteRule", Body: "x"}).Error(); got !=
		"status not equal 200 failed, addr: 1.2.3.4:18123, group: rule, action: DeleteRule, response: x" {
		t.Errorf("error text changed: %s", got)
	}
}
