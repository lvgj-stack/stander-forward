// Package spec 是 stander 所有 RPC action 的唯一清单（API 契约）。
//
// 一个 action = POST /api/v1/{Group}?Action={Name}，body 为 Req 的 JSON，
// 成功返回 200 {"Result": Resp}，失败返回 500 {"Error": "..."}。
//
// 由这份清单派生：
//   - controller / agent 的路由与「每个 action 都有实现」的校验（pkg/rpc.Mount）
//   - admin 的 /stander/{group} 代理：只放行 From == Web 的 action，并按 View 整形返回值
//   - docs/api.md 与 web/src/api/actions.gen.ts（make gen；测试会校验生成物是否最新）
//
// 新增 / 修改接口时先改这里，再补实现，见 .claude/skills/add-action。
package spec

import (
	"encoding/json"
	"fmt"
)

//go:generate go run ../../../cmd/apidoc -o ../../../../docs/api.md -ts ../../../../web/src/api/actions.gen.ts

// Caller 表示谁调用这个 action，它同时决定了实现方（Server）与鉴权方式。
type Caller string

const (
	// Web 前端经 admin 的 /stander/{group} 代理调用；admin 透传登录用户（X-User-Id / X-Role-Id）并携带内部令牌。
	Web Caller = "web"
	// Internal 集群内部直接调用（admin 后端或运维），需要内部令牌，不对前端暴露。
	Internal Caller = "internal"
	// Agent 转发节点调用控制面，用 X-Key（节点 key）标识自己，免内部令牌（api.agentActions 由此推导）。
	Agent Caller = "agent"
	// Controller 控制面调用 agent 下发配置，携带节点 key，agent 校验 X-Key。
	Controller Caller = "controller"
	// Gost agent 本机的 gost 进程回调（流量观测），无鉴权。
	Gost Caller = "gost"
)

// Server 是 action 的实现方。
type Server string

const (
	OnController Server = "controller"
	OnAgent      Server = "agent"
)

// Action 描述一个 RPC 接口。
type Action struct {
	Group string
	Name  string
	From  Caller
	Doc   string
	Req   any // 请求体类型的零值，例如 req.AddNodeReq{}
	Resp  any // Result 类型的零值，例如 resp.AddNodeResp{}
	View  View
}

// Server 由调用方推导：控制面和 gost 调用的落在 agent 上，其余都由控制面实现。
func (a Action) Server() Server {
	if a.From == Controller || a.From == Gost {
		return OnAgent
	}
	return OnController
}

// Key 是 action 在单个 Server 内的唯一标识。
func (a Action) Key() string { return a.Group + "/" + a.Name }

// For 返回某个实现方的全部 action。
func For(s Server) []Action {
	var out []Action
	for _, a := range Actions {
		if a.Server() == s {
			out = append(out, a)
		}
	}
	return out
}

// Lookup 查找某个实现方上的 action。
func Lookup(s Server, group, name string) (Action, bool) {
	for _, a := range Actions {
		if a.Server() == s && a.Group == group && a.Name == name {
			return a, true
		}
	}
	return Action{}, false
}

// ViewKind 决定 admin 如何把控制面的 Result 整形后交给前端（仅 From == Web 时有意义）。
type ViewKind int

const (
	// Raw 原样返回 Result。
	Raw ViewKind = iota
	// PageOf 转成前端分页格式 {"pageData": Result[List], "total": Result[Total]}。
	PageOf
	// FieldOf 只返回 Result[Field]。
	FieldOf
	// Nothing 返回 null。
	Nothing
)

// View 的零值即 Raw。
type View struct {
	Kind  ViewKind
	List  string // PageOf：列表字段
	Total string // PageOf：总数字段，为空时 total 恒为 0
	Field string // FieldOf：字段名
}

func Page(list, total string) View { return View{Kind: PageOf, List: list, Total: total} }
func Field(name string) View       { return View{Kind: FieldOf, Field: name} }
func Empty() View                  { return View{Kind: Nothing} }

// Apply 把控制面返回的 Result（原始 JSON）整形成前端需要的结构，数字等值原样保留。
func (v View) Apply(result json.RawMessage) (any, error) {
	switch v.Kind {
	case Raw:
		if len(result) == 0 {
			return nil, nil
		}
		return result, nil
	case Nothing:
		return nil, nil
	}
	var m map[string]json.RawMessage
	if len(result) > 0 {
		if err := json.Unmarshal(result, &m); err != nil {
			return nil, fmt.Errorf("view: result is not an object: %w", err)
		}
	}
	switch v.Kind {
	case PageOf:
		total := json.RawMessage("0")
		if t, ok := m[v.Total]; ok && v.Total != "" {
			total = t
		}
		return map[string]json.RawMessage{"pageData": orNull(m[v.List]), "total": total}, nil
	case FieldOf:
		return orNull(m[v.Field]), nil
	}
	return nil, fmt.Errorf("view: unknown kind %d", v.Kind)
}

func (v View) String() string {
	switch v.Kind {
	case PageOf:
		total := "0"
		if v.Total != "" {
			total = "Result." + v.Total
		}
		return fmt.Sprintf("`{pageData: Result.%s, total: %s}`", v.List, total)
	case FieldOf:
		return "`Result." + v.Field + "`"
	case Nothing:
		return "`null`"
	}
	return "`Result`"
}

func orNull(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage("null")
	}
	return m
}
