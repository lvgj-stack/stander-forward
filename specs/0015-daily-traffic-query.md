# 0015 按天查询流量：入口节点 / 规则 + 日期范围

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller / web / docs

## 背景

想知道「某个入口节点某一天跑了多少流量」，现在查不到：

- 数据其实有：spec 0011 的小时表 `rule_traffic_hourly` 按「规则 × 整点」存上下行 / 原始 / 计费流量与连接数，
  `node_id` 就是规则的入口节点（规则的入口创建后不可改，`ModifyRuleReq` 没有 `NodeId`），有 `(node_id, hour)` 索引，保留 90 天。
- 接口不够用：`stats/GetTrafficSeries` 能按 `NodeId` / `RuleId` 过滤，但时间只有 `Hours`（以当前时刻往前，最多 744 小时 = 31 天），
  不能指定起止时间；`stats/ListRuleStats` 同样只有 `Hours`，也不能按入口过滤。
- 前端没有入口：`GetTrafficSeries` 只在概览页以 `{ Hours: 24 }` 调用（全部规则近 24 小时），没有选入口、选日期的地方。
- 只能连库手写 SQL，且要自己处理时区（控制面 `TZ=UTC`，`hour` 存的是 UTC 整点）。

## 目标与非目标

- 目标：
  - `GetTrafficSeries` 支持指定时间段（`From` / `To`），最长 90 天（与小时表保留期一致）；
  - `ListRuleStats` 支持同样的时间段，并能按入口节点过滤，用于「这一天这个入口上各规则各跑了多少」；
  - 新增「流量统计」页：选入口节点 / 规则 / 日期范围，按**浏览器本地时区的自然日**看汇总、逐日明细、单日逐小时图和按规则明细；
  - 节点页每行加「流量」入口，直达该入口的流量统计。
- 非目标：
  - 不改小时表结构、不新增按天的汇总表（90 天 × 规则数的小时行直接聚合足够快，且按小时聚合才能按任意整点时区切日）；
  - 不改 `user_daily_traffic` 与概览页「近 30 天流量」（按控制面时区即 UTC 切日，见「遗留问题」）；
  - 不做 CSV / Excel 导出、不做按用户维度的流量统计页；
  - 不改 `Hours` 模式的现有行为（包括 `ListRuleStats` 默认模式的起点算法）；
  - 不涉及 agent 与上报协议。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 `GetTrafficSeries` 带 `From > 0` 时，应返回从 `From` 向下取整的整点起、到 `To` 向上取整的整点止（不含）的逐小时点，缺失的小时补 0；`To` 为 0 或晚于「当前小时 + 1h」时截到「当前小时 + 1h」（即包含当前未结束的小时）；`From`、`To` 都为 0 时行为与改动前完全一致 | 单测 `TestSeriesRange`、`TestMySQLTrafficRange` |
| R2 | 当 `From` / `To` 为负、只传 `To` 不传 `From`、`To != 0 && To <= From`、或截断后跨度超过 90 天（2160 小时）时，应返回错误「查询时间段不合法」/「查询范围不能超过 90 天」；`From` 晚于当前小时末尾时应返回空 `Points`（不报错） | 单测 `TestSeriesRange` |
| R3 | 当时间段与 `NodeId` / `RuleId` 组合时，只统计该入口 / 该规则在时间段内的小时行；`To` 所在整点不计入；普通用户只含本人规则（`RuleId` 不是本人的返回无权限，与现状一致） | `TestMySQLTrafficRange` |
| R4 | 当 `ListRuleStats` 带 `From` / `To` 时，各规则的流量 / 连接汇总只含该时间段（区间规则同 R1 / R2）；带 `NodeId` 时只返回入口为该节点的可见规则；两者都不带时行为与改动前一致 | `TestMySQLTrafficRange` |
| R5 | 当在「流量统计」页选择入口节点（可选）、规则（可选，选项随入口过滤）和日期范围后，应按浏览器本地时区的自然日展示：区间汇总（上行 / 下行 / 计费 / 原始 / 新建连接 / 建连失败率）、图表（选单日时为该天逐小时图，多日时为逐日图，均为上行 / 下行堆叠柱 + 新建连接折线）、逐日明细表（仅多日）、按规则明细表（未选具体规则时显示；含「已删除的规则」差额行） | `make web-check` + mock 页面操作 |
| R6 | 当点击逐日明细的某一天时，日期范围应切换为该天；日期选择不能选未来日期和 90 天前的日期，所选跨度超过 90 天时提示「最多查询 90 天」且不发请求；提供「今天 / 昨天 / 近 7 天 / 近 30 天 / 本月 / 上月」快捷选项 | mock 页面操作 |
| R7 | 当筛选条件变化时，应同步到 URL（`?node=&rule=&from=YYYY-MM-DD&to=YYYY-MM-DD`），刷新或打开带参数的链接时恢复条件；无参数时默认全部入口、近 7 天（含今天） | mock 页面操作 |
| R8 | 当在节点页点击某节点的「流量」时，应打开流量统计页并选中该入口节点、日期为近 7 天 | mock 页面操作 |
| R9 | 当用同一入口、同一时间段查询时，汇总 = 逐日明细合计 = 按规则明细合计（含差额行），且与按 UTC 手写 SQL（时间段换算为对应 UTC 整点）的结果一致 | 测试环境手工核对 |

## 接口变更

`spec.Actions` 条目不变（Group / Name / From / Req / Resp / View 均不变），只更新 Doc：

```go
{Group: "stats", Name: "GetTrafficSeries", From: Web, Req: req.GetTrafficSeriesReq{}, Resp: resp.GetTrafficSeriesResp{},
	View: Field("Points"),
	Doc:  "逐小时的上下行 / 计费流量与连接统计，缺失的小时补 0：默认最近 N 小时（默认 24，最多 744）；传 From（Unix 秒）时为 [From, To) 时间段（按整点取整，To 默认 / 最晚到当前小时，最长 90 天）。可按规则或入口节点过滤，普通用户只含本人规则。"},
{Group: "stats", Name: "ListRuleStats", From: Web, Req: req.ListRuleStatsReq{}, Resp: resp.ListRuleStatsResp{},
	View: Field("Rules"),
	Doc:  "可见规则在最近 N 小时（默认 24）或 [From, To) 时间段内的流量 / 连接汇总，以及活跃连接、UDP 会话与实时速率；可按入口节点过滤。"},
```

请求结构体新增字段（全部可选，零值表示沿用原行为）：

```go
type GetTrafficSeriesReq struct {
	RuleId int64 `json:"RuleId"` // 非 0 时只看该规则
	NodeId int64 `json:"NodeId"` // 非 0 时只看该入口节点上的规则
	Hours  int   `json:"Hours"`  // 最近几小时，默认 24，最多 744（31 天）；From > 0 时忽略
	From   int64 `json:"From"`   // 时间段起点（Unix 秒，含），向下取整到整点；0 表示按 Hours
	To     int64 `json:"To"`     // 时间段终点（Unix 秒，不含），向上取整到整点；0 或晚于当前小时末尾时取当前小时末尾
}

type ListRuleStatsReq struct {
	Hours  int   `json:"Hours"`  // 汇总最近几小时，默认 24，最多 744；From > 0 时忽略
	NodeId int64 `json:"NodeId"` // 非 0 时只返回入口为该节点的规则
	From   int64 `json:"From"`   // 同 GetTrafficSeriesReq
	To     int64 `json:"To"`
}
```

响应结构体不变。

兼容性：只新增可选字段，前端现有调用（概览页 `series({ Hours: 24 })`、规则页 `rules(24)`）不受影响；两个 action 都是 `From: Web`，不涉及已部署 agent 的协议。

## 数据变更

无。查询走现有索引：按入口为 `idx_rth_node_hour (node_id, hour)`，普通用户为 `idx_rth_user_hour (user_id, hour)`，按规则为主键 `(rule_id, hour)`。

## 设计

### 后端

- 新增纯函数 `seriesRange(hours int, from, to int64, now time.Time) (start time.Time, n int, err error)`（`stats.go`），统一算出起点整点和小时数：
  - `from == 0 && to == 0`：`n = hoursOf(hours)`，`start = hourOf(now) - (n-1)h`（与现状一致）；
  - `from <= 0 || to < 0 || (to != 0 && to <= from)`：返回「查询时间段不合法」（只传 `To` 也算不合法，避免被静默忽略）；
  - 否则 `start = hourOf(from)`，`limit = hourOf(now) + 1h`，`end = to == 0 ? limit : ceilHour(to)`，`end` 超过 `limit` 时取 `limit`；
    `end <= start` 时 `n = 0`；`end - start > 2160h` 时返回「查询范围不能超过 90 天」；`n = (end - start) / 1h`。
  - `ceilHour`：已是整点则不变，否则取下一个整点（按 `time.Local`，同 `hourOf`）。
- `seriesFilter` 增加 `To time.Time`，`querySeries` 追加 `hour < ?`；`getTrafficSeries` 改为用 `seriesRange` 的结果，`To = start + n·h`，`n == 0` 时直接返回空 `Points`。
- `listRuleStats`：
  - `NodeId != 0` 时在可见规则查询上追加 `node_id = ?`；
  - `From` / `To` 任一非 0 时用 `seriesRange` 得到 `[start, end)`；否则保持现有起点算法（`hourOf(now - hours)`），`end` 不设上界；
  - `queryRuleSums` 增加可选上界参数（零值表示不限）。
- 时区：后端只按整点取整，不关心「天」。前端传的是本地零点的 Unix 秒，只要浏览器时区是整点偏移（中国为 UTC+8），本地日界线正好落在整点上，结果精确。
- 精度：小时桶按上报时刻归档（agent 每 60 秒上报一次），整点前最后约一分钟的流量可能计入下一小时，所以日界线处有最多一个上报周期的误差，与现有统计口径一致，不额外处理。
- 权限：与现状一致——非超管始终附加 `user_id = 本人`；`RuleId` 非本人返回无权限；`NodeId` 不校验节点权限（只会查到本人在该节点上的规则，不泄露他人数据）。

### 前端

- `web/src/api/index.ts`：`statsApi.series` 参数加 `From` / `To`；`statsApi.rules` 改为接收对象 `{ Hours?, NodeId?, From?, To? }`，同步改规则页调用。
- 新页面 `web/src/views/Traffic.vue`，路由 `{ path: '/traffic', name: 'traffic', meta: { title: '流量统计', icon: 'chart', group: '总览' } }`（放在「概览」之后），`AppIcon` 增加 `chart`（`@vicons/tabler` 的 `ChartBar`）。
- 工具栏：
  - 入口节点下拉（`ListNodes` PageNo=-1 中的 inbound，可搜索、可清空 = 全部入口）；
  - 规则下拉（`ListRules` PageNo=-1，按已选入口过滤，可搜索、可清空 = 全部规则；切换入口时若已选规则不属于该入口则清空）；
  - 日期范围 `NDatePicker type="daterange"`：禁用今天之后与 89 天前之前的日期；快捷选项今天 / 昨天 / 近 7 天 / 近 30 天 / 本月 / 上月；跨度超过 90 天时提示且不请求。
  - 请求参数：`From = dayjs(开始日).startOf('day').unix()`，`To = dayjs(结束日).add(1, 'day').startOf('day').unix()`。
- 数据：并行请求 `series({ NodeId, RuleId, From, To })` 与（未选具体规则时）`rules({ NodeId, From, To })`；规则名称取自已加载的规则列表。
  逐小时点按 `dayjs(p.Time).format('YYYY-MM-DD')` 归到本地自然日，今天只到当前小时。
- 展示：
  - 汇总读数：上行、下行、计费流量、原始流量、新建连接、建连失败率（复用 `failRate`、`formatBytes`）；
  - 图表：单日用 `HourlyChart`（该天逐小时，今天只到当前小时）；多日也用 `HourlyChart`，传入按天汇总的点并加 prop `daily`（只改坐标与提示的时间格式）。
    （实现时调整：原计划多日用 `TrafficChart` 画逐日计费流量并给它加 `highlightLast`。改用 `HourlyChart` 后单日 / 多日的图表维度一致——
    上下行、未拆分、新建连接——也不用处理 `TrafficChart`「最后一根是今天」的语义，概览页不受影响。）
  - 逐日明细表（仅多日；单日只有一行，与汇总重复）：日期、上行、下行、原始、计费、新建连接、失败率，倒序，超过 20 行分页；点行切换到该天；
  - 按规则明细表（未选具体规则时）：规则名（含入口与端口）、上行、下行、计费、新建连接，按计费降序，只列有流量的规则；
    区间原始流量合计减去各规则原始流量之和大于 0 时，末尾加一行「已删除的规则」（小时表保留了已删除规则的数据，而 `ListRuleStats` 只返回现存规则）。
  - 空状态：「该时间段没有流量」。
- URL 同步：条件变化时 `router.replace` 写入 query；挂载时从 query 读取（非法值忽略，回到默认）。
- 节点页（`Nodes.vue`）操作列增加「流量」按钮（仅入口节点；出口节点上没有规则）：`router.push({ name: 'traffic', query: { node: r.id } })`；操作列加宽 70px，表格 `scroll-x` 同步加 70，其余列宽度不变。
- 窄屏：工具栏控件换行；表格在卡片内横向滚动，页面本身不出现横向滚动。
- `web/mock/server.mjs`：`GetTrafficSeries` 支持 `From` / `To`（生成 `[From, min(To, 当前小时末尾))` 的逐小时点，按小时确定性生成），`ListRuleStats` 支持 `NodeId` 与时间段；
  入口 / 全部序列由各规则序列逐点相加，并留 8% 给「已删除的规则」（记在入口 1），保证与按规则汇总严格一致。另加 `MOCK_PORT` 环境变量（默认仍为 8123），方便多个工作区同时预览。

### 遗留问题（不在本 spec 修改）

- 概览页「近 30 天流量」来自 `user_daily_traffic`，按控制面时区（生产为 UTC）切日，与本页按本地自然日统计的同一天数字会不同（中国时区相差 8 小时的归属）。
  若要统一，需要改为从小时表聚合或给控制面设置时区，另议。
- `ListRuleStats` 默认模式的起点是 `hourOf(now - hours)`，比 `GetTrafficSeries` 多包含一个整点（规则页「近 24 小时」实际是 24–25 小时），本 spec 不改。

## 任务

- [x] T1 后端：`GetTrafficSeriesReq` / `ListRuleStatsReq` 新字段；`seriesRange`、`ceilHour` 纯函数与表驱动单测 `TestSeriesRange`；`querySeries` 上界；`getTrafficSeries` 改用 `seriesRange`（验证：`cd controller && go test ./pkg/service/...`）
- [x] T2 后端：`listRuleStats` 支持 `NodeId` 与时间段、`queryRuleSums` 上界；更新两个 action 的 Doc（验证：`go test ./pkg/...`）
- [x] T3 MySQL 集成测试 `TestMySQLTrafficRange`（`-tags mysql`）：跨多天、两个入口、两个用户、一条已删除规则的小时数据，覆盖 R1、R3、R4（验证：按 `stats_mysql_test.go` 头部说明起 MySQL 后运行）
- [x] T4 前端：`statsApi` 参数与规则页调用、`HourlyChart` 的 `daily`、`Traffic.vue` 页面、路由与图标、节点页「流量」入口、mock（验证：`make web-check` + mock 页面操作 R5–R8，含 390px 宽度）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引（R9 待测试环境核对，见验收记录）

## 验收记录

- R1、R2：`TestSeriesRange` 18 个子用例通过（默认 / Hours 模式不变、整点取整、To 缺省与超出当前小时截断、未来区间为空、恰好 90 天通过、超 90 天报错、截断后不超 90 天通过、只传 To / 负值 / To ≤ From 报错）。
- R1、R3、R4：`TestMySQLTrafficRange`（`go test -tags mysql`，MySQL 8.0 容器）通过：一天恰好 24 个点、前一天最后一小时与 To 所在整点不计入；
  按入口（含已删除规则的小时数据）、按规则、普通用户只含本人、未对齐的 To 向上取整、带 From 时忽略 Hours；`ListRuleStats` 的时间段 + 入口过滤、跨两天汇总、默认模式加入口过滤；只传 To 报错。
  `TestMySQLStats` 等其余 MySQL 用例仍通过（Hours 模式行为不变）。
  变异验证：去掉 `queryRuleSums` 的上界后，`admin node A day1`、`user3 node A day1` 两个断言失败（`GetTrafficSeries` 有 `fillSeries` 兜底截断，上界主要用于减少扫描）。
- R5–R8：`make web-check` 通过；mock 后端 + vite 页面操作（1440px、390px，亮色 / 暗色）：
  - 默认（无参数）为全部入口、近 7 天，多日图 7 根柱，逐日明细 7 行，按规则明细末尾有「已删除的规则」差额行；
  - 点逐日明细 12-05 → 切到单日，24 小时逐小时图，汇总与该行一致，逐日明细隐藏，URL 变为 `?from=2026-12-05&to=2026-12-05`；
  - 选入口「广州-移动-入口」→ URL 带 `node=2`，汇总 = 两条规则之和（计费 6.96 GB + 3.77 GB = 10.73 GB），无差额行；
  - 打开 `?node=1&rule=1&from=2026-12-03&to=2026-12-04` → 条件全部恢复、按规则明细隐藏；再切到入口 2 → 规则被清空；
  - 打开 `?node=abc&rule=-3&from=2020-01-01&to=2026-13-40` → 回到默认条件；
  - 日期选择：今天之后与 2026-09-09 之前（89 天前）不可选，快捷选项齐全，点「昨天」切到 12-06；`?from=2026-09-09&to=2026-12-07`（90 天）正常查询，逐日明细分页；
    「最多查询 90 天」提示是防御性分支——禁选日期与 URL 校验已经让跨度不可能超过 90 天；
  - 「重置」回到默认并清空 URL 参数；
  - 节点页只有入口节点有「流量」按钮，点击后打开 `?node=2`、近 7 天；
  - 390px 下筛选控件纵向排列，表格在卡片内横向滚动，页面无横向滚动；控制台无错误 / 警告。
- R9：**待测试环境验证**。部署后在流量统计页选一个入口节点和过去的某一天 D（浏览器为 UTC+8），核对：
  1. 汇总 = 逐日明细合计（选含 D 的多日范围时 D 那一行）= 按规则明细合计（含差额行）；
  2. 与 SQL 一致：`SELECT SUM(up_bytes), SUM(down_bytes), SUM(raw_bytes), SUM(billed_bytes) FROM rule_traffic_hourly WHERE node_id = ? AND hour >= 'D-1 16:00:00' AND hour < 'D 16:00:00'`。
- `make gen && make check` 全绿（本机未安装 shellcheck，该步跳过，由 CI 执行）。注意 `gen-check` 比较的是工作区与暂存区，本地跑之前需先 `git add` 生成物。
