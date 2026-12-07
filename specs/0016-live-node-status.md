# 0016 节点页实时状态：agent 常驻 WS，上报兜底

- 状态：已完成
- 负责人：
- 涉及模块：controller（控制面 + agent）/ web / deploy（生产网关、web nginx）

## 背景

节点页的在线状态、CPU / 内存、网卡速率、连接数全部来自 `stats/ListNodeStatus`，即 agent 每 60 秒 `ReportStats`
写进 `node_status` 的数据（spec 0011）。问题：

- 数据最长滞后 60 秒，CPU / 网卡速率是 60 秒平均，看不到「此刻」的负载；
- 页面只在列表加载时取一次，停留在页面上数据不会更新；
- agent 刚重启 / 刚接入时，要等下一次上报才显示在线。

## 目标与非目标

- 目标：
  1. agent 启动后与控制面建立一条**常驻 WebSocket**（agent 主动连，复用控制端地址，经生产网关），断线自动重连。
  2. 平时这条连接只保持心跳；有控制台在看某个节点时，控制面通知该 agent 每 5 秒推一次实时状态，没人看就停。
  3. 打开节点页时，前端经 SSE 向控制面订阅当前页节点，控制面把 agent 推上来的实时状态转发给页面。
  4. 某个节点没有实时连接（旧版 agent、离线、网关未放行）或 3 秒内没推数据时，该节点显示上报数据并标明来源；
     SSE 本身连不上（旧控制面、代理不支持）或断开时，整页退回上报数据，后台自动重连。
- 非目标：
  - 不改 `ReportStats` 上报、计费与 `node_status` 落库（计费仍走带去重的批量上报）。
  - 不把规则下发等控制指令迁到 WS（仍由控制面直连 agent 管理端口）。
  - 仪表盘、规则页不接入实时数据；不做规则级实时速率。
  - 不支持多副本控制面（当前生产固定单副本，见 `deploy/k8s/stander-controller.yaml`；连接状态放在进程内存）。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 agent 启动时，应以节点 key 连接控制面 `GET /api/v1/agent/ws` 并保持；连接断开后按 2s → 60s 退避重连；控制面返回 403 / 404（旧控制面、网关未放行）时 5 分钟后再试，只记一条日志 | 单测 `TestAgentLinkReconnect`、`TestAgentLinkUnsupported` |
| R2 | 当 key 不存在时，控制面应拒绝升级（403）；同一节点重复连接时，新连接替换旧连接 | 单测 `TestAgentWSAuth`、`TestHubReplace` |
| R3 | 当某节点有订阅者时，控制面应向其 agent 发送 `watch{Interval:5}`，agent 立即推送一次、之后每 5 秒一次；最后一个订阅者离开时发送 `watch{Interval:0}`，agent 停止推送；agent 在有订阅时才连上来也应收到 `watch` | 单测 `TestHubWatch`、端到端 `TestAgentLinkEndToEnd` |
| R4 | agent 推送的状态应包含当前 CPU%、load1、内存、网卡收发速率、活跃 TCP 连接 / UDP 会话、协程数、运行时长与版本；CPU% 与速率为最近采样窗口（≥ 1 秒）的平均，1 秒内重复采样返回缓存 | 单测 `TestLiveSample`、`TestPortGauges` |
| R5 | 控制面每 25 秒 ping 一次，75 秒收不到任何帧即断开；agent 75 秒收不到 ping 即重连 | 代码审查 + `TestAgentLinkEndToEnd` |
| R6 | 当已登录用户请求 `GET /stream/node-status?ids=…` 时，应返回 `text/event-stream`：有新鲜实时状态（15 秒内）的节点立即推 `Source=live`；agent 在线但暂无数据的节点等待最多 3 秒，仍没有则推上报数据；agent 不在线的节点立即推上报数据（`Source=report`，带 `LiveError`）；之后 agent 每推一次转发一次 | 单测 `TestNodeStatusStream` |
| R7 | 当 agent 断开或 20 秒没有新推送时，该节点应改推上报数据；每 15 秒刷新一次上报数据，没有可推送内容时发 `: ping` 保活 | 单测 `TestNodeStatusStream` |
| R8 | 当请求的 `ids` 中有调用者不可见的节点时，应忽略这些节点；不传 `ids` 时为全部可见节点；最多 100 个 | 单测 `TestParseStreamIDs` + 代码审查（复用 `visibleNodeIDs`） |
| R9 | 当未登录或令牌失效时，应与其他控制台接口一样返回 401 结构，不建立流；流最长 10 分钟后结束（前端重连），客户端断开时控制面释放订阅 | 单测 `TestStreamRoute` |
| R10 | 当打开节点页时，前端应为当前页的节点建立 SSE；翻页 / 搜索后按新的节点重连；离开页面时断开 | 页面操作（mock） |
| R11 | 当 SSE 建立失败或断开时，前端应改用 `stats/ListNodeStatus` 的上报数据，并按 2s → 30s 退避重连；连上后恢复实时 | 页面操作（mock） |
| R12 | 节点页应能区分数据来源：工具栏显示「实时 / 上报数据」；上报数据的在线节点显示「x 秒前上报」；悬停说明实时不可用的原因 | 页面操作（mock） |
| R13 | 经生产网关的 agent 能建立 WS；经 web nginx 的 SSE 事件逐条到达浏览器（不被缓冲） | 手工：待环境验证 |

## 接口变更

`spec.Actions`：无新增 action。

修改（仅 Web 返回，新增字段）：`resp.NodeStatusVO` 增加

```go
Source       string // live：agent 经 WS 推送的实时状态；report：来自上报（ListNodeStatus 恒为 report）
LiveError    string `json:",omitempty"` // Source = report 时的原因：not-connected（agent 未建立实时连接）/ no-data（已连接但没有推送）
AgentVersion string `json:",omitempty"` // 仅 live
```

### 新增：agent ⇄ 控制面 WebSocket（新协议，`pkg/agentlink`）

```
GET /api/v1/agent/ws          X-Key: <节点 key>       （agent → 控制面，经生产网关）
```

- 地址由 agent 的 `-a` 推导：`host:port` → `ws://host:port/api/v1/agent/ws`；`http://x` → `ws://x/...`；`https://x` → `wss://x/...`。
- 不在 `/api/v1` 的 action 分组内，不要求内部令牌，用 `X-Key` 鉴权（与 `RegisterNode` 相同）；key 不存在返回 403。
- 消息均为 JSON 文本帧 `{"Type": ..., ...}`，**未知 Type 双方都忽略**（以后扩展消息不破坏旧版本）：

```go
// 控制面 → agent
{"Type": "watch", "Interval": 5}   // 每 Interval 秒推送一次状态（立即先推一次）；0 = 停止；范围 [1, 60]
// agent → 控制面
{"Type": "status", "Status": {...}} // agentlink.Status
```

```go
type Status struct {
	AgentVersion             string
	Uptime                   int64 // agent 进程运行秒数
	CPUs                     int
	CPUPercent, Load1        float64
	MemTotal, MemUsed        int64
	RxRate, TxRate           int64 // 网卡收发速率（B/s），不含回环 / 虚拟网卡
	ActiveConns, UDPSessions int64 // 全部规则端口合计
	Goroutines               int
}
```

- 心跳：控制面每 25 秒发 WS ping，agent 回 pong；75 秒收不到对端任何帧即断开（控制面按最近收帧时间判活，agent 用读超时）。读消息上限 64KB。

### 新增：控制台 SSE 路由（与 `/auth`、`/user` 一样属于控制台，不是 action）

```
GET /stream/node-status?ids=1,2,3        Authorization: Bearer <token>
200 Content-Type: text/event-stream
event: status
data: {"NodeId":1,"Source":"live","Status":"online","CPUPercent":12.5,...}   // NodeStatusVO
```

401 / 未知流名称时返回与其他控制台接口相同的 `{code, message}` JSON（非 event-stream），前端据此判定失败。

兼容性：

- 旧 agent（v1.1.0 起）不会连 WS，节点显示上报数据（`LiveError=not-connected`），行为与现在相同；所有已有 action 不变。
- 新 agent + 旧控制面 / 未放行的网关：握手得到 404 / 403，agent 每 5 分钟重试一次，不影响注册、规则与上报。
- 新前端 + 旧控制面：`/stream/node-status` 不存在，前端退回 `ListNodeStatus`。
- `ListNodeStatus` 只新增字段。
- 发布顺序：先更新生产网关（放行 WS 路径）与控制面，再升级 agent；顺序颠倒也只是暂时没有实时数据。

## 数据变更

无。

## 设计

### agent

- `sysinfo.Live`：独立于上报用的 `Collector`（不打乱 60 秒窗口）。1 秒内重复调用返回缓存；上次采样超过 30 秒（没人看）时先采一次、等 1 秒再采；否则以上次采样为窗口起点。
- `forward.PortGauges()`：汇总所有规则端口当前活跃 TCP 连接与 UDP 会话（原生与内置 gost 都汇入 `PortStats`）。
- `agentlink.Client.Run(ctx)`（`pkg/stander.go` 在注册成功后启动，gorilla/websocket）：
  - 一个连接内：读协程处理 `watch`；推送协程按 Interval 定时采样并写 `status`（唯一的数据写者）；ping 处理器延长读超时并回 pong；
  - 退避：普通失败 2s 起翻倍到 60s，连接维持超过 1 分钟后重置；握手 403 / 404 视为控制面不支持，5 分钟后再试，只在状态变化时记日志。

### 控制面

- `agentlink.Hub`（进程内单例，`service` 持有）：
  - `nodeID → 当前连接`（新连接替换旧连接并关闭旧的）、`nodeID → 订阅者集合`、每个节点最新状态与时间；
  - 订阅数 0→1、或 agent 连上时已有订阅：期望间隔设为 5；1→0：设为 0。每个连接一个写协程，只发送「最新的期望间隔」（不排队、不丢最终状态），并负责 25 秒 ping；
  - agent 推送 → 更新最新状态并非阻塞地分发给该节点的订阅者（订阅者缓冲满则丢弃该条，下一条会覆盖）；连接断开 → 分发「断开」事件。
- `GET /api/v1/agent/ws`（`api/route.go` 注册在 action 分组之外）：按 `X-Key` 查节点 → `hertz-contrib/websocket`（v0.1.0，不抬高 hertz 版本）升级 → `Hub.Serve`。
  控制面 Hertz 经 `agentlink.PrepareEngine` 设置（实现时调整，原因如下）：
  - `NoHijackConnPool = true`：hertz-contrib/websocket 的要求；
  - `KeepHijackedConns = true`：否则劫持连接的 `Close()` 是空操作（要等处理函数返回才真正关闭），Hub 无法关掉假死 / 被替换的连接，连接改由 `Hub.Serve` 关闭；
  - hertz 默认的 netpoll 连接不支持 `SetReadDeadline`，控制面改为记录最近收帧时间，由写协程在每次 ping 前检查是否超过 75 秒。
- console：`Options.Streams map[string]StreamFunc`，`GET /stream/:name` 经 `requireLogin`，写入与 `/stander` 相同的身份键，
  设置 `Content-Type: text/event-stream`、`Cache-Control: no-cache`、`X-Accel-Buffering: no`，chunked 逐条写出并 flush；写失败即结束；最长 10 分钟。
- `nodeStatusStream`：解析 `ids`（逗号分隔、去重、最多 100）与 `visibleNodeIDs` 求交后，调用
  `runNodeStatusStream(ctx, hub, reported, ids, send)`（`reported` 查 `node_status`，可替换为假数据源单测）：
  1. 订阅 hub；查上报数据；新鲜实时状态 → live，agent 在线无数据 → 等待（3 秒后仍无则 report + `no-data`），不在线 → report + `not-connected`；
  2. 收到推送 → live（`LastReportAt` 取上报数据）；收到断开 → report + `not-connected`；
  3. 每 15 秒：刷新上报数据，对非 live（含 20 秒未更新的 live）的节点推 report；本轮没推任何事件则发 `: ping`。

### web

- `src/api/stream.ts`：`fetch` + `ReadableStream` 解析 SSE（`EventSource` 不能带 `Authorization`），支持 `AbortSignal`；非 200 或非 `text/event-stream` 视为失败；401 走现有登录失效处理。
- `stream.ts` 带空闲看门狗：40 秒没收到任何字节（服务端每 15 秒至少发一次事件或注释）视为连接失效（实现时补充：开发代理 / 网络半开时连接可能既不报错也不结束）。
- `composables/useNodeStatus.ts`：监听当前页节点 ID → 重连；连接中 `mode='live'`；失败 / 断开时 `mode='report'` 并调用 `statsApi.nodes()`，2s、4s … 30s 退避重连；流正常结束 1 秒后重连；
  页面隐藏（切到其他标签页）时断开、回到页面时重连，避免没人看时 agent 仍在高频推送；卸载时 abort。
- `Nodes.vue`：工具栏刷新按钮旁显示「实时」（绿色脉冲点）/「上报数据」（灰点）；节点状态 live 在线 →「在线 · 运行 x」，report 在线 →「在线 · x 秒前上报」，
  SSE 已连接但该节点还没有事件 →「获取中…」；report 带 `LiveError` 时悬停说明原因。负载 / 网卡列对在线节点照常展示。
- mock：`GET /stream/node-status` 每 2 秒推送波动数据，一个节点模拟旧 agent（report + not-connected）。

### deploy

- 生产网关 `deploy/k8s/stander-gateway.yaml`：新增 `location = /api/v1/agent/ws`，`proxy_http_version 1.1`、透传 `Upgrade` / `Connection`、`proxy_read_timeout 120s`。
- `web/deploy/nginx.conf`：新增 `location /api/stream/`：`proxy_buffering off`、`proxy_read_timeout 15m`，并 `add_header X-Accel-Buffering no`
  （nginx 默认不向下游透传上游的 `X-Accel-*`，宿主机 nginx 终结 HTTPS，需要让它也不缓冲）。

## 任务

- [x] T1 agent 采样：`sysinfo.Live`、`forward.PortGauges`（验证：`TestLiveSample`、`TestPortGauges`）
- [x] T2 `pkg/agentlink`：协议、`Hub`（含 `Serve`）、agent `Client`（验证：`TestHubWatch`、`TestHubReplace`、`TestAgentLinkEndToEnd`、`TestAgentLinkReconnect`、`TestAgentLinkUnsupported`）
- [x] T3 接线：`/api/v1/agent/ws` 路由与 key 鉴权、`NoHijackConnPool`、agent 启动 `Client`（验证：`TestAgentWSAuth`、`go build`）
- [x] T4 SSE：console `/stream/:name`、`NodeStatusVO` 新字段、`runNodeStatusStream`、`nodeStatusStream`（验证：`TestStreamRoute`、`TestNodeStatusStream`、`TestParseStreamIDs`）
- [x] T5 web：`stream.ts`、`useNodeStatus`、节点页、types、mock（验证：`make web-check` + mock 下 R10–R12）
- [x] T6 deploy：生产网关 WS location、web nginx SSE location（验证：本地 Docker nginx；测试环境与生产已验证，见验收记录）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

`make gen` 无变化（未新增 action；`docs/api.md` 不展开响应字段）。`make check` 全绿（gen-check / vet / gofmt / 单测 / 构建 / 前端 typecheck / 安装脚本场景测试；本机未装 shellcheck，CI 会执行）。
另跑了 `go test -race`（agentlink / console / service / sse / sysinfo）和 Linux amd64 / arm64 `CGO_ENABLED=0` 交叉编译，均通过。

| # | 结果 |
| --- | --- |
| R1 | `TestAgentLinkReconnect`（控制面关闭连接后自动重连）、`TestAgentLinkUnsupported`（旧控制面 404 → `ErrUnsupported`，5 分钟重试、只在状态变化时记日志）通过 |
| R2 | `TestAgentWSAuth`（错误 key / 无 key → 403）、`TestHubReplace`（新连接替换并关闭旧连接，旧连接残留的推送 / 断开被忽略）通过 |
| R3 | `TestHubWatch`（订阅 0→1 发 watch、1→0 发停止、agent 晚连上也立即 watch）、`TestAgentLinkEndToEnd`（真实 Hertz + gorilla：无订阅不推送、订阅后推送、取消后停止）通过 |
| R4 | `TestLiveSample`（1 秒窗口、缓存、以上次采样为窗口、30 秒后重新采样）、`TestRateOf`、`TestPortGauges` 通过 |
| R5 | `TestAgentLinkEndToEnd`（空闲期间靠 ping 保持、不重连）、`TestHubClosesSilentAgent`（agent 不回 pong → 控制面断开）通过 |
| R6 | `TestNodeStatusStream`：新鲜推送 → live；在线未推送 → 等待后 live 或 report(no-data)；不在线 → report(not-connected)；live 带上报的 `LastReportAt` |
| R7 | `TestNodeStatusStream`（断开 → report；刷新时非 live 节点重推；20 秒未更新的 live 退回 report）、`TestNodeStatusStreamPing`（全部 live 时发注释保活；写失败即结束）通过 |
| R8 | `TestParseStreamIDs`（非法值 / 重复 / 上限 100、与可见节点求交、不传时为全部可见）通过；可见范围复用 `visibleNodeIDs` |
| R9 | `TestStreamRoute`（未登录返回 401 JSON、未知流、event-stream 头、身份键、首条事件不被缓冲、流出错补 error 事件）、`TestStreamClientGone`（netpoll 下客户端断开后下一次写入失败、流结束）通过；10 分钟上限为代码审查 |
| R10 | mock 下浏览器验证：打开节点页即建立 `GET /api/stream/node-status?ids=1,2,3,4,5`；切换「入口」筛选后改为 `ids=1,2` 重连 |
| R11 | mock 下浏览器验证：`MOCK_STREAM=off` 时工具栏显示「上报数据」、节点显示「几秒前上报」；恢复后自动重连回「实时」 |
| R12 | mock 下浏览器验证：首次推送前显示「获取中…」，之后「在线 · 运行 x」且数值约 2 秒刷新；旧 agent 节点悬停显示「agent 未与控制面建立实时连接…」 |
| R13 | 本地 Docker 验证配置本身（生产网关 nginx 转发 WS、web nginx 转发 SSE 不缓冲），并已在测试环境与生产验证（见下） |

环境验证（2026-12-07，sha-b56e38a）：

1. 测试环境（agent 直连控制面）：两个测试 agent 启动后即连上 `/api/v1/agent/ws`（控制面日志 `[agentlink] node 132/133 connected`）。
   经宿主机 nginx（`https://sf.byte.gs:8444`）订阅 `/api/stream/node-status?ids=132,133`：首批事件 0.2 秒到达且为 `Source=live`，
   之后约每 5 秒一批，逐条到达（宿主机 nginx 不缓冲，无需额外配置）；浏览器节点页工具栏为「实时」，节点显示「在线 · 运行 x」。
   按需推送：无订阅 20 秒内 agent 出向 246 字节（仅 pong / ACK），有订阅 20 秒内 1765 字节（4 次推送）。
2. 生产：`kubectl apply -k deploy/k8s`（控制面 / web 升级到 sha-b56e38a，网关 ConfigMap 新增 WS location 后 `nginx -s reload`，未重建 Pod）。
   `sf.byte.gs:8123/api/v1/agent/ws` 错误 key 由控制面返回 `{"Error":"request forbidden"}`（发布前为网关 403）；白名单回归：`RegisterNode` 到达控制面、`ListNodes` 仍 403，上报正常。
3. 宿主机 nginx（`/etc/nginx/conf.d/ssl.conf`，备份 `/root/ssl.conf.bak.20261207134046`）新增 `location = /api/v1/agent/ws` 转发到 `10.200.0.1:8123`，
   供以 `-a https://sf.byte.gs` 安装的 agent 使用（发布前该路径落到控制台路由返回 404，agent 会按「不支持」每 5 分钟重试）；配置已写入 `deploy/k8s/README.md`。
4. agent：发布 v1.5.0。生产节点逐台 `install.sh upgrade` 后显示实时状态；未升级的节点继续显示上报数据（悬停为「未建立实时连接」）。
