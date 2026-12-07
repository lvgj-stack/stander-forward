# 0014 规则列表增加筛选条件

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller / web / docs

## 背景

转发规则页（`web/src/views/Rules.vue`）只能按规则名称模糊搜索（`ListRules` 的 `RuleName`），
规则多了以后很难找到某个入口节点、某条隧道、某个端口或某个目标上的规则，超级管理员也没法只看某个用户的规则。

## 目标与非目标

- 目标：`ListRules` 支持按入口节点、隧道 / 直连、监听端口、目标地址、所属用户（仅超级管理员）筛选，可与规则名称组合；规则页工具栏提供对应控件和「重置」。
- 非目标：
  - 按统计数据（近 24 小时流量、实时连接、失败率）筛选——数据在统计表里，另议；
  - 筛选条件写进 URL / 从其他页面跳转带筛选；
  - 规则表增加「所属用户」列。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当请求带 `NodeId` 时，只返回入口节点为该节点的规则 | `TestMySQLListRules` |
| R2 | 当请求带 `ChainId > 0` 时，只返回经该隧道的规则；`ChainId == -1` 时只返回直连规则（`chain_id` 为 0 或 NULL） | `TestMySQLListRules` |
| R3 | 当请求带 `ListenPort` 时，只返回监听端口等于它的规则 | `TestMySQLListRules` |
| R4 | 当请求带 `RemoteAddr` 时，只返回目标地址包含该字符串的规则；`%`、`_`、`\` 按字面匹配 | `TestMySQLListRules`、`TestLikeContains` |
| R5 | 当超级管理员的请求带 `UserId` 时，只返回该用户的规则；普通用户传 `UserId` 时被忽略，仍只返回本人规则 | `TestMySQLListRules` |
| R6 | 当多个条件同时出现（含 `RuleName`）时，按「且」组合；所有条件为零值时行为与改动前一致 | `TestMySQLListRules` |
| R7 | 当在规则页选择入口节点 / 隧道 / 所属用户时立即刷新列表并回到第 1 页；名称、目标地址在回车、点「搜索」或清空时生效，端口在回车、失焦或清空时生效；点「重置」清空全部条件；「所属用户」只对超级管理员显示 | `make web-check` + 页面操作 |

## 接口变更

`spec.Actions` 条目不变，只更新 `rule/ListRules`（From: Web）的 Doc，说明新增筛选字段。

`req.ListRuleReq` 新增字段（全部可选，零值表示不筛）：

```go
type ListRuleReq struct {
	PageSize int32 `json:"PageSize,omitempty"`
	PageNo   int32 `json:"PageNo,omitempty"`
	RuleName string
	OrderBy  string
	Asc      bool

	NodeId     int64  `json:"NodeId,omitempty"`     // 入口节点
	ChainId    int64  `json:"ChainId,omitempty"`    // 隧道；-1 表示只看直连
	ListenPort int32  `json:"ListenPort,omitempty"` // 监听端口，精确匹配
	RemoteAddr string `json:"RemoteAddr,omitempty"` // 目标地址，包含匹配
	UserId     int32  `json:"UserId,omitempty"`     // 所属用户，仅超级管理员生效
}
```

兼容性：只新增可选字段，旧的前端调用不受影响；不涉及 `From: agent / controller` 的协议。

## 数据变更

无。

## 设计

- 后端 `listRule`：在现有的「非超管只看本人」条件上依次追加 `node_id = ?`、`chain_id = ?`（或 `chain_id = 0 OR chain_id IS NULL`）、`listen_port = ?`、`remote_addr LIKE ?`、`user_id = ?`（仅超管）。
  `RuleName` 与 `RemoteAddr` 的模式由新 helper `likeContains` 生成：转义 `\`、`%`、`_` 后两端加 `%`（MySQL 默认转义符为 `\`）。
  `ChainId` 小于 -1 视为不筛。
- 前端 `Rules.vue` 工具栏：名称搜索框、入口节点下拉（`ListNodes` inbound，可搜索）、隧道下拉（「直连（不经隧道）」+ `ListChains` 全部可见隧道）、
  端口数字框、目标地址搜索框、所属用户下拉（仅 `isAdmin`，`ListUsers` 前 1000 个，可搜索）、「搜索」「重置」。
  下拉选项在页面加载时取一次，失败时下拉为空、不弹错误（不影响列表本身）。
  端口输入框用 `update-value-on-input=false`，只在回车 / 失焦 / 清空时生效，避免每输入一位都请求。
  有筛选条件且无结果时，空状态显示「没有符合条件的规则」+「重置筛选」，而不是「还没有转发规则」。
- `web/mock/server.mjs` 的 `ListRules` 同步支持新筛选，便于无数据库预览。

## 任务

- [x] T1 后端：`ListRuleReq` 新字段、`likeContains` helper 与单测、`listRule` 拼条件、更新 `ListRules` Doc（验证：`go test ./pkg/service/...`）
- [x] T2 后端集成测试 `TestMySQLListRules`（`-tags mysql`，验证 R1–R6；验证：按 `stats_mysql_test.go` 头部说明起 MySQL 后运行）
- [x] T3 前端：`ruleApi.list` 参数、`Rules.vue` 工具栏筛选控件与重置（验证：`make web-check` + 页面操作）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

- R1–R6：`TestMySQLListRules`（`go test -tags mysql`，MySQL 8.0 容器）13 个子用例全部通过。
  另做变异验证：去掉 LIKE 转义、直连条件不含 NULL、直连 OR 条件不加括号时，对应用例（`remote addr _ is literal`、`direct incl. NULL`、
  `direct + node`、`user direct`）均失败；其中「不加括号」会让普通用户看到别人 `chain_id` 为 NULL 的规则，已有用例兜底。
- R4：`TestLikeContains` 通过。
- R7：`make web-check` 通过；mock 后端 + vite 页面操作：选「直连」只剩直连规则并出现「重置」；端口输入 31080 回车只剩该端口规则；
  直连 + 31080 显示「没有符合条件的规则」，点「重置筛选」恢复全部；1440px 宽度筛选与按钮一行放下，390px 宽度两列换行；控制台无报错。
- 测试环境（`sha-5c87bef`）：在 test-in 上临时建两条直连规则，经 `/api/v1` 验证入口节点、直连、不存在的隧道、端口、目标地址（含 `_` 按字面）、名称 + 端口组合、超管 `UserId`、普通用户传 `UserId` 被忽略，结果均符合预期，分页总数正确；前端包含新规则页；验证后已删除临时规则。
- 生产数据下的页面操作：待发布后在规则页人工确认。
- `make gen && make check` 全绿（本机未安装 shellcheck，该步跳过，由 CI 执行）。
