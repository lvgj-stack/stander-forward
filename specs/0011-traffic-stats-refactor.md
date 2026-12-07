# 0011 流量统计与运行指标采集重构

- 状态：已完成
- 负责人：
- 涉及模块：controller（agent 数据面 + 控制面）/ web

## 背景

现有统计只有一条链路：agent 每 60 秒按端口调用一次 `data/ReportNetworkTraffic {Port, Traffic}`，控制面把
`Traffic × 倍率` 累加到 `rules.traffic` 与 `user_daily_traffic`。梳理后发现的问题：

| # | 问题 | 位置 |
| --- | --- | --- |
| P1 | **计费 bug**：用户当天首次上报走 `INSERT` 分支时写入的是原始流量 `r.Traffic`，没有乘倍率；之后走 `ON DUPLICATE` 才加计费流量 | `service/traffic.go` reportNetworkTraffic |
| P2 | `rules.traffic` 与 `user_daily_traffic` 两次写不在一个事务里；第二步失败时 agent 会把流量加回重报，规则流量被重复累加 | 同上 |
| P3 | 无幂等：请求在控制面已提交但响应丢失（超时）时 agent 重报，流量被重复计费 | `forward/traffic.go` flushTraffic |
| P4 | 规则被删除 / 改端口后，agent 计数器里残留的流量上报时返回 `record not found`，agent 无限加回重试、每分钟打错误日志 | 同上 |
| P5 | **UDP 流量完全不统计**：原生转发 `ListenUDP` 不计数，gost 模式只认 `tcp-` 服务 | `forward/udp.go`、`gost/observer.go` |
| P6 | 上下行混在一起，看不出是上传还是下载 | `forward/pipe.go` |
| P7 | 只有「累计」与「按天」两个粒度，规则 / 节点都没有时间序列；`user_daily_traffic` 只存计费后的值，原始流量丢失 | 表结构 |
| P8 | 每个端口每分钟一个 HTTP 请求，端口多时请求数线性增长 | `forward/traffic.go` |
| P9 | 套餐用量以 **整数 GB** 返回前端（`int32(x / gb)`），不足 1 GB 一律显示 0，日图同理 | `service/user.go` |
| P10 | `trackUserPlanUsage` / `logUserPlanUsage` 遇到一次数据库错误就永久退出，之后用量不再刷新 | `service/traffic.go` |
| P11 | 没有节点在线判断：仪表盘「在线节点」= 有地址的节点；也没有节点负载、连接数、建连失败等运行指标 | `web/src/views/Dashboard.vue` |

## 目标与非目标

- 目标：
  1. 修复 P1–P5、P9、P10，计费口径正确、可重试且不重复。
  2. 一次请求批量上报一个节点全部端口的统计（P8），区分上 / 下行与 TCP / UDP（P6）。
  3. 新增有意义的运行指标并落库、在控制台展示：
     - 规则：按小时的上 / 下行 / 计费流量、新建连接数、建连失败数、平均建连耗时、峰值并发；当前活跃连接 / UDP 会话、实时速率。
     - 节点：在线状态（最近上报时间）、CPU 使用率、load1、内存、网卡实时收发速率、活跃连接、agent 运行时长。
- 非目标：
  - 不改套餐重置 / 超额的业务规则（`trackUserPlanUsage` 中「超额即顺延重置时间」的语义原样保留，见「遗留问题」）。
  - 不做超额自动停用规则、告警推送。
  - 不引入 Prometheus 等外部监控系统。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当一批上报落库时，`rules.traffic`、`user_daily_traffic`（无论首次插入还是累加）、小时表的计费流量都应等于 `round(原始 × (入口倍率 + 中转倍率))` | 单测 `TestBuildStatsWrites` |
| R2 | 当同一 `BatchID` 被重复上报时，控制面应只计一次，第二次直接返回成功 | MySQL 集成测试 `TestMySQLStats`（`-tags mysql`） |
| R3 | 当上报失败时，agent 应原样（同一 `BatchID`）重试该批次，期间新流量继续累积在计数器里，不丢不重 | 单测 `TestStatsReporterRetrySameBatch` |
| R4 | 当上报的端口已没有对应规则时，控制面应丢弃该端口统计并返回成功，agent 不再重试 | 单测 `TestBuildStatsWrites`（unknown port） |
| R5 | 当规则有 UDP 流量时（原生 / gost 模式），应计入该规则的 UDP 上 / 下行与计费流量 | 单测 `TestRuleStatsUDP`、gost `TestTrafficReport` / `TestObserverDelta` |
| R6 | 当 TCP 连接转发数据时，客户端→目标计为上行、目标→客户端计为下行；新建连接数、活跃连接数、建连失败数与建连耗时应被统计 | 单测 `TestRuleStatsTCP` |
| R7 | 当控制面是旧版本（没有 `ReportStats`）时，新 agent 应退回按端口调用 `ReportNetworkTraffic`，计费不丢 | 单测 `TestStatsReporterLegacyFallback` |
| R8 | 当 v1.0.3 agent 仍调用 `ReportNetworkTraffic` 时，应按修复后的口径（P1/P2/P4）计费，并写入小时表（无上下行拆分） | 单测 `TestBuildStatsWrites`（legacy）+ 手工 |
| R9 | 当 Linux agent 上报时，应带上 CPU%、load1、内存、网卡累计收发字节；控制面据相邻两次差值算出收发速率 | 单测 `TestParseProc*`、`TestNodeRates` |
| R10 | 当前端调用 `stats/GetTrafficSeries` 时，应返回最近 N 小时（默认 24、最多 744）逐小时序列，缺失的小时补 0；普通用户只能看到自己规则的数据 | 单测 `TestFillSeries` + 页面 |
| R11 | 当前端调用 `stats/ListRuleStats` / `stats/ListNodeStatus` 时，应返回规则 24h 汇总与实时状态 / 节点在线与负载；节点最近一次完整上报超过 180 秒视为离线，从未完整上报（旧 agent）为「未知」 | 单测 `TestNodeOnline` + 页面 |
| R12 | 当查看套餐信息 / 用户列表时，应返回字节精度的已用 / 总量 / 每日流量（保留原 GB 字段兼容） | MySQL 集成测试 + 页面（mock） |
| R13 | 当用量统计任务遇到数据库错误时，应记录日志并在下个周期继续 | 代码审查 |
| R14 | 小时表保留 90 天、去重表保留 2 天，过期数据由控制面后台任务清理 | 代码审查 + 手工 |

## 接口变更

新增 `spec.Actions` 条目：

```go
{Group: "data", Name: "ReportStats", From: Agent, Req: req.ReportStatsReq{}, Resp: resp.EmptyResp{},
	Doc: "agent 批量上报本节点各规则端口的流量 / 连接统计与节点运行指标；按 BatchID 去重。"},

{Group: "stats", Name: "GetTrafficSeries", From: Web, Req: req.GetTrafficSeriesReq{}, Resp: resp.GetTrafficSeriesResp{},
	View: Field("Points"), Doc: "最近 N 小时的逐小时流量 / 连接序列，可按规则或节点过滤。"},
{Group: "stats", Name: "ListRuleStats", From: Web, Req: req.ListRuleStatsReq{}, Resp: resp.ListRuleStatsResp{},
	View: Field("Rules"), Doc: "规则最近 N 小时汇总与实时状态（活跃连接、速率）。"},
{Group: "stats", Name: "ListNodeStatus", From: Web, Req: req.EmptyReq{}, Resp: resp.ListNodeStatusResp{},
	View: Field("Nodes"), Doc: "可见节点的在线状态与运行指标。"},
```

请求 / 响应结构体：

```go
// req
type ReportStatsReq struct {
	BatchID string          `json:"BatchID,required"` // 重试时不变，控制面据此去重
	Age     int64           `json:"Age"`              // 批次截止到本次发送经过的秒数（重试时 > 0）
	Period  int64           `json:"Period"`           // 统计周期（秒）
	Rules   []RulePortStats `json:"Rules"`
	Node    *NodeSysStats   `json:"Node"`
}
type RulePortStats struct {
	Port                           int32
	TCPUp, TCPDown, UDPUp, UDPDown int64 // 本周期增量；上行 = 客户端 → 目标
	Conns                          int64 // 本周期新建 TCP 连接
	DialOK, DialFails              int64 // 本周期连接上游成功 / 失败次数（TCP 连接 + UDP 会话）
	DialMillis                     int64 // 本周期成功建连耗时之和
	ActiveConns, UDPSessions       int64 // 当前值
}
type NodeSysStats struct {
	Uptime            int64   // agent 进程运行秒数
	CPUs              int
	CPUPercent, Load1 float64
	MemTotal, MemUsed int64
	NetRx, NetTx      int64   // 网卡累计字节（不含 lo）
	Goroutines        int
}
type GetTrafficSeriesReq struct { RuleId, NodeId int64; Hours int }
type ListRuleStatsReq struct { Hours int }

// resp
type TrafficPoint struct {
	Time                                   time.Time
	Up, Down, Raw, Billed, Conns, DialFails int64
	AvgDialMs                               float64
}
type RuleStatsVO struct {
	RuleId                                  int64
	Up, Down, Raw, Billed, Conns, DialFails int64
	AvgDialMs                               float64
	PeakConns, ActiveConns, UDPSessions     int64
	UpRate, DownRate                        int64 // B/s，最近一个周期
	UpdatedAt                               *time.Time
}
type NodeStatusVO struct {
	NodeId                         int64
	Status                         string // online / offline / unknown
	LastReportAt                   *time.Time
	AgentUptime                    int64
	CPUs                           int
	CPUPercent, Load1              float64
	MemTotal, MemUsed              int64
	RxRate, TxRate                 int64 // B/s
	ActiveConns, UDPSessions       int64
	Goroutines                     int
}
```

修改（仅 Web，新增字段不删旧字段）：`GetUserPlanInfoResp` 增加 `PlanBytes`、`UsedBytes`，`DailyTraffic` 增加 `Bytes`；`UserTo` 增加 `UsedBytes`。

兼容性：

- `ReportNetworkTraffic` 名称、字段、语义不变（v1.0.3 agent 继续使用），只修复计费与错误处理。
- 新 agent 优先调 `ReportStats`；控制面返回 `action not found`（旧控制面），或控制面前的网关 / 反向代理返回 403 / 404（尚未放行该接口）时，
  同一周期改为按端口调 `ReportNetworkTraffic`（发送 TCP+UDP 上下行合计），下个周期再尝试新接口。
- 生产网关 `deploy/k8s/stander-gateway.yaml` 只放行 agent 接口，需同步放行 `data/ReportStats`（发布时发现，补丁见下方「发布记录」）。
- 新 agent 的 gost 模式不再由 observer 直接调用 `ReportNetworkTraffic`，而是把事件汇入同一统计器，统一由 `ReportStats` 上报。

## 数据变更

新增 4 张表（控制面启动时 `CREATE TABLE IF NOT EXISTS`，与 `relaytls` 一样不走 AutoMigrate；DDL 同步到 `scripts/db_init.sql`）。
不经 gorm gen，存取代码在 `pkg/service/stats_store.go` 里手写，**不需要 `make dal`**：

```sql
CREATE TABLE IF NOT EXISTS rule_traffic_hourly (
  rule_id BIGINT NOT NULL, hour DATETIME NOT NULL, node_id BIGINT NOT NULL, user_id INT NOT NULL DEFAULT 0,
  up_bytes BIGINT NOT NULL DEFAULT 0, down_bytes BIGINT NOT NULL DEFAULT 0,
  raw_bytes BIGINT NOT NULL DEFAULT 0, billed_bytes BIGINT NOT NULL DEFAULT 0,
  conns BIGINT NOT NULL DEFAULT 0, dial_ok BIGINT NOT NULL DEFAULT 0, dial_fails BIGINT NOT NULL DEFAULT 0,
  dial_millis BIGINT NOT NULL DEFAULT 0, peak_conns BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (rule_id, hour), KEY idx_rth_hour (hour), KEY idx_rth_user_hour (user_id, hour), KEY idx_rth_node_hour (node_id, hour)
);
CREATE TABLE IF NOT EXISTS rule_status (... 当前活跃连接 / UDP 会话 / 速率，主键 rule_id);
CREATE TABLE IF NOT EXISTS node_status (... 最近上报时间与运行指标，主键 node_id);
CREATE TABLE IF NOT EXISTS stats_batches (node_id BIGINT, batch_id VARCHAR(64), created_at DATETIME(3), PRIMARY KEY (node_id, batch_id), KEY (created_at));
```

`raw_bytes` 始终是总量；`up_bytes` / `down_bytes` 是拆分，旧接口上报的数据只有 `raw_bytes`。
已有表 `rules` / `user_daily_traffic` 不变。

## 设计

### agent：统一统计器（`pkg/forward/stats.go`）

- 每个规则端口一个 `PortStats`：增量计数（TCP / UDP 上下行、新建连接、建连成功 / 失败 / 耗时）用 `atomic.Int64`，
  当前值（活跃连接、UDP 会话）为 gauge。热路径只有原子加，无锁、无分配。
- `pipe` 改为两个方向各一个计数函数：`a→b`（客户端→目标）记上行，`b→a` 记下行。
- `TCPService` 统计新建连接、活跃连接与建连耗时 / 失败；`UDPService` 统计 UDP 上下行（读循环写上游记上行，
  回包记下行）、会话数、会话建连成功 / 失败。
- gost 模式：observer 收到的 `StatsEvent` 按服务名（`tcp-<port>` / `udp-<port>`）汇入同一 `PortStats`；
  gost 的 `TotalConns` / `TotalErrs` 是累计值，按服务记住上次值求差。
- 上报器（`StartStatsReporter`）：每 60 秒
  1. 若有未成功的 pending 批次：原样重试（同一 `BatchID`，`Age` 为距快照的秒数）；仍失败则本周期不再快照，计数器继续累积。
  2. 否则对所有端口 `Snapshot()`（增量 `Swap(0)`、gauge 读当前值），连同节点指标组成批次发送；失败则保留为 pending。
  3. 控制面返回 `action not found` 时退回按端口调 `ReportNetworkTraffic`，失败的端口把流量加回计数器（旧行为）。
- `BatchID = <启动随机串>-<自增序号>`，进程重启后不会与旧批次冲突。
- 无流量、无连接的端口不进批次；但即使没有任何端口也会发送（带节点指标，作为心跳）。
- 计数粒度：零拷贝（splice）路径按 256KB 分块计数（spec 0009 既有设计），长连接每个方向最多有 256KB 留到下一块 / 连接结束才计入；不影响总量。
- 建连耗时：直连为到目标的 TCP 握手耗时；经中转时为取得隧道连接（预建连接池）并发出请求头的耗时，不含中转端到目标的建连。
- gost 模式下 observer 周期由 60 秒改为 5 秒，只是把事件汇入进程内统计，上报仍是 60 秒一次。

### agent：节点指标（`pkg/sysinfo`）

Linux 读 `/proc/stat`（CPU 两次采样差值）、`/proc/loadavg`、`/proc/meminfo`（`MemTotal - MemAvailable`）、`/proc/net/dev`（排除 `lo`）。
解析函数接收 `io.Reader` 便于单测；非 Linux 只返回进程级指标。

### 控制面：落库（`service/stats.go` + `stats_store.go`）

`ReportStats` 在一个事务里：

1. `INSERT INTO stats_batches`，主键冲突 → 已处理过，直接返回成功（R2）。
2. 查本节点 `listen_port IN (...)` 的规则与相关中转链节点倍率；纯函数 `buildStatsWrites` 计算每条规则的计费流量、小时行、用户日增量、规则状态（未知端口丢弃，R4）。
3. `UPDATE rules SET traffic = traffic + ?`（逐条）；小时表、`user_daily_traffic`、`rule_status` 用多行 `INSERT … ON DUPLICATE KEY UPDATE`。
4. `node_status` upsert，网卡速率 = 与上次累计值之差 / 时间差（计数回绕或重启时置 0）。

小时归属按 `控制面当前时间 - Age` 截断到整点，避免 agent 时钟偏差。

`ReportNetworkTraffic`（旧接口）复用同一套 `buildStatsWrites` 与事务（无 BatchID 去重、只更新 `node_status.last_report_at`）。

### 控制面：查询与权限

- 普通用户：小时表 / 规则状态按 `user_id = 当前用户`（规则归属）过滤；指定 `RuleId` 时规则必须属于本人。
- 节点状态：与 `ListNodes` 默认场景一致的可见节点（超管全部；其他人为本人 / 本角色被授权的节点）。
- 在线：`node_status.full = 1`（来自 `ReportStats`）且 `last_report_at` 在 180 秒内为 `online`，超出为 `offline`；从未完整上报为 `unknown`。

### 后台任务

`Setup` 启动：用量刷新（出错只记日志）、每小时清理（小时表 > 90 天、去重表 > 2 天、已删除规则的 `rule_status`）。

### 遗留问题（不在本 spec 修改）

`trackUserPlanUsage` 在「用量超过套餐」时也会把重置时间顺延一个周期，效果等同于超额即重置用量窗口；
目前也没有超额停用。是否改为「超额只告警 / 停用」需产品决定。

## 任务

- [x] T1 agent 统计器：`forward/stats.go`（PortStats、Snapshot / Restore、StartStatsReporter、legacy 回退），`pipe` 分方向计数，TCP / UDP 计数与建连统计；删除 `forward/traffic.go`（验证：`go test ./pkg/forward/`）
- [x] T2 gost observer 汇入统计器（验证：`go test ./pkg/gost/`）
- [x] T3 `pkg/sysinfo` 节点指标（验证：`go test ./pkg/sysinfo/`）
- [x] T4 spec 登记 `data/ReportStats` 与 req/resp；agent 侧 `stander.go` 接线（验证：`go test ./pkg/...`）
- [x] T5 控制面建表 + `buildStatsWrites` 纯函数 + 事务落库；重写 `ReportNetworkTraffic`（验证：`TestBuildStatsWrites`）
- [x] T6 查询接口 `stats/*`、套餐信息字节字段、后台任务修复与清理（验证：`go test ./pkg/service/`）
- [x] T7 前端：仪表盘 24h 上下行图、真实在线节点、字节精度用量；节点页状态与负载列；规则页 24h 流量 / 活跃连接列（验证：`make web-check`）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

`make check` 全绿（gen-check / vet / 单测 / 构建 / 前端 typecheck / 安装脚本场景测试；本机未装 shellcheck，CI 会执行）。

| # | 结果 |
| --- | --- |
| R1 | `TestBuildStatsWrites`、`TestRateOf` 通过；MySQL 集成测试中用户当天首次 INSERT 即为计费值（500 × 1.5 = 750，旧实现会写 500） |
| R2 | `TestMySQLStats`：同一 BatchID 上报两次，规则 / 日 / 小时流量只计一次 |
| R3 | `TestStatsReporterRetrySameBatch` 通过 |
| R4 | `TestBuildStatsWrites`（未知端口丢弃）；`TestMySQLStats`：旧接口上报不存在的端口返回成功 |
| R5 | `TestRuleStatsUDP`（原生，经 relay）、gost `TestTrafficReport`（TCP + UDP 上下行与连接数）、`TestObserverDelta` 通过 |
| R6 | `TestRuleStatsTCP`：上 / 下行字节、新建 / 活跃连接、建连成功与失败通过 |
| R7 | `TestStatsReporterLegacyFallback` 通过 |
| R8 | `TestBuildStatsWrites`（legacy）+ `TestMySQLStats`（旧接口累加到小时表与用户日流量） |
| R9 | `TestParseProcCPU` / `TestParseProcLoadMem` / `TestParseProcNetDev` / `TestNodeRates` 通过；`TestMySQLStats` 中第二批按差值算出 RxRate |
| R10 | `TestFillSeries` 通过；`TestMySQLStats`：超管看全部、普通用户只看自己、查询他人规则返回无权限 |
| R11 | `TestNodeOnline` 通过；`TestMySQLStats`：节点 online、未上报节点 unknown、空闲规则实时状态清零 |
| R12 | mock 后端下仪表盘用量环 / 30 天图 / 用户列表显示字节精度数值 |
| R13 | 代码审查：`Setup` 中各任务经 `every` 执行，出错只记日志 |
| R14 | `TestMySQLStats`：`cleanupStats` 删除 90 天前的小时数据 |

其他验证：

- MySQL 集成测试（MySQL 8.0 容器）：`STANDER_TEST_DSN_ADDR=127.0.0.1:13306 go test -tags mysql -run MySQL ./pkg/service/` 通过（启动方式见 `pkg/service/stats_mysql_test.go` 文件头）。
- `go test -race` 覆盖 forward 统计相关用例与 gost 包，无数据竞争。
- Linux amd64 / arm64 用 go.mod 版本（Go 1.24）`CGO_ENABLED=0` 交叉编译通过。
- 前端在 mock 后端（`pnpm mock`）下逐页检查：仪表盘 24h 上下行图与汇总、节点页在线 / 负载 / 网卡列、规则页 24h 与实时列，控制台无报错。

待环境验证（需要真实节点）：

1. 升级一台节点的 agent 到本版本、控制面到本版本：节点页该节点 1–2 分钟内显示「在线」与 CPU / 内存 / 网卡速率；规则产生流量后规则页出现 24h 上下行。
2. 仍为 v1.0.3 的节点：节点页显示虚线圆点「已接入」，流量照常计费，24h 图中以「未拆分」显示。
3. 新 agent + 旧控制面：agent 日志无持续报错，规则流量仍累加（退回 `ReportNetworkTraffic`）。

## 发布记录

- 合并后在测试环境（agent 直连控制面）验证通过：节点在线与 CPU / 内存指标、测试规则 30 个连接的上下行与建连耗时、逐小时序列均正确。
- 发布生产前发现：生产 agent 经 `stander-gateway` 接入，网关只放行 `RegisterNode` / `ReportNetworkTraffic`，`ReportStats` 会被 403；
  而 agent 只在 `action not found` 时回退，收到 403 会一直保留批次重试，导致计费停滞。修复：
  1. 网关用 `map` 放行 `ReportStats`（仍改写为固定 Action，其余 403），已用 nginx 1.27 容器验证；
  2. agent 对 403 / 404 也视为不支持并回退旧接口（`client.StatusError` + `statsUnsupported`，单测 `TestStatsUnsupported`）。
