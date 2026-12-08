# 0021 规则暂停 / 启动

- 状态：已完成
- 负责人：
- 涉及模块：controller / web

## 背景

现在一条规则只有「存在（在转发）」和「删除」两种状态。想临时停掉某条转发（排查、欠费、临时不用）只能删除，
之后再按原配置重建，累计流量、按小时统计与规则 ID 的关联都会断开，也容易填错。

## 目标与非目标

- 目标：每条规则可以在控制台暂停与启动。暂停后入口节点不再监听该端口（立即断开转发），规则记录、配置与流量统计保留；
  启动后按当前配置重新下发到 agent 恢复转发。暂停状态持久化，agent 重启 / 重新注册后不会被恢复。
- 非目标：批量暂停 / 启动；定时暂停；套餐到期 / 超额时自动暂停（与本功能共用状态时另起 spec）；修改 agent 协议。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当用户暂停一条运行中的规则时，控制面应下发 agent `rule/DeleteRule` 关闭该端口，成功后把规则标记为已暂停；agent 不可达（connection refused）或 agent 上已没有该服务时同样标记为已暂停（agent 进程不在则端口也不在，重新注册时不会恢复） | 单测 `TestPortClosedOnAgent`；MySQL 集成测试 `TestMySQLPauseResumeRule`；待环境验证 |
| R2 | 当用户启动一条已暂停的规则时，控制面应按规则当前配置下发 agent `rule/AddRule`，成功后清除暂停标记；下发失败时保持暂停并返回错误 | MySQL 集成测试 `TestMySQLPauseResumeRule`；待环境验证 |
| R3 | 当暂停 / 启动的规则已处于目标状态时，系统应直接返回成功，不再下发 agent | `TestMySQLPauseResumeRule` |
| R4 | 当非超级管理员暂停 / 启动不属于自己的规则时，系统应拒绝（找不到记录） | `TestMySQLPauseResumeRule` |
| R5 | 当 agent 注册（`node/RegisterNode`）时，返回的规则列表不应包含已暂停的规则；控制面 `EnableRelay` 启动时的全量下发同样跳过 | 单测 `TestAgentRuleVOs`；`TestMySQLPauseResumeRule`（注册返回） |
| R6 | 当修改一条已暂停的规则时，系统应只更新记录、不下发 agent；启动时按新配置生效 | `TestMySQLPauseResumeRule` |
| R7 | 当删除一条已暂停的规则时，系统应只删记录、不下发 agent（端口可能已被别的规则 / 隧道使用，下发 DeleteRule 会误关） | `TestMySQLPauseResumeRule` |
| R8 | 当新建规则或修改规则端口时，若同一节点上已有其他规则（含已暂停的）占用该端口，系统应拒绝并提示被哪条规则占用 | `TestMySQLPauseResumeRule`；单测 `TestPortTakenError` |
| R9 | 当 `rule/ListRules` 带 `Status`（`running` / `paused`）时，系统应只返回对应状态的规则；返回的规则带 `paused` 字段 | `TestMySQLPauseResumeRule`（按状态列出） |
| R10 | 当在规则页查看时，已暂停的规则应有「已暂停」标识，操作列提供「暂停」（二次确认）/「启动」按钮，筛选栏可按状态筛选；编辑已暂停的规则时提示「保存后不会自动启动」 | `make web-check`；mock 下页面操作 |
| R11 | 当控制面启动时，应自动给老库的 `rules` 表补 `paused` 列（与 spec 0008 / 0013 的增量列同一机制）；补列失败时注册、列表等不依赖该列的功能不受影响 | MySQL 集成测试 `TestMySQLRulePausedColumnMigration`；待环境验证 |

## 接口变更

新增 `spec.Actions` 条目（放在 rule 段 `TestRule` 之后）：

```go
{Group: "rule", Name: "PauseRule", From: Web, Req: req.PauseRuleReq{}, Resp: resp.EmptyResp{}, View: Empty(),
	Doc: "暂停转发规则：下发 agent 关闭监听端口后标记为已暂停，记录与流量统计保留；agent 不可达（connection refused）时同样标记。已暂停时直接成功。非超级管理员只能操作自己的规则。"},
{Group: "rule", Name: "ResumeRule", From: Web, Req: req.ResumeRuleReq{}, Resp: resp.EmptyResp{}, View: Empty(),
	Doc: "启动已暂停的转发规则：按当前配置下发 agent AddRule，成功后清除暂停标记；下发失败时保持暂停。未暂停时直接成功。非超级管理员只能操作自己的规则。"},
```

请求结构体（`controller/pkg/service/req`）：

```go
type PauseRuleReq struct {
	ID int64 `json:"ID,required"`
}

type ResumeRuleReq struct {
	ID int64 `json:"ID,required"`
}
```

修改 `rule/ListRules`（From: Web）：`ListRuleReq` 新增可选筛选字段，零值不筛：

```go
Status string `json:"Status,omitempty" vd:"$==''||$=='running'||$=='paused'"` // 运行状态（spec 0021）
```

返回的 `entity.Rule` 多一个字段 `paused`（bool）。

兼容性：

- 不新增、不修改 `From: agent / controller` 的 action。暂停复用 controller → agent 的 `rule/DeleteRule`，启动复用 `rule/AddRule`，
  已部署 agent（最低 v1.1.0）无需升级。
- `node/RegisterNode` 的请求 / 响应结构不变，只是响应里不再包含已暂停的规则。
- 前端现有调用不受影响：`ListRules` 新字段可选；返回多一个字段。

## 数据变更

`rules` 表新增列：

```sql
paused tinyint(1) not null default 0 comment '已暂停（spec 0021）：agent 上不监听，注册时不下发'
```

- `controller/scripts/db_init.sql` 的建表语句加列。
- 老库由控制面启动时 `model.Migrate` 补列（`columnMigrations` 增加 `rules.paused`）。
- `make dal` 重新生成 `entity.Rule` / `dal.rule`（本地 MySQL 8.0 容器，基线重新生成零差异后加列再生成，diff 只有新增字段）。

## 设计

状态只有一个布尔列 `paused`。核心原则：**已暂停的规则在 agent 上不应有监听，控制面任何下发路径都要跳过它**。

| 场景 | 运行中 | 已暂停 |
| --- | --- | --- |
| PauseRule | 下发 `DeleteRule{Port}`；成功 / connection refused / 服务不存在 → 置 `paused=1` | 直接成功 |
| ResumeRule | 直接成功 | 下发 `AddRule`（当前端口 / 目标 / 隧道地址 / 协议）；成功 → 置 `paused=0` |
| ModifyRule | 原逻辑（变化时下发 `ModifyRule`） | 只更新记录 |
| DeleteRule | 原逻辑（下发 `DeleteRule`） | 只删记录 |
| ModifyRules（internal） | 原逻辑 | 只更新记录 |
| RegisterNode / EnableRelay 全量下发 | 下发 | 跳过 |

- **为什么启动用 `AddRule` 而不是 `ModifyRule`**：agent 的 `ModifyRule` 会先关闭 `OldListenPort` 上的任何服务（`manager.DelPort` 按端口关，不区分规则 / 隧道）。
  暂停期间该端口可能被隧道占用，用 `ModifyRule` 会误关；`AddRule` 在端口被占用时直接报错，规则保持暂停，用户可以看到原因。
- **端口占用校验（R8）**：暂停期间 agent 上端口是空闲的，原来「靠 agent 监听冲突拒绝重复端口」的隐式约束失效，
  所以 `AddRule` / `ModifyRule`（端口变化时）在下发前查库：同节点存在其他规则使用该端口时拒绝，错误「端口 N 已被规则「X」占用」。
- **权限**：与 `DeleteRule` 一致——非超级管理员按 `user_id` 限定，查不到即报错。
- **暂停的容错**：与删除一致，agent 返回 connection refused（进程不在，端口也不在）或「服务不存在」时视为已关闭；
  其他错误（超时等）返回给用户，不改状态，避免记录显示已暂停而 agent 仍在转发。
- **补列失败的影响面**：`RegisterNode` 与 EnableRelay 全量下发在内存里按 `Paused` 过滤（列缺失时读出 false），不在 SQL 里引用新列，
  因此补列失败时 agent 注册照常；只有暂停 / 启动 / 按状态筛选会报错。
- **统计**：已暂停的规则不再产生流量，`ListRuleStats` 等无需改动；实时状态停止更新（页面显示「已暂停」）。
- **与入口可选出口（spec 0020）的关系**：可选出口只约束新建规则与改隧道，已有规则不受影响（agent 重新注册照样下发）。
  启动一条已暂停的规则等同于恢复已有规则，不校验可选出口；暂停期间修改规则的隧道照常走 `ModifyRule` 的出口校验。

前端（`web/src/views/Rules.vue`）：

- 「规则」列名称旁显示「已暂停」标签，整行文字弱化；「实时」列对已暂停规则显示「已暂停」。
- 操作列：运行中显示「暂停」（`NPopconfirm`：端口将停止转发，记录与统计保留），已暂停显示「启动」（主色）。
- 筛选栏增加「状态」下拉（全部 / 运行中 / 已暂停），计入「重置」。
- 编辑已暂停的规则时提示：保存只更新配置，不会自动启动。
- `web/mock/server.mjs` 增加 `PauseRule` / `ResumeRule` 与 `ListRules` 的 `Status` 筛选。

## 任务

- [x] T1 数据：`db_init.sql` 加列；`model.Migrate` 增加 `rules.paused`；本地 MySQL 容器 `make dal`，diff 只有 `rules.paused`（验证：`git diff --stat controller/pkg/model`、`go test ./pkg/model/`）
- [x] T2 接口：`PauseRuleReq` / `ResumeRuleReq`、`ListRuleReq.Status`；spec 登记；`pauseRule` / `resumeRule` 实现与登记（验证：`TestHandlersMatchSpec`）
- [x] T3 下发路径跳过已暂停：`ModifyRule` / `DeleteRule` / `ModifyRules` / `RegisterNode` / `manager.Init`；端口占用校验（验证：`TestAgentRuleVOs`、`TestPortClosedOnAgent`、`TestAgentAddRuleOf`、`TestPortTakenError`、MySQL 集成测试）
- [x] T4 前端：类型、`ruleApi.pause` / `resume`、规则页状态标识 / 按钮 / 筛选 / 编辑提示；mock（验证：`make web-check`、mock 下页面操作）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

### 实现中的调整

- **`ModifyRule` 增加归属校验**：原实现不校验规则归属（任何登录用户都能按 ID 改别人的规则）。本次 `ModifyRule` 需要读规则的暂停状态，
  与 `DeleteRule` / `PauseRule` / `ResumeRule` 共用 `ownRule`（非超级管理员按 `user_id` 限定），顺带补上了校验，spec 的 Doc 已同步。
  `TestRule` 仍不校验归属（只做探测，不改状态），未在本 spec 处理。
- **`db_init.sql` 补 `rules.user_id`**：entity 早已有该列，但建表脚本漏了，新装库会缺列；随本次加列一起补上。
- **操作列宽**：原 200px 实际已放不下「测速 / 编辑 / 删除」（内容约 198px，可用 176px），加了「暂停 / 启动」后改为 292px，表格 `scroll-x` 同步增加。

## 验收记录

| # | 结果 |
| --- | --- |
| R1 | `TestPortClosedOnAgent` 通过（成功 / connection refused / gost「service … not found」视为已关闭，超时与其他错误不算）；`TestMySQLPauseResumeRule` 用假 agent 验证：暂停下发 `DeleteRule{Port}` 并置位；agent 返回其他错误时不置位；「服务不存在」与 connection refused 时置位。真实 agent 待环境验证。 |
| R2 | `TestMySQLPauseResumeRule`：agent `AddRule` 报错时保持暂停并返回错误；成功时下发的 `AddRule` 带修改后的端口 / 目标 / 协议，暂停标记清除；agent 不可达时启动报错且保持暂停。真实 agent 待环境验证。 |
| R3 | `TestMySQLPauseResumeRule`：重复暂停 / 启动不下发 agent。 |
| R4 | `TestMySQLPauseResumeRule`：普通用户暂停 / 修改别人的规则报错且不下发；超级管理员可启动他人规则。 |
| R5 | `TestAgentRuleVOs` 通过；`TestMySQLPauseResumeRule`：暂停后 `RegisterNode` 只返回未暂停规则的端口，启动后恢复。`manager.Init`（EnableRelay）跳过逻辑为代码审查。 |
| R6 | `TestMySQLPauseResumeRule`：修改已暂停规则的目标与端口不下发 agent，启动时按新配置下发。 |
| R7 | `TestMySQLPauseResumeRule`：删除已暂停规则不下发 agent。 |
| R8 | `TestMySQLPauseResumeRule`：同节点新建 / 改端口到已暂停规则的端口被拒绝，错误为「端口 8000 已被规则「game」（已暂停）占用」；`TestPortTakenError` 覆盖文案。 |
| R9 | `TestMySQLPauseResumeRule`：`Status` 为 paused / running / 空时分别返回对应规则；原有 `TestMySQLListRules` 仍通过。 |
| R10 | `make web-check` 通过；mock（`pnpm mock` + `vite`）下在浏览器验证：已暂停规则显示「已暂停」标签、链路 / 流量弱化、实时列显示「已暂停」；「暂停」有二次确认，确认后提示「已暂停，端口 30001 停止转发」并刷新为「启动」按钮；「启动」后恢复；状态筛选「已暂停」只列出已暂停规则并出现「重置」；编辑已暂停规则时显示「保存只更新配置，不会自动启动」提示。 |
| R11 | `TestMySQLRulePausedColumnMigration`：删掉 `paused` 列后 `RegisterNode` 照常返回全部规则；`model.Migrate` 补回该列并报告 `rules.paused`。线上老库补列待环境验证。 |

验证命令：

- `make check`：全绿（生成物最新、vet / gofmt、单测、linux amd64 / arm64 构建、前端 typecheck、安装脚本测试）。
- MySQL 集成测试（本地 `mysql:8.0` 容器，8.0.46）：`STANDER_TEST_DSN_ADDR=127.0.0.1:13320 go test -tags mysql -run MySQL ./pkg/service/`，
  本 spec 新增的 `TestMySQLPauseResumeRule`、`TestMySQLRulePausedColumnMigration` 及其余用例通过；`TestMySQLExitNodeMigration` 失败，
  在未改动的 HEAD 上同样失败——它断言 `INSTANT_COLS`，只适用于 8.0.12–8.0.28（生产 8.0.23），与本次改动无关。
- entity / dal 生成：本地 MySQL 8.0 容器按现有 entity 建表，并把 `chains` / `nodes` / `traffic_plan` 的 `id` 调为 `bigint unsigned`、`user.id` 调为无主键的 `int null`
  与线上一致，确认基线重新生成零差异；再用 `model.Migrate` 加 `paused` 列后 `make dal`，diff 只有 `rules.paused`。

测试环境（2026-12-08，sha-c73fae8）：控制面启动无迁移错误，`rules.paused` 已自动补列（`ListRules` 返回 `paused` 字段）。
经 `/api/v1` 以超级管理员在 test-in 建临时直连规则（端口 29121 → stander-web），集群内访问返回 200；普通用户暂停报 `record not found`；
暂停后 `Status=paused` 列表含该规则且 `paused: true`、`Status=running` 不含，访问 test-in:29121 连接被拒；同端口新建报「端口 29121 已被规则「verify-0021」（已暂停）占用」；
重启 test-in agent 后仍连接被拒（注册未下发）；启动后访问 200；再次重启 agent 后仍为 200（运行中的规则照常下发）。临时规则与验证 Pod 已删除。
测试环境 web 资源已含新接口；页面交互未在测试环境操作（已用 mock 验证）。

生产（2026-12-08，控制面与 web 升级到 sha-c73fae8）：`kubectl diff` 只有两个镜像标签变化；滚动完成，`GetVersion` 为 sha-c73fae8，启动无迁移错误；
`ListRules` 共 16 条，`Status=running` 16 条、`Status=paused` 0 条（补列默认值正确，行为与升级前一致）；9 个 agent 的 WebSocket 重连，`/api/v1/data` 上报返回 200；
web 资源含新接口。唯一一条 500 是某个 agent 用已删除节点的密钥调 `RegisterNode`（按 key 查节点不存在），与本次改动无关。只做了只读检查，未在生产暂停任何规则。

生产待人工验证：在规则页暂停一条不影响业务的规则，确认入口节点上该端口停止监听（`ss -lntp | grep <port>`）、列表显示「已暂停」；再启动，确认转发恢复、流量继续累计到同一条规则。
