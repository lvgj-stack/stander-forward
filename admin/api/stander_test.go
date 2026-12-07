package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// fakeController 记录收到的请求，并按 Action 返回固定结果。
func fakeController(t *testing.T) (*httptest.Server, *http.Request, *string) {
	var got http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		bs, _ := io.ReadAll(r.Body)
		body = string(bs)
		switch r.URL.Query().Get("Action") {
		case "ListNodes":
			io.WriteString(w, `{"Result":{"Nodes":[{"id":9007199254740993}],"TotalCount":1}}`)
		case "AddNode":
			io.WriteString(w, `{"Result":{"Key":"abc"}}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"Error":"boom"}`)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("STANDER_URL", srv.URL)
	t.Setenv("STANDER_INTERNAL_TOKEN", "internal-secret")
	return srv, &got, &body
}

func proxy(t *testing.T, path, body string) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("uid", 7); c.Set("roleId", "ADMIN") })
	r.POST("/stander/:group", Stander)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	var out map[string]any
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	if err := d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStanderProxy(t *testing.T) {
	_, got, body := fakeController(t)

	out := proxy(t, "/stander/node?Action=ListNodes", `{"PageNo":1,"nodeType":"inbound"}`)
	data, _ := json.Marshal(out["data"])
	if out["code"] != json.Number("0") || string(data) != `{"pageData":[{"id":9007199254740993}],"total":1}` {
		t.Fatalf("ListNodes: %v", out)
	}
	if got.URL.Path != "/api/v1/node" || got.Header.Get("X-User-Id") != "7" || got.Header.Get("X-Role-Id") != "ADMIN" ||
		got.Header.Get("X-Internal-Token") != "internal-secret" {
		t.Fatalf("forwarded request: %s %v", got.URL, got.Header)
	}
	if *body != `{"PageNo":1,"nodeType":"inbound"}` {
		t.Fatalf("body should be forwarded verbatim, got %s", *body)
	}

	if out := proxy(t, "/stander/node?Action=AddNode", `{}`); out["data"] != "abc" {
		t.Fatalf("AddNode: %v", out)
	}
	if out := proxy(t, "/stander/node?Action=DeleteNode", `{}`); out["message"] != "boom" {
		t.Fatalf("controller error should surface: %v", out)
	}
	// 非 Web 调用方的 action 不对前端开放
	for _, path := range []string{"/stander/node?Action=RegisterNode", "/stander/plan?Action=AssociatePlan", "/stander/nope?Action=X"} {
		if out := proxy(t, path, `{}`); out["code"] == json.Number("0") || !strings.Contains(out["message"].(string), "action not found") {
			t.Fatalf("%s should be rejected: %v", path, out)
		}
	}
}
