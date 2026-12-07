---
name: add-action
description: 在 stander-forward 中新增或修改一个后端接口（action）并打通到前端的标准步骤：spec 登记 → req/resp → handler → 实现表 → make gen → 前端调用 → 测试。用户要「加个接口」「给 xx 页面加个功能需要后端支持」「改某个 Action 的参数」时使用。
---

# 新增 / 修改 action

接口的唯一事实来源是 `controller/pkg/api/spec/actions.go`。控制台的 `/stander/{group}`（`controller/pkg/console`）和文档都从它派生，**控制台代码不需要改**。

## 0. 先确定

- **Group / Name**：沿用现有分组（node / chain / chain-group / rule / user / plan / data），Name 用 `动词+名词` 的 PascalCase（`ListXxx`、`AddXxx`、`EditXxx`、`DeleteXxx`）。
- **From**：前端调用 → `Web`；控制面进程内 / 运维调用 → `Internal`；agent 调控制面 → `Agent`；控制面调 agent → `Controller`。
- **View**（仅 Web）：分页列表 `Page("Items", "TotalCount")`；只要一个字段 `Field("X")`；不需要返回 `Empty()`；否则省略（原样）。
- 修改已有 action 时：`From` 为 `Agent` / `Controller` / `Gost` 的是与已部署 agent 的线上协议，**不要改字段名或语义**，改为新增 action。Web 接口改字段要同步前端调用。

## 1. 请求 / 响应类型

`controller/pkg/service/req/request.go`、`controller/pkg/service/resp/response.go`：

```go
type ArchiveRuleReq struct {
	ID int64 `json:"ID,required"`            // Hertz 绑定：required / vd:"..." / default:"..."
}
type ArchiveRuleResp struct{}
```

分页请求沿用 `PageNo` / `PageSize` 字段，在 handler 里用 `pageOf(r.PageNo, r.PageSize)`。

## 2. 登记到 spec

```go
{Group: "rule", Name: "ArchiveRule", From: Web, Req: req.ArchiveRuleReq{}, Resp: resp.ArchiveRuleResp{},
	View: Empty(), Doc: "归档规则：停止转发但保留记录与流量统计。"},
```

放在同一 Group 的段落里；`Doc` 写清行为、权限与副作用（会出现在 docs/api.md）。

## 3. 写 handler

控制面实现放在 `controller/pkg/service/<资源>.go`，agent 实现放在 `agent.go`：

```go
func archiveRule(ctx context.Context, c *app.RequestContext, r *req.ArchiveRuleReq) (*resp.ArchiveRuleResp, error) {
	who := callerOf(c)                       // 当前用户；who.superAdmin()
	...                                      // dal.Rule.WithContext(ctx)...
	if _, err := callAgent[resp.DelRuleResp](&rule.Node, "rule", "DeleteRule", agentReq); err != nil {
		return nil, err                      // 下发到节点
	}
	return &resp.ArchiveRuleResp{}, nil
}
```

- 不要自己 Bind / 写响应，`rpc.H` 已处理；返回的 error 文本会直接展示给用户。
- 权限：资源归属检查复用 `checkUserNodePermission` / `checkUserChainPermission` 或参照 `delRule` 的写法；越权返回 `permissionDenyError`。
- 先找 `helpers.go` 里有没有现成工具。

## 4. 登记实现

`controller/pkg/service/handlers.go` 的 `ControllerHandlers()`（或 `AgentHandlers()`）加一行：

```go
"rule/ArchiveRule": rpc.H(archiveRule),
```

## 5. 生成与校验

```bash
make gen                                  # 更新 docs/api.md 与 web/src/api/actions.gen.ts
cd controller && go test ./pkg/...        # TestHandlersMatchSpec 会指出 spec 与实现不一致之处
```

## 6. 前端（From: Web 时）

`web/src/api/index.ts` 对应分组加一行，返回类型按 View：

```ts
archive: (ID: number) => http.action('rule', 'ArchiveRule', { ID }),
```

新的返回结构在 `web/src/api/types.ts` 补类型；页面里调用 `ruleApi.archive`。

## 7. 测试与收尾

- 纯逻辑抽成不依赖 `dal` 的函数写表驱动单测；HTTP 层可参考 `controller/pkg/rpc/rpc_test.go`、`controller/pkg/console/console_test.go`。
- `make check` 全绿后再汇报；需要数据库 / agent 才能验证的行为，写明手工验证步骤，不要声称已验证。
