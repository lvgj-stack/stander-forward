# 0018 规则页按时间范围展示流量

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller / web / docs

## 背景

转发规则页的「流量」列现在固定两种口径，看不了「某段时间」：

- 大数字是 `rules.traffic`——规则创建以来的累计计费流量（每次上报 `UPDATE rules SET traffic = traffic + billed`），表头排序（`OrderBy=traffic`）也按它；
- 第二行与悬浮提示是 `stats/ListRuleStats` 以 `{ Hours: 24 }` 取的近 24 小时汇总（默认模式起点是 `hourOf(now - 24h)`，实际覆盖 24–25 个整点，spec 0015 遗留问题）。

想知道「这周哪条规则跑得最多」「昨天各规则各多少」，只能去流量统计页（spec 0015）一条条按规则查，规则页上既不能换时间段，也不能按某段时间的流量排序。

数据都有：小时表 `rule_traffic_hourly` 保留 90 天，`ListRuleStats` 已支持 `[From, To)` 时间段（spec 0015），缺的是规则页的时间段选择，以及「按时间段流量排序」的分页查询。

## 目标与非目标

- 目标：
  - 规则页加时间范围选择（近 24 小时默认、今天、昨天、近 7 天、近 30 天、本月、上月、自定义日期，最长 90 天）；
  - 「流量」列的大数字、进度条、第二行和悬浮提示都改为所选时间段；累计计费流量挪到悬浮提示；
  - 点「流量」表头按所选时间段的计费流量排序（服务端分页排序）。
- 非目标：
  - 不改 `rules.traffic` 的累计口径与上报落库；
  - 不改流量统计页、节点页、概览页；
  - 时间范围选择不同步到 URL、不持久化（刷新后回到近 24 小时）；
  - 页面不再提供按累计流量排序（接口仍支持 `OrderBy=traffic`，行为不变）；
  - 不涉及 agent 与上报协议。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 `ListRules` 的 `OrderBy` 为 `range_traffic` 时，应按 `[From, To)` 内各规则的计费流量之和排序（区间规则同 `GetTrafficSeries`：按整点取整、`To` 缺省或晚于当前小时末尾时截到当前小时末尾；`From`、`To` 都为 0 时为最近 24 小时），`Asc` 控制升降序，流量相同时按 ID 同向排序；时间段内没有流量的规则按 0 参与排序并照常返回；`TotalCount` 与分页正确 | 单测 `TestPageByBilled` + MySQL 集成测试 `TestMySQLListRulesRangeTraffic` |
| R2 | 当 `range_traffic` 排序与筛选条件组合时，筛选结果与不排序时一致（含普通用户只看本人规则、管理员 `UserId`）；时间段外（含 `To` 所在整点）的小时行不影响排序 | `TestMySQLListRulesRangeTraffic` |
| R3 | 当 `range_traffic` 排序的时间段不合法或超过 90 天时，应返回与 `GetTrafficSeries` 相同的错误；`OrderBy` 不是 `range_traffic` 时忽略 `From` / `To`，行为与改动前一致 | `TestMySQLListRulesRangeTraffic` + 原有 `TestMySQLListRules` |
| R4 | 当打开规则页时，工具栏应有时间范围选择，默认「近 24 小时」；选项为近 24 小时 / 今天 / 昨天 / 近 7 天 / 近 30 天 / 本月 / 上月 / 自定义；选「自定义」时出现日期范围选择（默认近 7 天），今天之后与 89 天前之前的日期不可选 | `make web-check` + mock 页面操作 |
| R5 | 当时间范围确定后，「流量」列应：表头注明时间段（如「流量 · 近 7 天」，自定义为「流量 · 12-01 ~ 12-05」）；大数字为该时间段计费流量；进度条以本页该时间段计费流量最大者为满格；第二行为该时间段 ↑上行 ↓下行（未拆分的旧数据显示原始字节，无流量显示「—」）；悬浮提示含时间段、上行、下行、未拆分、计费、新建连接、峰值并发、建连失败、平均建连，以及「累计计费（创建以来）」 | mock 页面操作 |
| R6 | 当统计接口失败时，大数字显示「—」，悬浮提示只显示累计计费，规则列表与其它列照常显示 | mock 页面操作（让 `ListRuleStats` 报错） |
| R7 | 当点击「流量」表头排序时，应按所选时间段的计费流量服务端排序；切换时间范围时回到第 1 页重新加载；同一次加载中列表与统计并行请求、使用同一个 `From` / `To`，排序与显示口径一致 | mock 页面操作 + 网络请求参数 |
| R8 | 「近 24 小时」应为当前小时及之前 23 个整点（`From = 当前整点 − 23h`，`To` 缺省），与概览页 24 小时图口径一致；日期类选项为本地自然日 `[开始日 00:00, 结束日次日 00:00)` | mock 网络请求参数 |
| R9 | 当窗口宽 390px 时，时间范围选择随筛选控件换行，页面无横向滚动 | mock 页面操作 |
| R10 | 当在测试环境选「昨天」时，某规则的大数字应等于按 UTC 手写 SQL 求得的该规则当天计费流量之和，排序与之一致 | 测试环境手工核对 |

## 接口变更

`spec.Actions` 条目（Group / Name / From / Req / Resp / View）不变，只更新 `ListRules` 的 Doc：

```go
{Group: "rule", Name: "ListRules", From: Web, Req: req.ListRuleReq{}, Resp: resp.ListRuleResp{},
	View: Page("Rules", "TotalCount"),
	Doc:  "分页查询转发规则；非超级管理员只能看到自己的规则。可按 RuleName / RemoteAddr（包含匹配）、NodeId（入口节点）、ChainId（隧道，-1 为只看直连）、ListenPort、UserId（仅超级管理员生效）组合筛选，零值不筛。OrderBy 为 range_traffic 时按 [From, To) 时间段内的计费流量排序（时间段规则同 stats/GetTrafficSeries，都为 0 时为最近 24 小时）。"},
```

请求结构体新增字段（可选，零值沿用原行为）：

```go
type ListRuleReq struct {
	// ……原有字段不变

	// 按时间段流量排序（spec 0018）：仅 OrderBy 为 ListRuleOrderRangeTraffic 时生效，规则同 GetTrafficSeriesReq。
	From int64 `json:"From,omitempty"` // 起点（Unix 秒，含），向下取整到整点
	To   int64 `json:"To,omitempty"`   // 终点（Unix 秒，不含），向上取整到整点；0 或晚于当前小时末尾时取当前小时末尾
}

// ListRuleOrderRangeTraffic 是 ListRuleReq.OrderBy 的特殊值：按 [From, To) 内的计费流量排序。
const ListRuleOrderRangeTraffic = "range_traffic"
```

响应结构体不变（时间段流量仍由 `stats/ListRuleStats` 提供，前端用同一 `From` / `To` 并行请求）。

兼容性：只新增可选字段和一个新的 `OrderBy` 取值；`From: Web`，不涉及已部署 agent。前端其它调用（流量统计页的 `ruleApi.list({ PageNo: -1 })`、`statsApi.rules(span)`）不受影响。

## 数据变更

无。排序用的汇总走 `queryRuleSums`（`rule_id IN (...) AND hour >= ? AND hour < ?`，主键 `(rule_id, hour)`）。

## 设计

### 后端（`controller/pkg/service/rule.go`）

`listRule` 在组装好筛选条件后，`OrderBy == req.ListRuleOrderRangeTraffic` 时走 `listRuleByRangeTraffic`，否则保持原逻辑：

1. `start, n, err := seriesRange(0, r.From, r.To, time.Now())`，错误原样返回（「查询时间段不合法」/「查询范围不能超过 90 天」）。
2. 按同样的筛选条件只查 ID：`dal.Rule.WithContext(ctx).Where(conds...).Select(dal.Rule.ID).Scan(&ids)`。
3. `n > 0 && len(ids) > 0` 时 `queryRuleSums(ctx, ids, start, start + n·h)` 取各规则计费流量；没有小时行的规则记 0。
4. 纯函数 `pageByBilled(ids []int64, billed map[int64]int64, asc bool, offset, limit int) []int64`：按（计费流量, ID）排序后截取当前页；`offset < 0` 视为 0（`pageOf(-1, …)` 会给出负的 offset，与 gorm 忽略负 offset 的行为一致），越界返回空。
5. 当前页 ID 非空时 `Where(ID IN page).Preload(Node, Chain).Find()`，再按 `page` 的顺序重排；`TotalCount = len(ids)`。

不用 SQL `LEFT JOIN` 子查询排序：规则数量是百到千级，「先取 ID、聚合、内存排序分页」简单、可单测，且与 `ListRuleStats` 复用同一个聚合函数，保证排序和显示的数字同源。

权限：筛选条件复用原逻辑（非超管强制 `user_id = 本人`），聚合只针对这些 ID，不会泄露他人数据。

### 前端（`web/src/views/Rules.vue`）

- 时间范围状态：`rangeKey`（`24h` / `today` / `yesterday` / `7d` / `30d` / `month` / `lastMonth` / `custom`）+ `customRange`（`[number, number]`，日期选择器值）。
  `rangeSpan()` 在每次加载时现算（「近 24 小时」随时间滚动）：
  - `24h`：`From = dayjs().startOf('hour').subtract(23, 'hour').unix()`，不传 `To`；
  - 其它：`From = 开始日.startOf('day').unix()`，`To = 结束日.add(1, 'day').startOf('day').unix()`（今天、本月等结束日为今天，后端截到当前小时末尾）；
  - `rangeLabel`：预设为选项名，自定义为 `MM-DD ~ MM-DD`（同一天只写一个日期；不在今年的日期写成 `YYYY-MM-DD`）。
- 工具栏：在筛选控件末尾加 `NSelect`（时间范围，不可清空），外面套 `NInputGroup` + 标签「流量」；`custom` 时其后出现 `NDatePicker type="daterange"`，禁选规则与流量统计页一致（今天之后、89 天前之前）。时间范围不算「筛选」，不影响「重置」按钮与空状态文案。
- 加载：`useTable` 的 fetcher 里先算 `span`，`Promise.all` 并行请求 `ruleApi.list({ ...筛选, ...排序 })`（排序为 `range_traffic` 时带上 `span`）与 `statsApi.rules(span)`（失败返回 `null`，不影响列表），两者都回来后一起更新 `rows` 与 `ruleStats`；去掉原来的 `watch(rows, loadStats)`。
- 只采用最后一次加载的结果：`useTable.load` 加序号，较早发出、较晚返回的响应直接丢弃（不更新 rows / 分页 / loading，也不弹错误）；
  规则页 fetcher 里同样用序号守住 `ruleStats` / 表头时间段（`useTable` 每次加载调用一次 fetcher，两边序号同步）。
  （实现时补充：原设计没考虑乱序返回。mock 页面里让「近 30 天」的请求慢 1.5 秒、期间切到「今天」，
  会出现下拉框是「今天」而表头和数字是「近 30 天」的情况。这是 `useTable` 原有的问题，筛选 / 翻页连续变化时同样存在，一并修复。）
- 时间范围变化（含自定义日期变化）时 `search()`（回到第 1 页）。
- 「流量」列：
  - `title` 用渲染函数显示 `流量 · {rangeLabel}`；`sorter: true`，排序时 `OrderBy = 'range_traffic'`；
  - 大数字 `formatBytes(s.Billed)`（统计不可用时「—」）；进度条按本页 `Billed` 最大值；失败率提示沿用（失败率 ≥ 5%）；
  - 第二行：有流量时 `↑上行 ↓下行`（上下行都为 0 时显示原始字节），否则「—」；
  - 悬浮提示：标题为时间段；有流量时列出各项；末尾分隔线后「累计计费（创建以来）」= `formatBytes(r.traffic)`。统计不可用时只显示累计。
- `ruleApi.list` 参数类型加 `From` / `To`。
- `web/mock/server.mjs`：`ListRules` 支持 `OrderBy === 'range_traffic'`（用 `trafficSeries({ From, To, RuleId })` 求和后按计费流量 + ID 排序）；`ListRuleStats` 已支持时间段，无需改动。另加 `MOCK_STATS_FAIL=1` 时 `ListRuleStats` 报错，用于验证 R6。

### 边界

- 自定义范围起止都在 90 天内（禁选日期保证），无需额外校验；后端仍会校验。
- 小时桶按上报时刻归档，日界线处有最多一个上报周期（60 秒）的误差，与流量统计页口径一致。

## 任务

- [x] T1 后端：`ListRuleReq.From/To` 与 `ListRuleOrderRangeTraffic`；`pageByBilled` 纯函数与表驱动单测 `TestPageByBilled`；`listRuleByRangeTraffic`；更新 `ListRules` Doc（验证：`cd controller && go test ./pkg/...`）
- [x] T2 MySQL 集成测试 `TestMySQLListRulesRangeTraffic`（`-tags mysql`）：跨两天的小时数据、三条以上规则（含无流量规则）、两个用户，覆盖 R1–R3（验证：按 `stats_mysql_test.go` 头部说明起 MySQL 后运行）
- [x] T3 前端：时间范围选择、并行加载、流量列与排序、`ruleApi.list` 类型、mock（验证：`make web-check` + mock 页面操作 R4–R9，含 390px 与暗色）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引（R10 待测试环境核对）

## 验收记录

- R1–R3：`TestPageByBilled` 7 个子用例通过（降序 / 升序同流量按 ID 同向、分页、末页不满、越界为空、`PageNo=-1` 的负 offset）。
  `TestMySQLListRulesRangeTraffic`（`go test -tags mysql`，MySQL 8.0.46 容器）17 个子用例通过：单日降序 / 升序（无流量规则按 0 参与排序）、
  第 2 页、越界页、`PageNo=-1`、跨两天、`From`/`To` 都为 0 为最近 24 小时、入口过滤、管理员按用户、普通用户只看本人（忽略 `UserId`）、无匹配；
  前一天最后一小时与 `To` 所在整点不计入、软删除规则不出现；只传 `To`、`To <= From` 报「查询时间段不合法」、超过 90 天报「查询范围不能超过 90 天」；
  `OrderBy` 为空或 `traffic` 时忽略非法的 `From` / `To`。原有 `TestMySQLListRules`、`TestMySQLStats`、`TestMySQLTrafficRange` 等仍通过。
  变异验证：去掉聚合上界（`queryRuleSums` 传零值 `to`）→ 8 个子用例失败；ID 查询不带筛选条件（`Unscoped()`、去掉 `Where`）→ 至少 10 个子用例失败。
  另：`TestMySQLExitNodeMigration`（spec 0017）在 MySQL 8.0.46 上失败于「exit_node_id must be added with ALGORITHM = INSTANT」，
  在未改动的 HEAD 上同样失败，与本 spec 无关（该断言依赖 MySQL 小版本，生产为 8.0.23）。
- R4–R9：`make web-check` 通过；mock 后端 + vite 页面操作（1440px、390px，亮色 / 暗色），控制台无错误 / 警告：
  - 默认「近 24 小时」，请求 `ListRules` 与 `ListRuleStats` 的 `From` 为当前整点 − 23h（22:03 时为 12-06 23:00）、不带 `To`；表头「流量 · 近 24 小时」；
  - 今天 / 昨天 / 近 7 天 / 近 30 天 / 本月 / 上月的 `[From, To)` 分别为本地 `[12-07, 12-08)`、`[12-06, 12-07)`、`[12-01, 12-08)`、`[11-08, 12-08)`、`[12-01, 12-08)`、`[11-01, 12-01)` 零点；
  - 选「自定义」出现日期范围选择（默认 12-01 ~ 12-07），12-08 起与 09-08 及之前不可选、09-09 可选；选 12-03 ~ 12-05 确认后请求 `[12-03, 12-06)`，表头「流量 · 12-03 ~ 12-05」；
  - 点「流量」表头：请求带 `OrderBy: "range_traffic"` 与同一 `From` / `To`；降序 87.64 GB > 45.64 GB > 24.75 GB > 6.17 GB > 632.55 MB，升序相反，与大数字一致；
  - 悬浮提示含时间段、上下行、未拆分、计费、新建连接、峰值并发、建连失败、平均建连与「累计计费（创建以来）」；
  - `MOCK_STATS_FAIL=1`：列表照常显示，流量与实时列为「—」，悬浮提示为「时间段统计暂不可用」+ 累计计费，无错误弹窗；
  - 乱序：「近 30 天」请求延迟 1.5 秒、期间切到「今天」→ 修复前表头停在「近 30 天」，修复后为「今天」且 loading 结束；
  - 390px：时间范围与日期选择随筛选控件换行，页面无横向滚动（`scrollWidth = 390`）。
- R10：通过（2026-12-07，sha-c786a0a，经 `/api/v1` 以超级管理员调用，与按 UTC 换算的 SQL 对比；页面本身未在真实环境打开，前端产物已确认包含新代码）。
  1. 测试环境（库里原本没有规则）：在 test-in 临时建 3 条直连规则，集群内分别发 30 / 6 / 0 次 HTTP 请求，小时行为 34740 / 6948 / 无。
     「今天」`[12-07 00:00, 12-08 00:00)`（CST）降序 a、b、c，升序相反，`PageNo=2, PageSize=2` 为 c，近 24 小时同序；
     「昨天」三条都为 0，按 ID 降序；只传 `To` 报「查询时间段不合法」；`ListRuleStats` 与 SQL 逐条一致（34740 / 6948 / 0）。验证后已删除临时规则。
  2. 生产：小时表只有 12-07（CST）的数据。「昨天」22 条规则都为 0，顺序与 SQL（`ORDER BY billed DESC, id DESC`）一致；
     「今天」22 条规则的排序与 SQL 完全一致（最大 1098：1007268765），`ListRuleStats` 的计费流量与 SQL 逐条相等，合计 3134194299
     （比小时表当天合计少 16351，是已删除规则的数据，列表不含已删除规则，符合预期）。
- `make gen && make check` 全绿（本机未安装 shellcheck，该步跳过，由 CI 执行；本 spec 未改脚本）。
