# 0017 按机器查看流量分布（入口 / 出口）

- 状态：已完成
- 负责人：
- 涉及模块：controller（控制面）/ web

## 背景

spec 0011 之后，流量按「规则 × 小时」记在 `rule_traffic_hourly`，控制台只能按规则看流量。
运营方想知道**每台机器**跑了多少流量、这些流量来自哪些规则，现在区分不出来：

- 一条走隧道的规则同时经过入口机器和出口机器（隧道所在节点），但规则列表只显示一个流量数；
- 小时表每行带入口节点 `node_id`，可以按入口统计：spec 0015（与本 spec 并行开发、先合入 main）据此做了「流量统计」页，
  按入口节点 / 规则 + 日期范围查询，但只有入口维度，出口机器仍然看不到；
- 小时表**没有出口信息**。规则可以改隧道（`rule/ModifyRule` 可改 `ChainId`），用规则「当前」的隧道反推出口会把历史流量算错机器。

## 目标与非目标

- 目标：
  1. 落库时把每条规则当时的出口机器记进小时表，按机器汇总时入口、出口都能算准。
  2. 节点页显示每台机器近 24 小时的转发流量，点开能看到逐小时走势和各规则的占比，可以切换 24 小时 / 7 天 / 30 天。
  3. 上线时用规则当前的隧道补填已有小时数据的出口，上线当天就能看到最多 90 天（小时表的保留期）的历史。
- 非目标：
  - 不统计网卡流量（与 VPS 厂商账单对账），以后需要时另开 spec（agent 已上报网卡累计值，只改控制面即可）。
  - 不改计费口径：机器视图一律用原始字节，不乘倍率。
  - 不改 agent 与上报协议（`data/ReportStats` / `ReportNetworkTraffic` 不变）。
  - 仪表盘不加按机器的图表。

## 口径

- 一台机器的流量 = 它**作为入口**的规则流量（`node_id = 该机器`）+ 它**作为出口**的规则流量（`exit_node_id = 该机器`）。
- 走隧道的规则同时计入入口和出口两台机器，所以全部机器之和 ≥ 全部规则之和，这是预期行为，页面上要说明。
- 直连规则（没有隧道）只计入入口机器。
- 字节一律用 `raw_bytes`（原始，上下行合计）与 `up_bytes` / `down_bytes`（拆分）；不使用 `billed_bytes`。
- 上行 = 客户端 → 目标，下行 = 目标 → 客户端（沿用 spec 0011 的定义，出口机器也用这个方向，不按网卡方向翻转）。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当一批上报落库时，走隧道的规则对应的小时行应写入该隧道所在节点作为 `exit_node_id`；直连规则写 0 | 单测 `TestBuildStatsWrites`（补 exit 断言） |
| R2 | 当同一规则同一小时内改了隧道时，该小时行的 `exit_node_id` 应为最后一次上报时的出口（整小时归到新出口） | MySQL 集成测试 `TestMySQLNodeTraffic` |
| R3 | 当控制面在已有数据的库上启动、本副本新加了 `exit_node_id` 列时，应按规则当前隧道（含已软删除的规则 / 隧道）补填所有 `exit_node_id = 0` 的小时行；直连规则保持 0 | MySQL 集成测试 `TestMySQLExitNodeMigration` |
| R4 | 当新库启动时，`rule_traffic_hourly` 应直接带 `exit_node_id` 列和 `(exit_node_id, hour)` 索引，不触发回填；当已有库启动时，启动阶段只执行 INSTANT 加列，索引在后台建立 | 代码审查 + MySQL 集成测试（加列前后 `information_schema` 对比、`SHOW INDEX`） |
| R5 | 当加列失败（如权限不足）时，控制面应照常启动，流量上报照常落库计费（不写 `exit_node_id`），按机器的查询接口返回明确错误 | 单测（`hourlyRow` 写入列随开关变化）+ 代码审查 |
| R6 | 当调用 `stats/ListNodeTraffic` 时，应返回调用者可见的每个节点最近 N 小时（默认 24，最多 744）的入口 / 出口 / 合计流量（含上下行），没有流量的可见节点返回 0 | 单测 `TestMergeNodeTraffic` + MySQL 集成测试 |
| R7 | 当调用 `stats/GetNodeTraffic` 时，应返回该节点最近 N 小时逐小时序列（入口 + 出口合计，缺失小时补 0）与按规则的拆分（规则名、用户名、入口 / 出口、上下行、是否已删除），拆分按流量从大到小排序 | 单测 `TestMergeNodeTraffic` / `TestFillSeries` + MySQL 集成测试 |
| R8 | 当普通用户调用上述两个接口时，应只统计其本人规则的流量；节点不可见时 `GetNodeTraffic` 返回无权限 | MySQL 集成测试 `TestMySQLNodeTraffic` |
| R9 | 当打开节点页时，应在每个节点行显示近 24 小时流量（合计 + ↑↓），接口失败时显示「—」且不影响列表其它列 | `make web-check` + mock 页面 |
| R10 | 当点击节点行的流量时，应打开侧边详情：顶部合计（注明入口 / 出口各多少），可切换 24 小时 / 7 天 / 30 天；24 小时逐小时显示，7 / 30 天按天汇总显示；下方为规则拆分表（规则、用户、经过方式、流量、占比） | `make web-check` + mock 页面 |

## 接口变更

新增 `spec.Actions` 条目（均为 `From: Web`，不涉及 agent 协议）：

```go
{Group: "stats", Name: "ListNodeTraffic", From: Web, Req: req.ListNodeTrafficReq{}, Resp: resp.ListNodeTrafficResp{},
	View: Field("Nodes"),
	Doc:  "可见节点最近 N 小时（默认 24）的转发流量：作为入口 + 作为出口（隧道所在节点），原始字节；普通用户只含本人规则。"},
{Group: "stats", Name: "GetNodeTraffic", From: Web, Req: req.GetNodeTrafficReq{}, Resp: resp.GetNodeTrafficResp{},
	Doc: "某个节点最近 N 小时（默认 24）的逐小时流量（入口 + 出口合计，缺失补 0）与按规则的拆分；普通用户只含本人规则。"},
```

`GetNodeTraffic` 不设 `View`，前端拿到原样的 `{Points, Rules}`。

请求 / 响应结构体：

```go
// req
type ListNodeTrafficReq struct {
	Hours int `json:"Hours"` // 最近几小时，默认 24，最多 744
}
type GetNodeTrafficReq struct {
	NodeId int64 `json:"NodeId,required"`
	Hours  int   `json:"Hours"` // 同上
}

// resp
type NodeTrafficVO struct {
	NodeId               int64
	Up, Down, Raw        int64 // 合计 = 入口 + 出口
	EntryRaw, ExitRaw    int64 // 作为入口 / 作为出口的原始流量
}
type ListNodeTrafficResp struct {
	Nodes []NodeTrafficVO
}

type NodeRuleTrafficVO struct {
	RuleId        int64
	RuleName      string
	Deleted       bool   // 规则已删除（窗口内仍有流量）
	UserId        int32
	Username      string
	Role          string // entry / exit
	Up, Down, Raw int64
}
type GetNodeTrafficResp struct {
	Points []TrafficPoint      // 复用 0011 的 TrafficPoint；Billed 置 0（机器视图不用计费值）
	Rules  []NodeRuleTrafficVO // 按 Raw 降序
}
```

前端：`web/src/api/index.ts` 的 `statsApi` 加 `nodeTraffic(Hours)`、`node(NodeId, Hours)` 两个调用，`types.ts` 加对应类型。

兼容性：

- 只新增 Web 接口，不改已有接口的字段和语义；不影响已部署 agent。
- `stats/GetTrafficSeries` 的 `NodeId` 语义仍是「入口节点」，不改。

## 数据变更

`rule_traffic_hourly` 新增一列一个索引，**分两条语句**执行：

```sql
-- 启动时同步执行：MySQL 8.0.12+ 末尾加列走 INSTANT，只改元数据，与表大小无关
ALTER TABLE rule_traffic_hourly
  ADD COLUMN exit_node_id BIGINT NOT NULL DEFAULT 0 COMMENT '出口节点（隧道所在节点），直连为 0',
  ALGORITHM = INSTANT;
-- 后台执行（见设计「回填」）：在线建索引，不阻塞并发读写
ALTER TABLE rule_traffic_hourly ADD KEY idx_rth_exit_hour (exit_node_id, hour);
```

- 为什么分开：生产 MySQL 为 8.0.23、控制面单副本 `Recreate`、liveness 为 TCP 探测（约 60–80 秒端口不通即重启）。
  加列和加索引写在同一条 `ALTER` 里会让 MySQL 放弃 INSTANT 而重建整张表，表大时启动超时被杀、`ALTER` 回滚，可能反复重启。
  分开后启动阶段只做元数据变更，耗时与表大小无关。
- `model/stats.go` 的建表 DDL 与 `scripts/db_init.sql` 同步加上该列和索引（新库建表时直接带上，不走上面两条 `ALTER`）。
- **迁移位置**：不能放进 `model.Migrate` 的 `columnMigrations`——启动时 `Migrate` 先于 `EnsureStatsTables` 执行，新库上表还不存在。
  改为在 `EnsureStatsTables` 建表之后检查 `HasColumn("rule_traffic_hourly", "exit_node_id")`，缺列时执行加列语句；
  多副本并发时后到者收到 1060（Duplicate column）视为成功但不算本副本新加。`EnsureStatsTables` 返回「列是否可用」与「是否本副本新加」。
  `ALGORITHM = INSTANT` 不被支持时（MySQL < 8.0.12 等）语句直接报错，按 R5 降级，不会退化成重建表。
- 统计表不经 gorm gen，**不需要 `make dal`**。

## 设计

### 写入（`service/stats.go` + `stats_store.go`）

- `ruleInfo` 增加 `ExitNodeID`：`nodeRules` 已经 `Preload` 了隧道所在节点，取 `ch.NodeID` 即可；直连为 0。
- `hourlyRow` 增加 `ExitNodeID`，`buildStatsWrites` 原样带上。
- `upsertHourly`：列可用时插入 `exit_node_id`，`ON DUPLICATE KEY UPDATE exit_node_id = VALUES(exit_node_id)`（同一小时内改隧道，整小时归到最后的出口，R2）；
  列不可用时沿用现有 13 列 SQL，保证计费不受影响（R5）。用包级开关 `exitNodeReady atomic.Bool`，在 `Setup` 前由 `RunController` 设置，模式同 `planUsageReady`。

### 建索引与回填（只在本副本新加列时执行一次）

在 `service.Setup` 的后台 goroutine 里按顺序执行，不阻塞启动：

1. 建索引 `idx_rth_exit_hour`（重复索引错误 1061 视为成功）。失败只记日志，查询照常可用，只是按出口过滤时走 `idx_rth_hour` 扫描窗口内的行，慢一些。
2. 回填。按天分批（每批一个自然日的 `hour` 范围，命中 `idx_rth_hour`），避免长时间锁住小时表与并发的 `ReportStats` 冲突：

```sql
UPDATE rule_traffic_hourly h
JOIN rules r  ON r.id = h.rule_id
JOIN chains c ON c.id = r.chain_id
SET h.exit_node_id = c.node_id
WHERE h.exit_node_id = 0 AND h.hour >= ? AND h.hour < ?;
```

- 原生 SQL 不带 `deleted_at` 条件：已软删除的规则 / 隧道照样回填（历史流量要算到当时的机器上）。
- 只回填一次：回填中途进程退出，剩余的行保持 0（不重跑，否则会把「当时直连、后来才挂隧道」的行错算到出口）。
- 已知偏差：上线前改过隧道的规则，其历史流量全部算到当前隧道的出口（只在本 spec 说明，见「前端」）。

### 查询

`ListNodeTraffic`：

```sql
SELECT node_id AS node_id, 'entry' AS role, SUM(up_bytes), SUM(down_bytes), SUM(raw_bytes)
  FROM rule_traffic_hourly WHERE hour >= ? [AND user_id = ?] GROUP BY node_id
UNION ALL
SELECT exit_node_id, 'exit', SUM(up_bytes), SUM(down_bytes), SUM(raw_bytes)
  FROM rule_traffic_hourly WHERE hour >= ? AND exit_node_id <> 0 [AND user_id = ?] GROUP BY exit_node_id
```

纯函数 `mergeNodeTraffic(rows, visibleIDs)` 合并为 `NodeTrafficVO`：只保留可见节点（`visibleNodeIDs`，与 `ListNodeStatus` 一致），没有流量的可见节点补 0，按可见节点顺序输出。

`GetNodeTraffic`：

1. 节点必须在 `visibleNodeIDs(caller)` 中，否则 `permissionDenyError`。
2. 序列：`WHERE hour >= ? AND (node_id = ? OR exit_node_id = ?) [AND user_id = ?] GROUP BY hour`，用 `fillSeries` 补齐。
   入口与出口是同一台机器（隧道建在入口节点上）时，这一行在 `OR` 查询里只算一次，而在 `ListNodeTraffic` 里入口、出口各算一次——这种配置不常见，接受两处不一致并在代码注释里说明。
3. 拆分：同样的条件 `GROUP BY rule_id`，role 由 `node_id = ?` 判断（`entry`，否则 `exit`）；
   再用 `dal.Rule.Unscoped()` 取规则名与 `deleted_at`、`dal.User` 取用户名（规则或用户不存在时名字为空）。按 `Raw` 降序。

普通用户：所有查询都加 `user_id = 当前用户`（R8）。

`hoursOf` 复用（默认 24，最多 744）；小时表保留 90 天，30 天视图足够。

两个接口的时间窗口都是 `seriesFrom(now, hours)`：含当前小时在内的最近 `hours` 个整点（与 `GetTrafficSeries` 一致），
保证节点页列表的合计与详情一致。（实现时补充：规则页 `ListRuleStats` 的窗口是 `hourOf(now - hours)` 起，多一个整点，两页的「24h」可能有一小时的差异，不在本 spec 统一。）

### 前端（`web/src/views/Nodes.vue`）

- 新增「流量（近 24h）」列，**放在「类型」之后**（实现时调整：放在「网卡 / 连接」之后时，1440 宽屏幕上会被横向滚动挤出可视区）。
  样式与规则页流量列一致：合计 + 相对最大机器的比例条 + 次行 `↑ … ↓ …`；悬浮提示入口 / 出口各多少。
  行数据加载后调用 `statsApi.nodeTraffic(24)`，与 `loadStatus` 同时刷新；失败时整列显示「—」。
- 点击流量单元格打开 `NDrawer`（新组件 `NodeTrafficDrawer.vue`）：
  - 标题：节点名 + 类型；顶部合计「入口 X · 出口 Y」，附一行说明「经隧道的规则会同时计入入口和出口机器，所以各机器之和大于规则合计」；
  - `NRadioGroup` 切换 24 小时 / 7 天 / 30 天（Hours = 24 / 168 / 720），切换时重新请求 `GetNodeTraffic`；
  - 图：24 小时直接用 `HourlyChart`；7 / 30 天在前端按本地日期把逐小时点汇总成每天一个点再画。按天显示复用
    spec 0015 给 `HourlyChart` 加的 `daily`；本 spec 新增可选属性 `hideBilled`（提示框不显示计费值）。30 天窗口跨 31 个自然日，第一根柱只有半天；
  - 「补填按当前隧道」的偏差只写在本 spec，不在页面常驻说明（实现时调整：一次性迁移偏差，90 天后随小时表过期自然消失，常驻说明是噪音）；
  - 规则表：规则名（已删除的加灰色「已删除」标记）、用户、经过方式（入口 / 出口）、流量（合计 + ↑↓）、占比（该行 Raw / 节点合计 Raw）。
- `pnpm mock` 的 mock 数据补上两个新接口，便于页面验证。
- 与 spec 0015 / 0016 并存（合并 main 时补充）：节点页的运行状态改由 spec 0016 的实时订阅提供，本 spec 的流量列独立调用
  `ListNodeTraffic`，随列表刷新；入口节点的操作列还有 spec 0015 的「流量」按钮，跳到流量统计页按日期范围看入口。
  两者暂时并存：流量列点开是机器详情（入口 + 出口、最近 24 小时 / 7 / 30 天），流量统计页是入口 / 规则在任意日期范围的明细。
  是否把出口维度并入流量统计页、合并两个入口，留待后续决定。

### 错误与边界

- 列不可用（R5）时两个查询接口返回错误 `traffic by node is unavailable: column exit_node_id is missing`，节点页流量列显示「—」。
- 已删除的节点不在可见节点里，不展示（其历史流量仍在规则维度可见）。
- 控制面是单副本（`deploy/k8s/stander-controller.yaml`），升级窗口内旧进程写入的行 `exit_node_id` 为 0 且可能晚于回填，影响至多几分钟、同一小时内会被新进程的 `ON DUPLICATE` 覆盖，接受。

## 任务

- [x] T1 数据：`model/stats.go` 建表 DDL 与 `scripts/db_init.sql` 加 `exit_node_id` 列和索引；`EnsureStatsTables` 建表后 INSTANT 补列并返回（可用，本副本新加）；`RunController` 设置开关（验证：`go test ./pkg/model/ ./pkg/service/`）
- [x] T2 写入：`ruleInfo` / `hourlyRow` 加出口，`nodeRules` 取隧道节点，`upsertHourly` 按开关写列（验证：`TestBuildStatsWrites` 补出口断言）
- [x] T3 建索引与回填：`Setup` 后台先建 `idx_rth_exit_hour`，再按天分批回填（验证：MySQL 集成测试 `TestMySQLExitNodeMigration`，用旧版建表 DDL 造数据后启动迁移）
- [x] T4 查询接口：spec 登记 `stats/ListNodeTraffic`、`stats/GetNodeTraffic`，req / resp、handler、实现表；纯函数 `mergeNodeTraffic` 单测；MySQL 集成测试覆盖 R2 / R3 / R6–R8（验证：`go test ./pkg/...`，`go test -tags mysql -run MySQL ./pkg/service/`）
- [x] T5 前端：`statsApi` 两个调用与类型；节点页流量列；`NodeTrafficDrawer.vue`（时间切换、图、规则表）；mock 数据（验证：`make web-check` + `pnpm mock` 逐项检查 R9 / R10）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

`make vet test build web-check script-check` 全绿（本机未装 shellcheck，CI 会执行）。`gen-check` 用 `git diff` 比较工作区与暂存区，
生成物未提交前必然报 diff；已用「再次 `make gen` 前后文件哈希一致」确认生成物最新，提交后 CI 的 `gen-check` 应通过。

MySQL 集成测试在与生产同版本的 **MySQL 8.0.23** 容器上运行：
`STANDER_TEST_DSN_ADDR=127.0.0.1:13316 go test -tags mysql -count=1 -run MySQL ./pkg/service/`，全部通过（含 0011 / 0013 / 0014 原有用例）。

| # | 结果 |
| --- | --- |
| R1 | `TestBuildStatsWrites`：经隧道的规则写出口节点 7，直连为 0，旧接口路径同样带出口 |
| R2 | `TestMySQLNodeTraffic`：同一小时内把规则改到隧道 Y 后再上报，该小时 1200 字节整体归到 Y，X 只剩另一条规则的 500 |
| R3 | `TestMySQLExitNodeMigration`：旧表跨 80 天 / 3 天 / 1 小时前的数据回填 7 行，已软删除的规则 + 隧道也回填到当时的出口，直连规则保持 0 |
| R4 | 新库：`setupMySQL` 两次 `EnsureStatsTables` 均为「可用、非新加」；`TestAddExitNodeColumnIsInstant` 保证启动语句是单独的 INSTANT 加列。已有库：`TestMySQLExitNodeMigration` 断言启动后索引尚不存在、`INNODB_TABLES.INSTANT_COLS > 0`（8.0.23 上确实走 INSTANT），后台 `EnsureExitNodeIndex` 后索引存在、重复执行成功。手工确认：8.0.23 上把加列与加索引写在同一条 `ALGORITHM = INSTANT` 语句里会报 1845 而不是退化成重建表 |
| R5 | `TestHourlyUpsertSQL`（列开关决定是否写 `exit_node_id`，占位符与参数一致）；`TestMySQLExitNodeMigration`：缺列时上报成功、规则计费 20（倍率 1 + 1），`ListNodeTraffic` 返回 `errNodeTrafficUnavailable` |
| R6 | `TestMergeNodeTraffic`；`TestMySQLNodeTraffic`：超管 4 台机器（入口 A 1400、出口 X 1500、无流量的 Y 为 0），上下行拆分正确 |
| R7 | `TestNodeRuleBreakdown` / `TestSeriesFrom` / `TestSeriesFilterMachine`；`TestMySQLNodeTraffic`：出口 X 的 3 小时序列末点 1500、计费为 0、拆分按流量降序带用户名；入口 A 的 24 点序列；删除规则后拆分里带「已删除」 |
| R8 | `TestMySQLNodeTraffic`：普通用户只看到可见的 A / X 且只含本人规则（A 400、X 500），查看不可见的 B 返回无权限 |
| R9 | `pnpm mock` + 浏览器（1440 宽）：「类型」后显示近 24h 合计、比例条、↑↓，无流量机器显示「0 B · 暂无流量」。接口失败显示「—」的分支只做了代码审查，未在页面上触发 |
| R10 | `pnpm mock` + 浏览器：点击流量打开侧栏，入口 / 出口合计、24 小时逐小时图、7 / 30 天按天图、规则表（已删除标记、经过方式、占比）均正确；390 宽时侧栏占满屏、表格在侧栏内横向滚动，页面无横向滚动；控制台无报错 |

环境验证（2026-12-07，sha-c309e1c）：

1. 测试环境：控制面启动约 1 秒后依次输出 `[stats] index idx_rth_exit_hour ready in 345ms`、`backfilled exit node for 0 hourly rows`
   （测试库没有经隧道的流量）。临时在 test-out 建隧道、test-in 建经该隧道的规则，集群内发 10 次 HTTP 请求：
   小时行 `node_id=132, exit_node_id=133`；`ListNodeTraffic` 中 test-out `ExitRaw=11650`、test-in 计入入口；
   `GetNodeTraffic(133, 168h)` 168 个点、拆分为该规则 `Role=exit`；不可见用户 `ListNodeTraffic` 为空、`GetNodeTraffic` 无权限。验证后已删除临时规则与隧道。
2. 生产：发布前 MySQL 8.0.23，`stander_forward` 有 ALTER / INDEX 权限，小时表 38 行；先做了一次全量备份（k8s-02 `/var/backups/mysql/20261207-135556`）。
   `kubectl apply -k deploy/k8s` 后控制面 4 秒就绪，`index idx_rth_exit_hour ready in 49ms`、`backfilled exit node for 15 hourly rows in 82ms`，8 个 agent 全部重连 WebSocket。
   回填核对：15 行经隧道的行全部等于规则当前隧道的节点，23 行直连保持 0。
3. 生产口径核对（R6 / R7）：`ListNodeTraffic` 8 台机器的入口 / 出口与按 `node_id` / `exit_node_id` 手写 SQL 汇总逐项一致
   （节点 110 同时是入口 566 MB、出口 932 MB）；`GetNodeTraffic(110)` 24 点之和 = 列表合计、计费为 0，拆分按流量降序且带「已删除」标记；
   发布后上报正常落库，无报错。
4. 未在真实环境验证：普通用户（有授权节点）登录后的页面效果（R8 由 MySQL 集成测试覆盖）；节点页 / 侧栏的浏览器效果（R9 / R10 在 mock 下验证，测试与生产的前端产物已确认包含新接口）。
