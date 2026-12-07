# 0001 以 API spec 为单一事实来源重构控制面接口层

- 状态：已完成
- 涉及模块：controller / admin / web / 仓库工具链

## 背景

- 控制面每个资源一个 `XxxSrv`，`switch Action` 手写分发，每个 handler 自己 `BindAndValidate`、自己写响应；同一个函数里再用 `config.GetRole()` 分叉 agent 逻辑。
- admin 为每个资源手写一个泛型转发器（6 个文件约 500 行），逐个 action 重复「绑定 → 转发 → 解包 → 整形」，并已出现抄错：chain-group 的转发器把请求发到了控制面的 `chain` 分组，导致中转链组页面所有请求报 `action not found`。
- 接口有哪些、谁调用谁、前端拿到什么形状，只能读三处代码拼出来，agent 难以基于需求快速开发；没有统一的自检命令，部分测试依赖本机网络 / 真实数据库。

## 目标与非目标

- 目标：接口只在一处声明（spec），路由、代理、文档、前端 action 清单都从它派生；handler 只写业务；提供一条命令完成全部自检；为 agent 提供工作手册与 spec 流程。
- 非目标：不改数据面（`manager` / `connector`）；不改控制面 ↔ agent 线上协议；不改前端页面行为。

## 需求与验收标准

| # | 验收标准 | 验证方式 |
| --- | --- | --- |
| R1 | 所有 action 都登记在 `spec.Actions`，含调用方、请求 / 响应类型、前端返回形状与说明 | `TestActionsWellFormed` |
| R2 | 控制面 / agent 的实现表与 spec 一一对应、类型一致，否则启动失败、测试失败 | `TestHandlersMatchSpec`、`TestCheck` |
| R3 | 请求绑定 / 校验、`{"Result"}` / `{"Error"}` 响应、Action 分发、agent `X-Key` 鉴权由框架完成 | `TestDispatch` |
| R4 | admin 只放行 `From: Web` 的 action，原样转发请求体、透传身份，并按 View 整形 | `TestStanderProxy` |
| R5 | `docs/api.md` 与 `web/src/api/actions.gen.ts` 由 spec 生成且必须最新；前端拼错 action 时类型检查失败 | `TestGeneratedUpToDate`、`pnpm typecheck` |
| R6 | `make check` 一条命令覆盖生成物、vet / gofmt、单测、构建、前端类型检查，CI 执行同一命令 | `make check`、`.github/workflows/check.yml` |
| R7 | 控制面 ↔ agent 的请求 / 响应 JSON 与路径保持不变 | 代码审查：`req` / `resp` 结构体未改，agent 侧 action 名称与路径不变 |

## 接口变更

- 新增 `controller/pkg/api/spec`（清单 + 生成器）、`controller/pkg/rpc`（类型化 handler 与挂载）。
- admin：`/stander/node|chain|rule|user|chain-group|plan` 六个路由合并为 `/stander/:group`，URL 与前端调用不变。
- 删除未实现的 `chain-group/EditChainGroup`（原为空操作）。

兼容性：控制面 ↔ agent 的 action、字段与 JSON 结构不变；前端调用的路径、参数与返回形状不变。

## 设计

- `spec.Action{Group, Name, From, Req, Resp, View, Doc}`；`From`（web / internal / agent / controller / gost）决定实现方（controller 或 agent）与鉴权方式。
- `rpc.H(fn)` 把 `func(ctx, c, *Req) (Resp, error)` 包装成 handler；`rpc.Mount(group, spec.For(server), handlers, middleware)` 校验后按 group 注册 `POST /{group}`，按 `?Action=` 分发；middleware 按 action 生成（agent 对非 gost 回调校验 `X-Key` 并 `Abort`）。
- service 层：控制面实现与 agent 实现（`agent.go`）分离；公共逻辑收敛到 `helpers.go`（`callerOf`、`pageOf`、`callAgent`、`chainAddrOf`、`addPeriod`）。
- admin：`api.Stander` 查 spec → `client.Call` 转发 → `View.Apply` 整形（基于 `json.RawMessage`，大整数不丢精度）。

## 行为修正（重构中顺带修复）

1. 中转链组页面（List / Add / Delete）恢复可用：admin 现在发往正确的 `chain-group` 分组。
2. `AddChainGroup` 批量写入时切片开头带 nil 元素的问题。
3. agent 的 `X-Key` 校验失败后原来仍会继续执行 handler，现在返回 403 并中止。
4. `ModifyRules` 下发时丢失中转链地址（会把经中转的规则改成直连），现在保留。
5. `ListUsers` 不再把密码哈希返回给前端。
6. 下发到 agent 的地址统一用 `GenIpAndPort`，IPv6 管理地址会加方括号。
7. 删除中转链时清理该链的全部授权记录（原来非管理员只删自己的那条，留下孤儿记录）。
8. agent 不再暴露控制面从不调用的 node / 列表类接口（原为空操作或会因无数据库而崩溃）。
9. 调用另一端时关闭响应体，响应日志降为 debug 且不再打印节点 key。
10. admin 收到未知 action 时返回错误（原为空的 200 响应）。
11. 删除依赖本机网络的无效断言测试和会改写真实数据库首个用户密码的 `admin/com_test.go`。
12. admin 改为原样转发请求体后，控制面 Hertz 的 `required` / `default` 标签开始真正生效（旧代理会先绑定再重新编码，所有字段都会以规范大小写出现，导致 `required` 永远满足、`default` 永远不生效）。影响：缺少必填字段或 key 大小写不对的请求现在会直接报错，而不是带着零值继续执行；`ListUsers` 不传分页参数时使用默认的 10 条 / 第 1 页。现有前端调用都带齐了必填字段，行为不变。

## 任务

- [x] T1 spec 包、文档 / TS 生成器、生成物新鲜度测试
- [x] T2 rpc 包（H / Raw / Mount / Check）与 HTTP 层测试
- [x] T3 service 层改为类型化 handler，拆出 agent 实现与公共 helper，删除 `service/error`
- [x] T4 路由改为按 spec 挂载；agent `X-Key` 校验中止请求
- [x] T5 admin 代理改为 spec 驱动并补测试；`AssociatePlan` 改用 `client.CallJSON`
- [x] T6 前端 `http.action` 用生成的 action 清单做类型约束
- [x] T7 Makefile、CI `check` workflow、修复 go vet 报错与无效测试
- [x] T8 CLAUDE.md（根 + 三个模块）、specs 流程与模板、`.claude/skills`

## 验收记录

- `make check` 全绿（gen-check、vet、test、build、web typecheck）。
- 测试环境（`stander-forward-test`，2026-12-07）回归，镜像 `refactor-test`，测试后已恢复为 `latest`：
  - 基线：旧版本跑同一套流程，只有中转链组 2 项失败（即修正 1）。
  - 阶段 1（新 controller / admin / web + 旧 agent，验证与已部署 agent 兼容）：中转链与规则的增 / 查 / 改 / 删、真实转发（入口 → 中转 → 目标 HTTP 200）、改端口后新端口通、旧端口关、测速两段延迟、改名、中转链组增 / 查 / 删、流量上报计入规则，全部通过；旧 agent 重启后经 `RegisterNode` 恢复规则并继续转发。
  - 只读接口新旧对比：除修正 1、5、10 外，响应结构完全一致。
  - 权限：普通用户只能看到自己的数据，越权 EditNode / DeleteNode 返回 permission deny。
  - 阶段 2（agent 也换成新版本）：全流程通过；重启恢复正常；不带 / 带错 `X-Key` 返回 403，正确 key 正常返回。
  - 未覆盖：gost 回调（测试 agent 未启用 gost）、IPv6、TLS 中转链。
- 生产发布（2026-12-07，`sha-cb347f3`，与 PR #1 的控制面内部令牌一同上线）：发布前已在测试环境用同一镜像跑通全流程并验证内部令牌；生产只读接口与发布前对比一致（差异仅为修正 1、5、10），真实 agent（v1.0.3）流量上报全部 200 且正常入账，线上规则测速（直连 / 经中转）正常。回滚：把 `deploy/k8s/kustomization.yaml` 改回 `sha-ba1c32d`（controller）/ `sha-67008e5`（admin、web）后 `kubectl apply -k deploy/k8s`。
- 测试中发现的原有问题（本次未改动，留待后续 spec）：
  - agent 启动恢复规则时如果中转地址解析失败，`manager.InitAgent` 直接 panic（测试中两个 agent 同时重启时出现一次，容器重启后恢复）。
  - 规则删除后 agent 上该端口的流量上报协程不会退出，持续上报并被控制面以 500 拒绝；中转链端口上报流量时同样因找不到规则返回 500。
