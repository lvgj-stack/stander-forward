# 0022 节点与隧道授权：控制台按角色授权节点和隧道

- 状态：已完成
- 负责人：
- 涉及模块：controller / web

## 背景

普通用户能用哪些节点、哪些隧道（中转链），全部取决于两张授权表，而控制台没有任何地方能修改它们：

- `user_role_node_mappings(user_id, role_code, node_id)`：`user_id` 行表示「本人的节点」（建节点时写入，可编辑 / 删除 / 在上面建隧道）；
  `role_code` 行表示「该角色可以选用」（`ListNodes` 默认场景、`visibleNodeIDs`，见 `controller/pkg/service/node.go`、`stats.go`）。
  超级管理员建节点时只会写一行 `role_code = SUPER_ADMIN`（`addNode`），而超级管理员本来就能看到全部节点，所以这行没有作用。
- `user_role_chain_mappings(user_id, role_code, chain_id)`：同样的语义，建隧道时只写创建者本人的 `user_id` 行（`addChain`）。
- `node_chain_mappings(node_id, chain_id)`：入口节点可以选哪些隧道。代码里**没有任何地方写入**，只在
  `listNodeChainRelationShips` 里取交集：入口可选隧道 =（本人 / 本角色授权的隧道 ∩ 该入口关联的隧道）∪ 本人创建的隧道，再按可选出口过滤（spec 0020）。

结果是：超级管理员每加一个节点或隧道，普通用户都看不到，只能直接改生产库。
2026-12-14 的实际案例：一个普通用户（角色 `USER`）选不了某个新入口，补了节点授权后又选不了一条 TLS 隧道，
先后在库里手动插入了 4 行节点授权、1 行隧道授权和 1 行 `node_chain_mappings`。

另外，后端对规则的校验也有缺口：`rule/AddRule` 不检查调用者能否使用该节点、该隧道，`rule/ModifyRule` 改隧道时也不检查隧道授权。
因此前端的授权过滤只是展示，直接调接口就能绕过。

## 目标与非目标

- 目标：
  - 超级管理员可以在控制台把**节点**授权给一个或多个角色：拥有该角色（当前角色）的用户可以在这个节点上建规则。
  - 超级管理员可以在控制台把**隧道**授权给一个或多个角色：拥有该角色的用户新建 / 编辑规则时可以选这条隧道。
  - 简化隧道候选的计算：不再要求 `node_chain_mappings` 关联，「入口可以走哪些出口」统一交给 spec 0020 的可选出口配置。
  - 后端校验 `AddRule` / `ModifyRule` 使用的节点和隧道确实对调用者可用，使授权真正生效。
- 非目标：
  - 不支持授权给单个用户：`user_id` 行保持「本人的资源（可编辑 / 删除）」的语义，不改变。需要单独授权时，新建一个角色。
  - 不做角色管理（新建 / 删除角色）：现有角色在 `role` 表中，本 spec 只读取。
  - 撤销授权不影响已有规则：已经建好的规则继续转发，也可以照常编辑（不改隧道时不校验），与 spec 0020 的处理方式一致。
  - 不删除 `node_chain_mappings` 表与旧数据，只是不再读取（后续单独清理）。
  - 不涉及 agent，不改任何 `From: Agent / Controller` 的协议。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当超级管理员调用 `SetNodeGrants` 为节点设置角色集合 G 时，系统应把该节点的角色授权整体替换为 G（去重）；G 为空时清除全部角色授权。`user_id` 行（本人的节点）和 `SUPER_ADMIN` 行保持不变 | 单测 `TestNormalizeGrantRoles` + MySQL 集成测试 `TestMySQLGrants` |
| R2 | 当节点授权给角色 R 后，当前角色为 R 的用户应在 `ListNodes`（默认场景）、流量 / 状态页（`visibleNodeIDs`）中看到该节点；撤销后不再看到，他在该节点上的已有规则不受影响 | `TestMySQLGrants` |
| R3 | 当 `SetNodeGrants` 的节点不存在、角色不存在、或角色为 `SUPER_ADMIN` 时，系统应报错且不改动原有授权 | `TestNormalizeGrantRoles` + `TestMySQLGrants` |
| R4 | `ListNodeGrants` 返回每个有角色授权的节点及其角色（不含 `SUPER_ADMIN` 行、不含已删除节点），按节点 ID 升序、角色按字母排序 | `TestMySQLGrants` |
| R5 | `SetChainGrants` / `ListChainGrants` 对隧道的行为与 R1、R3、R4 相同（`user_id` 行即隧道创建者，保持不变） | `TestMySQLGrants` |
| R6 | 当非超级管理员（含无身份）调用以上四个接口时，系统应返回 `permission deny`，不访问数据库 | 单测 `TestGrantPermissions` |
| R7 | `ListNodeChainRelationShips` 改为：超级管理员可见全部隧道；其他用户可见「授权给本人或当前角色的隧道 ∪ 本人创建的隧道」；之后照旧按入口的可选出口过滤，IEPL 入口照旧返回空。不再读取 `node_chain_mappings` | `TestMySQLGrants` |
| R8 | 当非超级管理员调用 `AddRule` 时，节点须对其可见（与 `visibleNodeIDs` 一致），隧道（若有）须在 R7 的候选范围内，否则返回 `permission deny`，不下发 agent、不写库 | `TestMySQLGrants` |
| R9 | 当非超级管理员调用 `ModifyRule` 把隧道改为另一条隧道时，新隧道须在 R7 的候选范围内，否则返回 `permission deny`；不改隧道时不校验 | `TestMySQLGrants` |
| R10 | 节点页（超级管理员）：编辑节点对话框有「授权角色」多选（选项为除 `SUPER_ADMIN` 外的全部角色，留空表示只有超级管理员和节点所有者可用），保存后生效；节点展开行显示「授权角色：USER、VIP」或「授权角色：无」。非超级管理员看不到这些信息 | `make web-check` + `pnpm mock` 页面操作 |
| R11 | 隧道页（超级管理员）：每行有「授权」操作，打开的对话框里用同样的多选设置角色；表格有「授权角色」列。非超级管理员看不到该列和该操作 | `make web-check` + `pnpm mock` 页面操作 |

## 接口变更

新增 `spec.Actions` 条目（均为 `From: Web`）：

```go
{Group: "node", Name: "ListNodeGrants", From: Web, Req: req.EmptyReq{}, Resp: resp.ListGrantsResp{},
	View: Field("Items"),
	Doc:  "列出节点的角色授权（仅超级管理员）：拥有这些角色的用户可以在节点上建规则。不含 SUPER_ADMIN 与已删除节点；未列出的节点没有角色授权。"},
{Group: "node", Name: "SetNodeGrants", From: Web, Req: req.SetGrantsReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "设置节点授权给哪些角色（仅超级管理员）：RoleCodes 整体替换，为空表示清除角色授权。不影响节点所有者，不影响已有规则。"},
{Group: "chain", Name: "ListChainGrants", From: Web, Req: req.EmptyReq{}, Resp: resp.ListGrantsResp{},
	View: Field("Items"),
	Doc:  "列出隧道的角色授权（仅超级管理员）：拥有这些角色的用户可以在规则中选用这条隧道。不含 SUPER_ADMIN 与已删除隧道。"},
{Group: "chain", Name: "SetChainGrants", From: Web, Req: req.SetGrantsReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "设置隧道授权给哪些角色（仅超级管理员）：RoleCodes 整体替换，为空表示清除角色授权。不影响隧道创建者，不影响已有规则。"},
```

修改已有条目的 `Doc`（行为变化，字段不变）：

- `node/ListNodeChainRelationShips`：「列出某个入口节点可用的中转链：超级管理员为全部，其他用户为授权给本人 / 当前角色或本人创建的中转链；IEPL 节点返回空；节点配置了可选出口时只返回落在这些出口上的中转链。」
- `rule/AddRule`（`From: Web`）：增加「非超级管理员只能使用自己可见的节点和可用的中转链」。
- `rule/ModifyRule`（`From: Web`）：增加「改中转链时，非超级管理员只能改为自己可用的中转链」。

请求 / 响应结构体（节点和隧道共用）：

```go
// req
type SetGrantsReq struct {
	ID        int64    `json:"ID,required"` // 节点 ID 或隧道 ID
	RoleCodes []string `json:"RoleCodes"`   // 空 = 清除角色授权
}

// resp
type GrantVO struct {
	ID        int64
	RoleCodes []string
}
type ListGrantsResp struct {
	Items []*GrantVO
}
```

兼容性：

- 只新增 `From: Web` 的 action；修改的 `AddRule` / `ModifyRule` / `ListNodeChainRelationShips` 均为 `From: Web`，字段不变。
  `From: Controller` 的规则 / 隧道协议不变，已部署 agent 不受影响。
- 旧前端不调用新接口，照常工作。
- **行为变化（需确认）**：去掉 `node_chain_mappings` 交集后，普通用户在**任何可见的入口**上都能看到授权给他的隧道（再按可选出口过滤），
  而不是只在关联过的入口上看到。按生产当前数据（2026-12-14），授权给 `USER` 的隧道只有一条；上线后，普通用户除了在原来关联的入口上，
  在其他没有限制出口的入口上也能选到它。如果不希望这样，上线前用 spec 0020 给这些入口配置可选出口。
- R8 / R9 收紧了接口：此前普通用户可以通过直接调用接口，使用没有授权的节点或隧道。上线前需要确认现有普通用户的规则都落在已授权的节点上，否则这些规则以后改隧道时会被拒（规则本身照常转发、照常编辑）。

## 数据变更

无。沿用 `user_role_node_mappings`、`user_role_chain_mappings`，不需要 `make dal`。
两张表都没有主键或唯一索引，`Set*Grants` 在事务内「删除该资源全部非 SUPER_ADMIN 的角色行 → 批量插入」，因此不会产生重复行。

## 设计

### 授权读写（`service/grants.go`）

- 纯函数 `normalizeGrantRoles(codes []string) ([]string, error)`：去掉首尾空白、去重、排序；空字符串或 `SUPER_ADMIN` 报错。
- 角色存在性：`SELECT code FROM role WHERE code IN ?`（`role` 表不经 gorm gen，用 `model.GetDb()` 原生查询），缺失的角色报「角色 X 不存在」。
- 节点 / 隧道须存在且未删除，否则报「节点 N 不存在」/「隧道 N 不存在」。
- 写入：事务内 `DELETE … WHERE node_id = ? AND user_id IS NULL AND role_code <> 'SUPER_ADMIN'`，再插入新集合（隧道表同理）。
- 读取：`SELECT m.node_id, m.role_code FROM user_role_node_mappings m JOIN nodes n ON n.id = m.node_id AND n.deleted_at IS NULL
  WHERE m.role_code IS NOT NULL AND m.role_code <> 'SUPER_ADMIN'`，按 ID 聚合并排序（隧道表同理）。

### 隧道候选（`chainCandidates(ctx, who) (all bool, ids []int64, err)`）

- 超级管理员：`all = true`。
- 其他用户：`user_role_chain_mappings` 中 `user_id = 本人 OR role_code = 当前角色` 的隧道 ID。
- `listNodeChainRelationShips` 用它代替原来的三次查询（不再读 `node_chain_mappings`），之后照旧 `Preload(Chain.Node)` 并按可选出口过滤。
- `addRule` / `modifyRule` 在选了隧道时用同一个函数校验，失败返回 `permissionDenyError`；顺序：先校验授权，再校验可选出口（`checkChainExit`）。
- `addRule` 的节点校验复用 `visibleNodeIDs`。

### 生效与边界

- 授权按**当前角色**生效（用户切换角色后看到的范围随之变化），这和现有 `ListNodes` / `ListChains` 的逻辑一致。
- 删除节点 / 隧道时，已有代码会删除对应的授权行（`delNode`、`delChain`），不需要改。
- `SUPER_ADMIN` 行既不显示也不修改：超级管理员本来就能看到全部节点和隧道，这些行只是历史遗留。

### 前端

- `api/index.ts`：`nodeApi.grants()` / `nodeApi.setGrants(ID, RoleCodes)`、`chainApi.grants()` / `chainApi.setGrants(ID, RoleCodes)`；角色选项沿用 `roleApi.all()`（`GET /role`，仅超级管理员），过滤掉 `SUPER_ADMIN`。
- `Nodes.vue`（仅 `user.isAdmin`）：加载时拉取 `ListNodeGrants`，存为 `Map<id, roleCodes>`（拉取失败时说明是旧控制面，不显示该信息，做法同 0020 的可选出口）。
  在编辑对话框的「可选出口」上方加「授权角色」多选，占位「不授权（仅超级管理员与所有者可用）」；保存时先 `EditNode`，授权有变化时再 `SetNodeGrants`。
  展开行在「可选出口」上方显示授权角色（显示角色名称，悬停显示 code）。出口节点原来不能展开，现在对超级管理员也可以展开，只显示授权角色。
- `Chains.vue`（仅 `user.isAdmin`）：加「授权角色」列，并在操作列加「授权」按钮，点开的对话框里只有一个角色多选，保存时调 `SetChainGrants`。
- `mock/server.mjs`：实现四个接口，`ListNodes` / `ListChains` / `ListNodeChainRelationShips` 按 mock 的当前角色和授权过滤；
  `/auth/current-role/switch/:code` 会真正切换 mock 的当前角色，用来预览普通用户看到的范围。
- 角色选项与名称的处理放在 `src/utils/grants.ts`，节点页和隧道页共用。

## 任务

- [x] T1 接口与读写：req / resp、spec 四个条目与三个 Doc、`normalizeGrantRoles`、`list*Grants` / `set*Grants` handler、实现表登记（验证：`go test ./pkg/...`，`TestHandlersMatchSpec`、`TestNormalizeGrantRoles`、`TestGrantPermissions`）
- [x] T2 生效点：`chainCandidates`，改写 `listNodeChainRelationShips`，`addRule` 的节点 / 隧道校验，`modifyRule` 的隧道校验（验证：MySQL 集成测试 `TestMySQLGrants`，并回归 `TestMySQLNodeExits`）
- [x] T3 前端：`api`、`Nodes.vue` 对话框与展开行、`Chains.vue` 列与授权对话框、mock（验证：`make web-check` + `pnpm mock` 页面操作）
- [x] T4 上线前检查：用只读 SQL 列出生产中普通用户在没有授权的节点上的规则、使用没有授权的隧道的规则，结果写入验收记录，并与用户确认
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

实现中的调整（不改变接口）：

- 节点页的出口节点对超级管理员也可以展开（只显示授权角色），否则出口节点的授权只能在编辑对话框里看到。
- 已有 MySQL 测试 `TestMySQLPauseResumeRule` 里，普通用户直接在未授权的节点上建规则，R8 收紧后会被拒。测试数据补了一行节点授权，断言不变。

2026-12-14，`make check` 全绿（gen-check / vet / gofmt / go test / build / web typecheck / install.sh 112 项断言；本机未装 shellcheck，由 CI 执行）。
MySQL 集成测试在本地 MySQL 8.0 容器里执行：`STANDER_TEST_DSN_ADDR=127.0.0.1:13322 go test -tags mysql -run MySQL ./pkg/service/`。
`TestMySQLGrants`、`TestMySQLNodeExits`、`TestMySQLPauseResumeRule` 等全部通过；`TestMySQLExitNodeMigration` 失败（MySQL 8.0.29+ 的 `INSTANT_COLS` 恒为 0），这是 spec 0019 / 0020 已记录的既有问题，与本 spec 无关。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestNormalizeGrantRoles`（去空白、去重、排序，nil / 空表示清除）；`TestMySQLGrants` 传 [USER, TEST_ACCOUNT, USER] 后存为 [TEST_ACCOUNT, USER]，再传 [USER] 时整体替换；entry 的 SUPER_ADMIN 行保留；jp 的所有者（user_id 行）在授权被设置、清除后仍能看到 jp。 |
| R2 | 通过：`TestMySQLGrants` 授权后 USER 与 TEST_ACCOUNT 两个角色在 `ListNodes` 里都能看到 entry，并核对了 `ListNodes` 与 `visibleNodeIDs` 结果一致；撤销 TEST_ACCOUNT 后该角色看不到 entry；撤销节点授权后，member 的已有规则照常修改。 |
| R3 | 通过：节点不存在、角色不存在、SUPER_ADMIN、空角色都报错，原有授权 [USER] 不变；`TestNormalizeGrantRoles` 覆盖空角色与 SUPER_ADMIN。 |
| R4 | 通过：`TestGroupGrants`（按 ID 聚合）；`TestMySQLGrants` 中，未授权时 `ListNodeGrants` 为空（SUPER_ADMIN 行不返回）；软删除节点 / 中转链后不再返回，对已删除节点设置授权报错。 |
| R5 | 通过：`TestMySQLGrants` 中转链授权的整体替换与去重、角色不存在、中转链不存在、清除角色授权后创建者仍可用。 |
| R6 | 通过：`TestGrantPermissions`（普通用户与无身份调用四个接口，均返回 `permission deny`，且不访问数据库）。 |
| R7 | 通过：`TestMySQLGrants` 全程没有写 `node_chain_mappings`。member 的候选在授权前只有本人创建的中转链，授权 via-hk 后变为 via-hk 加本人创建的；TEST_ACCOUNT 看不到；超级管理员看到全部 3 条；入口限制只走 hk 后，member 只剩 via-hk。`TestMySQLNodeExits` 回归通过。 |
| R8 | 通过：`TestMySQLGrants` 中，在未授权节点上建规则、使用未授权中转链、TEST_ACCOUNT 在已撤销的节点上建规则，均返回 `permission deny`，规则数和假 agent 的调用次数都不变；直连、已授权中转链、本人中转链、超级管理员任意组合都成功。 |
| R9 | 通过：`TestMySQLGrants` 中，member 把规则改到未授权的 via-jp 被拒，改到本人中转链成功；撤销节点与中转链授权后，带相同 ChainId 改名、改目标都成功，字段正确落库。 |
| R10 | 通过（mock：`MOCK_PORT=8141 node mock/server.mjs` + vite）：超级管理员身份下，节点页 5 个节点都可以展开；上海显示「授权角色：普通用户」、可选出口和 3 条隧道；东京（出口）只显示授权角色。编辑广州时，「授权角色」选项只有普通用户和测试账号（不含超级管理员）；选两项保存后提示「节点已更新」，`ListNodeGrants` 返回 [TEST_ACCOUNT, USER]，展开行同步更新。切到普通用户后只看到 3 个已授权节点，展开行只有「可用隧道」，没有授权和出口信息。 |
| R11 | 通过（mock）：超级管理员身份下，隧道页有「授权角色」列和「授权」按钮；给香港-TLS 授权普通用户后，该列显示「普通用户」。切到普通用户后没有该列，只列出已授权的东京-TLS 和香港-TLS。新建规则选广州（可选出口只有香港）时，隧道下拉只有直连和香港-TLS。浏览器控制台无警告 / 错误。 |

T4 上线前检查（2026-12-14，生产只读 SQL）：普通用户（角色 USER）现有 9 条未删除规则，其中 3 条走隧道。
节点全部在已授权范围内（user_id 行或 USER 角色行），隧道也全部在已授权范围内，因此 R8 / R9 收紧后现有规则不受影响。
另外，当前授权给 USER 的隧道只有一条。上线后，普通用户在没有限制出口的入口上也能选到它；如果不希望这样，需要给这些入口配置可选出口。

待环境验证：测试环境 / 生产上线后，用超级管理员在节点页、隧道页设置授权，确认普通用户的节点列表和隧道下拉随之变化，直接调用 `AddRule` 使用未授权的节点 / 隧道被拒，已有规则照常转发。
