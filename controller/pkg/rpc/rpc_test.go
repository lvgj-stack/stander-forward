package rpc

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/config"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
)

type echoReq struct {
	Name string `json:"Name,required"`
}
type echoResp struct{ Hello string }

var actions = []spec.Action{
	{Group: "demo", Name: "Echo", From: spec.Web, Req: echoReq{}, Resp: echoResp{}},
	{Group: "demo", Name: "Fail", From: spec.Web, Req: echoReq{}, Resp: echoResp{}},
	{Group: "demo", Name: "Guarded", From: spec.Controller, Req: echoReq{}, Resp: echoResp{}},
}

func echo(_ context.Context, _ *app.RequestContext, r *echoReq) (*echoResp, error) {
	return &echoResp{Hello: r.Name}, nil
}

func fail(context.Context, *app.RequestContext, *echoReq) (*echoResp, error) {
	return nil, errors.New("boom")
}

func newEngine(t *testing.T) *route.Engine {
	t.Helper()
	e := route.NewEngine(config.NewOptions(nil))
	hs := Handlers{"demo/Echo": H(echo), "demo/Fail": H(fail), "demo/Guarded": H(echo)}
	guard := func(a spec.Action) app.HandlerFunc {
		if a.From != spec.Controller {
			return nil
		}
		return func(_ context.Context, c *app.RequestContext) {
			if string(c.GetHeader("X-Key")) != "secret" {
				c.JSON(http.StatusForbidden, map[string]any{"Error": "request forbidden"})
				c.Abort()
			}
		}
	}
	if err := Mount(e.Group("/api/v1"), actions, hs, guard); err != nil {
		t.Fatal(err)
	}
	return e
}

func call(e *route.Engine, action, body string, headers ...ut.Header) (int, string) {
	headers = append(headers, ut.Header{Key: "Content-Type", Value: "application/json"})
	w := ut.PerformRequest(e, http.MethodPost, "/api/v1/demo?Action="+action, &ut.Body{Body: strings.NewReader(body), Len: len(body)}, headers...)
	res := w.Result()
	return res.StatusCode(), string(res.Body())
}

func TestDispatch(t *testing.T) {
	e := newEngine(t)
	cases := []struct {
		action, body string
		headers      []ut.Header
		code         int
		want         string
	}{
		{"Echo", `{"Name":"stander"}`, nil, 200, `{"Result":{"Hello":"stander"}}`},
		{"Echo", `{}`, nil, 500, `"Error"`},
		{"Fail", `{"Name":"x"}`, nil, 500, `{"Error":"boom"}`},
		{"Nope", `{}`, nil, 500, `{"Error":"action not found"}`},
		{"Guarded", `{"Name":"x"}`, nil, 403, `{"Error":"request forbidden"}`},
		{"Guarded", `{"Name":"x"}`, []ut.Header{{Key: "X-Key", Value: "secret"}}, 200, `{"Result":{"Hello":"x"}}`},
	}
	for _, c := range cases {
		code, body := call(e, c.action, c.body, c.headers...)
		if code != c.code || !strings.Contains(body, c.want) {
			t.Errorf("%s %s: got %d %s, want %d containing %s", c.action, c.body, code, body, c.code, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	type other struct{}
	wrongResp := func(context.Context, *app.RequestContext, *echoReq) (*other, error) { return nil, nil }
	err := Check(actions, Handlers{
		"demo/Echo":  H(wrongResp),
		"demo/Extra": H(echo),
	})
	if err == nil {
		t.Fatal("expected mismatch error")
	}
	for _, want := range []string{"demo/Echo: response type", "demo/Fail: declared in spec but not implemented", "demo/Extra: implemented but missing from spec"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestInvoke(t *testing.T) {
	ctx := func(body string) *app.RequestContext {
		return ut.CreateUtRequestContext(http.MethodPost, "/stander/demo?Action=Echo",
			&ut.Body{Body: strings.NewReader(body), Len: len(body)}, ut.Header{Key: "Content-Type", Value: "application/json"})
	}
	c := ctx(`{"Name":"x"}`)
	res, err := Invoke(context.Background(), c, H(echo))
	if err != nil || res.(*echoResp).Hello != "x" {
		t.Fatalf("Invoke: %v %v", res, err)
	}
	if len(c.Response.Body()) != 0 {
		t.Fatalf("Invoke should not write a response, got %s", c.Response.Body())
	}

	if _, err := Invoke(context.Background(), ctx(`{}`), H(echo)); err == nil {
		t.Fatal("missing required field should fail validation")
	}
	if _, err := Invoke(context.Background(), ctx(`{"Name":"x"}`), H(fail)); err == nil || err.Error() != "boom" {
		t.Fatalf("handler error should be returned, got %v", err)
	}
	if _, err := Invoke(context.Background(), ctx(`{}`), Raw[echoReq, echoResp](func(context.Context, *app.RequestContext) {})); !errors.Is(err, ErrNotInvokable) {
		t.Fatalf("raw handler: %v", err)
	}
}
