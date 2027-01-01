# controller — 控制面与 agent

同一个二进制两种角色：不带 `-a` 启动为**控制面**（读 `etc/stander.yaml`，连 MySQL；同一端口还提供前端用的控制台接口，需要环境变量 `JWT_SIGNING_KEY`）；带 `-a <controller> -k <node key>` 启动为 **agent**（向控制面 `RegisterNode`，在本机起转发）。

## 目录

| 路径 | 职责 |
| --- | --- |
| `pkg/api/spec/` | **接口清单**（`actions.go`）+ 文档 / TS 生成（`doc.go`）。改接口从这里开始 |
| `pkg/rpc/` | 类型化 handler（`rpc.H`）、按 `?Action=` 分发、spec ⇔ 实现校验（`rpc.Mount` / `rpc.Check`） |
| `pkg/api/route.go`、`auth.go` | 把 spec 挂到控制面 / agent 的 Hertz 上（`/api/v1` 内部令牌、身份注入、agent 的 `X-Key` 校验），并挂载控制台 |
| `pkg/console/` | 控制台（前端）接口：登录（Turnstile 或图片验证码，spec 0032）/ JWT、用户 / 角色、`POST /stander/{group}`（只放行 `From: Web`，经 `rpc.Invoke` 进程内执行并按 `View` 整形），响应 `{code, message, data}`。原 naive-admin-go，见 spec 0003 |
| `pkg/service/` | action 实现。`handlers.go` 是实现表；`agent.go` 是 agent 侧实现；其余按资源分文件 |
| `pkg/service/req`、`resp` | 请求 / 响应结构体（也是文档引用的类型） |
| `pkg/model/` | gorm gen 生成的 `entity`（表结构）与 `dal`（类型安全查询），**勿手改**，用 `make dal` 生成 |
| `pkg/client/` | 调用另一端 action：`client.Call[T](addr, group, action, key, req)` |
| `pkg/agentlink/` | agent ⇄ 控制面常驻 WebSocket（`GET /api/v1/agent/ws`，X-Key 鉴权）：控制面 `Hub` 管理连接 / 订阅 / 最新状态，agent `Client` 断线重连、按 `watch` 推送实时状态。见 spec 0016 |
| `pkg/sse/` | 控制台 SSE 写出（`console` 的 `GET /stream/{name}`，流实现在 `service.ConsoleStreams()`） |
| `pkg/manager/`、`pkg/forward/`、`pkg/gost/` | 数据面（agent 侧）：`manager` 按端口管理规则 / 中转链；`forward` 是原生转发（TCP/UDP、relay 隧道，与 gost relay 协议互通）；`gost` 是 `--enable-gost` 时的内置 gost |
| `cmd/apidoc/` | 生成 `docs/api.md` 与 `web/src/api/actions.gen.ts`（`make gen`） |

## 写一个 action

```go
// pkg/service/node.go
func editNode(ctx context.Context, c *app.RequestContext, r *req.EditNodeReq) (*resp.EditNodeResp, error) {
	if err := checkUserNodePermission(ctx, c, r.ID); err != nil {
		return nil, err
	}
	...
	return &resp.EditNodeResp{}, nil
}

// pkg/service/handlers.go
"node/EditNode": rpc.H(editNode),

// pkg/api/spec/actions.go
{Group: "node", Name: "EditNode", From: Web, Req: req.EditNodeReq{}, Resp: resp.EditNodeResp{}, View: Empty(), Doc: "..."},
```

- 绑定 / 校验（Hertz tag：`json:"X,required"`、`vd:"..."`、`default:"..."`）和响应包装由 `rpc.H` 完成，handler 只写业务。
- 返回 `error` 即可，消息会原样到前端；权限不足返回 `permissionDenyError`。
- 公共工具在 `service/helpers.go`：`callerOf(c)`（当前用户 / `superAdmin()`）、`pageOf(no, size)`（分页默认值）、`callAgent[T](node, group, action, req)`（下发到节点）、`chainAddrOf`、`addPeriod`（套餐周期）。先复用，别重复写。
- 需要非 `{"Result"}` 响应时用 `rpc.Raw[Req, Resp](handlerFunc)`（目前没有接口用到）。
- 查询用 `dal.<Table>.WithContext(ctx)...`；新增表 / 字段：改 `scripts/db_init.sql` → 建表 → `make dal`。

## 测试

- `go test ./...` 不依赖数据库与外网。`TestHandlersMatchSpec` 保证实现表与 spec 一致；`spec` 包测试保证生成物最新。
- 纯逻辑（计算、转换）抽成不碰 `dal` 的函数再写表驱动单测；`pkg/rpc/rpc_test.go` 演示了如何用 `ut.PerformRequest` 测 HTTP 层。

## 约束

- `From: Agent / Controller` 的 action 是与已部署 agent（最低 v1.1.0）的线上协议，保持兼容（见根目录 CLAUDE.md）。
- 控制面 handler 不要再判断 `config.GetRole()`：agent 侧逻辑写在 `agent.go`，由 spec 的 `From` 决定挂在哪一侧。
