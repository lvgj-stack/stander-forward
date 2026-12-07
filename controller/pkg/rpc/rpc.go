// Package rpc 把类型化的 action 实现挂到 Hertz 路由上。
//
// 实现一个 action 只需要写：
//
//	func addNode(ctx context.Context, c *app.RequestContext, r *req.AddNodeReq) (*resp.AddNodeResp, error)
//
// 并在 Handlers 里登记 "node/AddNode": rpc.H(addNode)。请求绑定 / 校验、
// {"Result"} / {"Error"} 响应、按 Action 分发都由本包完成；
// Mount 会对照 spec.Actions 检查「spec 里的每个 action 都有实现、实现都在 spec 里、类型一致」。
package rpc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/route"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
)

// Handler 是一个 action 的实现，用 H 或 Raw 构造。
type Handler interface {
	serve(ctx context.Context, c *app.RequestContext)
	call(ctx context.Context, c *app.RequestContext) (any, error)
	types() (req, resp reflect.Type)
}

// Handlers 以 "group/Action" 为 key。
type Handlers map[string]Handler

// Func 是类型化 action 的函数签名。
type Func[Req, Resp any] func(ctx context.Context, c *app.RequestContext, r *Req) (Resp, error)

// H 包装一个类型化 action：绑定并校验 Req，执行后把结果写成 {"Result": Resp} 或 {"Error": msg}。
func H[Req, Resp any](fn Func[Req, Resp]) Handler { return typed[Req, Resp](fn) }

type typed[Req, Resp any] Func[Req, Resp]

func (h typed[Req, Resp]) serve(ctx context.Context, c *app.RequestContext) {
	res, err := h.call(ctx, c)
	Write(c, res, err)
}

func (h typed[Req, Resp]) call(ctx context.Context, c *app.RequestContext) (any, error) {
	var r Req
	if err := c.BindAndValidate(&r); err != nil {
		return nil, err
	}
	return h(ctx, c, &r)
}

func (typed[Req, Resp]) types() (reflect.Type, reflect.Type) {
	return reflect.TypeFor[Req](), reflect.TypeFor[Resp]()
}

// Raw 用于响应格式不是 {"Result"} 的 action（例如 gost 回调），自行绑定请求并写响应。
// Req / Resp 仅用于和 spec 对照类型。
func Raw[Req, Resp any](fn app.HandlerFunc) Handler { return raw[Req, Resp](fn) }

type raw[Req, Resp any] app.HandlerFunc

func (h raw[Req, Resp]) serve(ctx context.Context, c *app.RequestContext) { h(ctx, c) }

func (raw[Req, Resp]) call(context.Context, *app.RequestContext) (any, error) {
	return nil, ErrNotInvokable
}

func (raw[Req, Resp]) types() (reflect.Type, reflect.Type) {
	return reflect.TypeFor[Req](), reflect.TypeFor[Resp]()
}

// Write 写出统一响应：成功 200 {"Result": data}，失败 500 {"Error": msg}。
func Write(c *app.RequestContext, data any, err error) {
	if err != nil {
		c.JSON(http.StatusInternalServerError, map[string]any{"Error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, map[string]any{"Result": data})
}

// ErrActionNotFound 在 Action 参数不在 spec 中时返回。
var ErrActionNotFound = errors.New("action not found")

// ErrNotInvokable 在对 Raw handler 调用 Invoke 时返回：Raw handler 自行写响应，无法取得返回值。
var ErrNotInvokable = errors.New("rpc: raw handler cannot be invoked in process")

// Invoke 在当前请求上下文中直接执行 h（绑定并校验 c 的请求体 / 查询参数），返回结果而不写响应。
// 用于同一进程内调用 action，例如控制台的 /stander/{group} 与创建用户后绑定套餐。
func Invoke(ctx context.Context, c *app.RequestContext, h Handler) (any, error) {
	return h.call(ctx, c)
}

// Middleware 为单个 action 生成前置中间件（例如按 From 做鉴权），返回 nil 表示不需要。
// 中间件需要拒绝请求时应写响应并 c.Abort()。
type Middleware func(a spec.Action) app.HandlerFunc

// Mount 把 actions（通常是 spec.For(server)）挂到 r 下的 POST /{group}?Action={name}。
func Mount(r *route.RouterGroup, actions []spec.Action, hs Handlers, mw Middleware) error {
	if err := Check(actions, hs); err != nil {
		return err
	}
	groups := map[string]map[string]app.HandlersChain{}
	var order []string
	for _, a := range actions {
		if groups[a.Group] == nil {
			groups[a.Group] = map[string]app.HandlersChain{}
			order = append(order, a.Group)
		}
		h := hs[a.Key()]
		chain := app.HandlersChain{}
		if mw != nil {
			if m := mw(a); m != nil {
				chain = append(chain, m)
			}
		}
		groups[a.Group][a.Name] = append(chain, h.serve)
	}
	for _, g := range order {
		r.POST(g, dispatch(groups[g]))
	}
	return nil
}

func dispatch(actions map[string]app.HandlersChain) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		chain, ok := actions[c.Query("Action")]
		if !ok {
			Write(c, nil, ErrActionNotFound)
			return
		}
		for _, h := range chain {
			if c.IsAborted() {
				return
			}
			h(ctx, c)
		}
	}
}

// Check 校验实现与 actions 一一对应且请求 / 响应类型一致。
func Check(actions []spec.Action, hs Handlers) error {
	var problems []string
	want := map[string]bool{}
	for _, a := range actions {
		want[a.Key()] = true
		h, ok := hs[a.Key()]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: declared in spec but not implemented", a.Key()))
			continue
		}
		reqT, respT := h.types()
		if !sameType(reqT, reflect.TypeOf(a.Req)) {
			problems = append(problems, fmt.Sprintf("%s: request type %v, spec says %T", a.Key(), reqT, a.Req))
		}
		if !sameType(respT, reflect.TypeOf(a.Resp)) {
			problems = append(problems, fmt.Sprintf("%s: response type %v, spec says %T", a.Key(), respT, a.Resp))
		}
	}
	for k := range hs {
		if !want[k] {
			problems = append(problems, fmt.Sprintf("%s: implemented but missing from spec", k))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return errors.New("rpc: handlers do not match spec:\n  " + strings.Join(problems, "\n  "))
}

func sameType(a, b reflect.Type) bool {
	for a.Kind() == reflect.Pointer {
		a = a.Elem()
	}
	for b.Kind() == reflect.Pointer {
		b = b.Elem()
	}
	return a == b
}
