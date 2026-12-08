# 0020 入口可选出口：管理员限制节点可以使用哪些出口

- 状态：已完成
- 负责人：
- 涉及模块：controller / web

## 背景

规则建在入口节点上（也可以建在出口节点上，见 commit 9379f76），可以选「直连」或一条隧道（中转链）；隧道落在出口节点上。
新建 / 编辑规则时，前端用 `node/ListNodeChainRelationShips` 拉取该节点可选的隧道，现在的范围只由「用户 / 角色对隧道的授权」决定
（`controller/pkg/service/node.go` 的 `listNodeChainRelationShips`），任何入口都能选任何出口。

运营上需要按线路限制：例如某条入口线路只允许走香港出口、不允许走成本更高的日本出口。目前做不到，只能靠口头约定；
而且后端 `rule/AddRule`、`rule/ModifyRule` 不检查隧道所在的出口，前端过滤也挡不住直接调接口。

## 目标与非目标

- 目标：
  - 超级管理员可以为每个节点（规则所在的节点，下称「入口」）配置「可选出口节点」列表；**不配置（列表为空）时不限制，可选全部出口**。
  - 配置后：该入口的可选隧道列表只包含落在可选出口上的隧道；新建规则 / 编辑规则改隧道时，后端拒绝不在可选出口上的隧道。
  - 节点页：超级管理员在「编辑节点」对话框里设置可选出口；入口节点展开行显示当前的可选出口。
- 非目标：
  - 不改已有规则：配置变化后，已经在用某个出口的规则继续转发、可以照常编辑（不改隧道时不校验），不自动迁移或删除。
  - 不做「仅直连」（禁止任何隧道）模式；不按用户 / 角色区分可选出口（配置对所有人生效，包括超级管理员）。
  - 不改隧道本身的授权逻辑（`user_role_chain_mappings` / `node_chain_mappings`），只在其结果上再按出口过滤。
  - 不涉及 agent，不改任何 `From: Agent / Controller` 的协议。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当入口没有配置可选出口时，`ListNodeChainRelationShips` 返回的隧道与改动前一致；`AddRule` / `ModifyRule` 可以使用任意出口上的隧道 | 单测 `TestExitAllowed` + MySQL 集成测试 `TestMySQLNodeExits` |
| R2 | 当超级管理员调用 `SetNodeExits` 为入口配置了出口集合 E 后，该入口的 `ListNodeChainRelationShips` 只返回 `nodeId ∈ E` 的隧道 | `TestMySQLNodeExits` |
| R3 | 当入口配置了 E，`AddRule` 选择的隧道所在出口 ∉ E 时，系统应拒绝并提示「入口「A」不能使用出口「B」的隧道」，不下发 agent、不写库；直连规则不受影响 | `TestMySQLNodeExits` |
| R4 | 当入口配置了 E，`ModifyRule` 把隧道改为出口 ∉ E 的隧道时应同样拒绝；不改隧道（ChainId 为 0 或与当前相同）时不校验，已有规则可以照常改名 / 端口 / 目标 | `TestMySQLNodeExits` |
| R5 | 当 `SetNodeExits` 的 `ExitNodeIds` 为空时，系统应清除该入口的配置，恢复为不限制；非空时整体替换（去重） | `TestMySQLNodeExits` |
| R6 | 当 `SetNodeExits` 的入口不存在、出口不存在 / 不是出口节点（`nodeType != outbound`）、或出口是入口自身时，系统应报错且不改动原配置 | 单测 `TestNormalizeExitIDs` + `TestMySQLNodeExits` |
| R7 | 当非超级管理员（含无身份）调用 `ListNodeExits` / `SetNodeExits` 时，系统应返回 `permission deny`，不访问数据库 | 单测 `TestNodeExitsPermissions` |
| R8 | `ListNodeExits` 返回每个已配置入口的出口 ID（已删除的出口不返回）；某入口配置的出口全部被删除后视为未配置（不限制） | `TestMySQLNodeExits` |
| R9 | 当删除一个节点时，系统应同时删除它作为入口和作为出口的可选出口配置 | `TestMySQLNodeExits` |
| R10 | 节点页（超级管理员）：编辑节点对话框有「可选出口」多选（选项为其它出口节点，留空即全部出口），保存后生效；入口节点展开行显示「可选出口：全部（未限制）」或出口名称列表。非超级管理员看不到该项。规则页：编辑一条规则时，若当前隧道已不在可选范围内，下拉中仍显示当前隧道 | `make web-check` + `pnpm mock` 页面操作 |

## 接口变更

新增 `spec.Actions` 条目（均为 `From: Web`）：

```go
{Group: "node", Name: "ListNodeExits", From: Web, Req: req.EmptyReq{}, Resp: resp.ListNodeExitsResp{},
	View: Field("Nodes"),
	Doc:  "列出已配置可选出口的节点及其可选出口节点 ID（仅超级管理员）；未列出的节点不限制，可选全部出口。已删除的出口不返回。"},
{Group: "node", Name: "SetNodeExits", From: Web, Req: req.SetNodeExitsReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "设置节点上的规则可以使用哪些出口节点的隧道（仅超级管理员）：ExitNodeIds 整体替换，为空表示不限制。出口须为其它出口节点。只影响之后的新建规则 / 改隧道，已有规则不变。"},
```

修改已有条目的 `Doc`（行为变化，字段不变）：

- `node/ListNodeChainRelationShips`：「…；节点配置了可选出口时只返回落在这些出口上的隧道。」
- `rule/AddRule`、`rule/ModifyRule`（`From: Web`）：「…；隧道所在出口不在入口的可选出口内时拒绝。」

请求 / 响应结构体：

```go
// req
type SetNodeExitsReq struct {
	NodeId      int64   `json:"NodeId,required"`
	ExitNodeIds []int64 `json:"ExitNodeIds"` // 空 = 不限制
}

// resp
type NodeExitsVO struct {
	NodeId      int64
	ExitNodeIds []int64
}
type ListNodeExitsResp struct {
	Nodes []*NodeExitsVO
}
```

兼容性：

- 只新增 `From: Web` 的 action，修改的 `AddRule` / `ModifyRule` / `ListNodeChainRelationShips` 均为 `From: Web`，字段不变；
  `From: Controller` 的 `rule/AddRule`、`rule/ModifyRule`（agent 协议）不变，已部署 agent 不受影响。
- 新表为空时所有入口都不限制，升级后行为与升级前一致。
- 旧前端不调用新接口，照常工作（只是看不到配置入口）。

## 数据变更

新增表 `node_allowed_exits`，不经 gorm gen（与统计表相同的方式），控制面启动时 `CREATE TABLE IF NOT EXISTS`，
DDL 写在 `controller/pkg/model/node_exits.go`，并同步到 `controller/scripts/db_init.sql`：

```sql
CREATE TABLE IF NOT EXISTS node_allowed_exits (
  node_id      BIGINT      NOT NULL COMMENT '规则所在节点（入口）',
  exit_node_id BIGINT      NOT NULL COMMENT '允许使用其隧道的出口节点',
  created_at   DATETIME(3) NOT NULL,
  PRIMARY KEY (node_id, exit_node_id),
  KEY idx_nae_exit (exit_node_id)
) DEFAULT CHARSET = utf8mb4;
```

- 某入口没有行 = 不限制。不需要迁移数据，不需要 `make dal`。
- 建表失败不阻止启动（记错误日志）：此时 `SetNodeExits` / `ListNodeExits` 报错；没有表就不可能有配置，
  `ListNodeChainRelationShips`、`AddRule`、`ModifyRule` 按不限制处理（只认 MySQL 1146 表不存在）。其它读配置失败（连接断开等）
  返回错误，不静默放行，避免绕过限制。

## 设计

### 生效的可选出口

`allowedExits(ctx, nodeID) (set map[int64]bool, err)`：

```sql
SELECT a.exit_node_id FROM node_allowed_exits a
JOIN nodes n ON n.id = a.exit_node_id AND n.deleted_at IS NULL
WHERE a.node_id = ?
```

结果为空、或表不存在（MySQL 1146）时返回 `nil`（不限制）。纯函数 `exitAllowed(set, exitNodeID) bool`：`set == nil` 或 `set[exitNodeID]` 为真。
只 JOIN 未删除的出口，使「出口全部被删」与「未配置」一致（R8）；删除节点时同时清理配置（R9），JOIN 只是兜底。

### 生效点

| 位置 | 处理 |
| --- | --- |
| `listNodeChainRelationShips` | 原有结果按 `exitAllowed(set, chain.NodeID)` 过滤；同时 `Preload(Chain.Node)`，前端下拉 / 展开行显示出口名称（此前未预加载，名称为空） |
| `addRule` | `ChainId != 0` 且隧道存在时，校验隧道所在出口；不通过返回「入口「A」不能使用出口「B」的隧道（管理员已限制该入口的可选出口）」 |
| `modifyRule` | 仅在 `ChainId` 变化（`!= 0` 且不等于当前隧道）时校验，规则所在节点为入口 |
| `delNode` | 删除 `node_id = ID OR exit_node_id = ID` 的行；失败只记日志，不影响删除节点 |

限制对所有调用方生效（包括超级管理员）：它描述的是线路拓扑，超级管理员需要例外时修改配置即可。
隧道落在规则所在节点自身上的情况不额外处理（前端本来就不提供，后端保持原样）。

### SetNodeExits

1. `callerOf(c).superAdmin()`，否则 `permissionDenyError`。
2. 纯函数 `normalizeExitIDs(nodeID, ids) ([]int64, error)`：去重、排序；出现 `<= 0` 或等于 `nodeID` 时报错「不能把节点自身设为出口」/「出口节点 ID 无效」。
3. 入口节点须存在（未删除），否则「节点 N 不存在」；每个出口须存在且 `node_type = 'outbound'`，否则「出口节点 N 不存在或不是出口节点」。
4. 事务内：删除该入口的全部行，再批量插入新集合（空集合即只删除）。

### ListNodeExits

超级管理员校验后，查全部配置（同样 JOIN 未删除的出口与入口），按 `node_id` 聚合成 `[]NodeExitsVO`（按 NodeId 升序、出口 ID 升序）。

### 前端

- `api/index.ts`：`nodeApi.exits()`（ListNodeExits）、`nodeApi.setExits(NodeId, ExitNodeIds)`。
- `Nodes.vue`（仅 `user.isAdmin`）：
  - 页面加载 / 刷新时拉取 `ListNodeExits`，存为 `Map<nodeId, exitIds>`；失败时不显示该信息（旧控制面）。
  - 编辑节点对话框新增「可选出口」`NSelect multiple`，选项为除自身外的全部出口节点（`ListNodes PageNo=-1 nodeType=outbound`），
    占位「全部出口（不限制）」，说明文字「该节点上的规则只能选择这些出口上的隧道；留空不限制。已有规则不受影响。」
  - 保存：先 `EditNode`，可选出口有变化时再 `SetNodeExits`；随后刷新配置与展开行缓存。
  - 入口节点展开行第一行显示「可选出口：全部（未限制）」或「可选出口：A、B」，下面仍是可用隧道。
- `Rules.vue`：编辑规则时，若当前隧道不在拉取到的可选隧道里，在下拉中补一项当前隧道（标注「当前」），避免显示成数字 ID；
  链路预览同样取当前隧道（实现中发现预览只在拉取结果里找，会丢掉隧道这一跳）。
- `mock/server.mjs`：实现 `ListNodeExits` / `SetNodeExits`，`ListNodeChainRelationShips` 按配置过滤。

## 任务

- [x] T1 存储：`model/node_exits.go` 建表 DDL + `EnsureNodeExitTables`，启动时调用；`db_init.sql` 同步（验证：`go test ./pkg/model/`）
- [x] T2 接口：req / resp、spec 两个条目与三个 Doc、`normalizeExitIDs` / `exitAllowed` 纯函数、`listNodeExits` / `setNodeExits` handler、实现表登记（验证：`go test ./pkg/...`，`TestHandlersMatchSpec`、`TestNormalizeExitIDs`、`TestExitAllowed`、`TestNodeExitsPermissions`）
- [x] T3 生效点：`listNodeChainRelationShips` 过滤 + 预加载出口、`addRule` / `modifyRule` 校验、`delNode` 清理（验证：MySQL 集成测试 `TestMySQLNodeExits`）
- [x] T4 前端：`nodeApi`、`Nodes.vue` 对话框与展开行、`Rules.vue` 当前隧道兜底、mock（验证：`make web-check` + `pnpm mock` 页面操作）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

实现中的调整（不改变接口）：

- 表不存在时由「报错」改为「按不限制」：没有表就不可能有配置，报错只会让所有规则选不了隧道（见「数据变更」）。
- 规则编辑对话框的链路预览也要兜底当前隧道（见「设计 · 前端」）。

2026-12-08，`make check` 全绿（gen-check / vet / gofmt / go test / build / web typecheck / install.sh 112 项断言；本机未装 shellcheck，CI 执行）。MySQL 集成测试在本地 MySQL 8.0 容器执行：
`STANDER_TEST_DSN_ADDR=127.0.0.1:13320 go test -tags mysql -run MySQL ./pkg/service/`，`TestMySQLNodeExits` 及其余 MySQL 用例通过；
`TestMySQLExitNodeMigration` 失败（断言 `INSTANT_COLS > 0`，MySQL 8.0.29+ 恒为 0），在未改动的 HEAD 上同样失败，与本 spec 无关（0019 已记录）。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestExitAllowed`（nil 集合允许任意出口）；`TestMySQLNodeExits` 未配置时返回全部 3 条中转链、`ListNodeExits` 为空、经 jp 新建规则成功。 |
| R2 | 通过：`TestMySQLNodeExits` 配置 {hk, jp} 后入口 A 只返回 hk、jp 上的中转链，入口 B（未配置）仍返回全部；返回的中转链已预加载出口节点。 |
| R3 | 通过：`TestMySQLNodeExits` 经 sg 新建规则报「不能使用出口「sg」」，规则数与 agent 调用次数（假 agent）都不变；直连、经 hk、未配置入口经 sg 均成功。 |
| R4 | 通过：`TestMySQLNodeExits` 取消 jp 后，走 jp 的已有规则改名 / 改端口、带相同 ChainId 改目标都成功；改到 sg 被拒；改到 hk 成功，字段落库正确。 |
| R5 | 通过：`TestNormalizeExitIDs`（去重排序、nil / 空 = 不限制）；`TestMySQLNodeExits` 传 [jp, hk, hk] 存为 [hk, jp]，传空后恢复为全部且 `ListNodeExits` 为空。 |
| R6 | 通过：`TestNormalizeExitIDs`（自身、0、负数报错）；`TestMySQLNodeExits` 入口节点作出口、不存在的出口、自身、不存在的入口均报错，原配置 [hk] 不变。 |
| R7 | 通过：`TestNodeExitsPermissions`（普通用户与无身份调用两个接口均为 `permission deny`，不访问数据库）。 |
| R8 | 通过：`TestMySQLNodeExits` 入口 B 只配置 sg，sg 软删除（未清理配置）后 `ListNodeExits` 不返回、`allowedExits` 为 nil（不限制）。 |
| R9 | 通过：`TestMySQLNodeExits` 删除出口 hk 与入口 B 后，表中只剩 (A, jp)。另：表被删除后规则侧按不限制、两个配置接口报错、删除节点仍成功。 |
| R10 | 通过（mock，`MOCK_PORT=8140 pnpm mock` + vite）：超级管理员节点页展开入口行，上海显示「可选出口：全部（未限制）」+ 3 条隧道，广州（mock 预置仅香港）显示香港 + 2 条香港隧道；点「修改」打开编辑对话框，「可选出口」选项只有 3 个出口节点，选东京保存后展开行变为东京 + 东京-TLS。规则页编辑上海上走香港-TLS 的「API 网关」：隧道显示「香港-TLS · TLS · 香港-HKT-出口（当前）」，下拉为直连（禁用）/ 当前香港 / 东京，链路预览含香港-TLS；只改名保存成功。新建规则选上海，隧道下拉只有直连与东京-TLS。把当前角色改为普通用户后，编辑对话框没有「可选出口」，展开行只有「可用隧道」。浏览器控制台无警告 / 错误。 |

测试环境（2026-12-08，sha-ec19ee3）：控制面启动无建表错误；经 `/api/v1` 以超级管理员验证——
在 test-out 建临时隧道，未配置时 `ListNodeExits` 为空、test-in 可见该隧道（带出口名称）；新建无 agent 的临时出口节点并把 test-in 限制到它后，
test-in 隧道列表为空、经 test-out 隧道 `AddRule` 报「入口「test-in」不能使用出口「test-out」的隧道」且规则数不变，直连规则正常；
允许 test-out 后经隧道建规则成功，集群内访问 test-in:29022 经隧道拿到 stander-web 页面；再收紧后，已有规则改名（带相同 ChainId）成功、
转发不受影响，直连规则改到 test-out 隧道被拒；入口节点作出口 / 自身 / 不存在的入口报错，普通用户调用两个接口为 `permission deny`，配置未被改动；
删除临时出口节点后 `ListNodeExits` 为空、控制面无清理失败告警。临时规则 / 隧道 / 节点已全部删除。前端未在测试环境操作（页面已用 mock 验证）。

生产（2026-12-08，控制面与 web 升级到 sha-ec19ee3）：`kubectl diff` 只有两个镜像标签变化；滚动完成，`GetVersion` 为 sha-ec19ee3，
启动无建表错误，`ListNodeExits` 为空（未配置，行为与升级前一致）；9 个 agent 的 WebSocket 重连、`/api/v1/data` 上报返回 200，无 5xx；
web 资源含新页面。只做了只读检查，未在生产改任何配置。

生产待人工验证：用超级管理员在节点页给一个入口设置可选出口，确认新建规则的隧道下拉只剩这些出口、直接调用 `AddRule` 用其它出口的隧道被拒，
已有规则照常转发；清空配置后恢复全部。
