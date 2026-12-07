# 0009 原生转发重写：参考 gost 重新实现 relay 场景

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller（agent 数据面）/ docs

## 背景

不带 `--enable-gost` 的 agent 走自研转发（`controller/pkg/connector`），与内置 gost（spec 0002）相比问题很多：

- **TLS 中转完全不可用**：`TLSConnector` 写死了 `common.TmpCert`（CN=byte.gs，ZeroSSL 签发），**已于 2025-03-28 过期**，
  入口节点与中转节点的 TLS 握手必然失败；控制面下发的隧道证书（spec 0002）只给 gost 用。
- **中转服务端丢数据**：`TLSConnector.estabFromHeader` 用 `bufio.Reader` 读出首行地址后把 reader 丢掉，
  客户端紧跟在地址头后、已被读进缓冲区的数据全部丢失；`TCPConnector` 一边 `io.Copy(destConn, reader)` 一边并发
  `copyConn(conn, destConn)`，两个协程同时读写，数据可能乱序。
- **UDP 不走中转**：TLS 规则没有 UDP；TCP 规则的 UDP 由 `UDPForwarder` 直连目标，绕过中转链；
  中转节点上起的 `udp_chain_connector` 服务端没有任何客户端会用到。
- **连接与资源管理**：TLS 中转连接 10 分钟硬超时（长连接被掐断）；没有半关闭；正常关闭也打 error 日志；
  每条规则一个永不退出的流量上报协程（删规则后仍在跑，且对已删端口继续上报）；`StoreConn` 忙等；
  `go ctr.Listen()` 吞掉监听错误（端口被占时 AddRule 仍返回成功）；删规则不断开已有连接。
- gost 模式下 TCP 类型中转链仍走自研实现，而 `DelPort` 在 gost 模式只删 gost 服务，**TCP 中转链删不掉、监听泄漏**。

gost 的做法（`github.com/go-gost/x`：forward handler + relay connector / handler，`internal/net.Pipe`）在这些点上都更成熟。

## 目标与非目标

- 目标：用新包 `pkg/forward` 替换 `pkg/connector`，参考 gost 重新实现以下场景，并与内置 gost 节点**线上互通**：
  1. 规则直连：TCP + UDP 端口转发到目标；
  2. 规则经中转：TCP + UDP 经 relay 隧道（TLS 链：relay+tls；TCP 链：relay+tcp）转发到目标；
  3. 中转节点：relay 服务端（TLS 链：tls 监听；TCP 链：tcp 监听），同时兼容旧版明文 TCP 中转协议（`<addr>\n`）。
- 非目标：
  - 不改 gost 模式的行为（`pkg/gost` 不变；gost 模式下 TCP 规则仍直连、TCP 中转链仍由原生实现提供）；
  - 不改控制面 ⇔ agent 的 action 协议（`AddRule` / `AddChain` / `DelRule` 等字段与语义不变）；
  - 不做中转端的鉴权 / 访问控制（明文 TCP 中转与旧版一样是开放的，TLS 链靠 mTLS）；
  - 不兼容旧版自研 TLS 中转（证书已过期，现网本就不通）。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当添加无中转的规则时，应在监听端口同时转发 TCP 与 UDP（`EnableUdp=false` 时只转发 TCP） | `TestRuleDirect` |
| R2 | 当规则经 TLS 中转链时，TCP 与 UDP 都应经 relay+tls 隧道到达目标，使用控制面下发的证书（有 CA 时 mTLS） | `TestRuleViaNativeRelayTLS` |
| R3 | 当规则经 TCP 中转链时，TCP 与 UDP 都应经 relay+tcp 隧道到达目标 | `TestRuleViaNativeRelayTCP` |
| R4 | 原生实现与内置 gost 互通：原生入口 → gost relay+tls 服务端、gost 入口 → 原生 relay+tls 服务端，TCP / UDP 均可用 | `TestInteropNativeToGost` / `TestInteropGostToNative` |
| R5 | 当旧版 agent 用明文 `<addr>\n` 协议连接新的 TCP 中转端口时，应正常转发，且紧跟地址头发送的数据不丢失 | `TestRelayServerLegacyProtocol` |
| R6 | 当目标是「服务端先发数据」的协议（MySQL / SMTP 等）时，经中转转发不应卡住 | `TestRelayServerFirstProtocol` |
| R7 | 当一端半关闭（发完数据后 CloseWrite）时，另一方向的数据应继续完整送达（参考 gost Pipe，半关闭后 10s 超时） | `TestHalfClose` |
| R8 | TLS 中转端口在下发了 CA 时应拒绝没有该 CA 证书的客户端 | `TestRelayTLSRequiresClientCert` |
| R9 | 当端口被占用时 AddRule / AddChain 应同步返回包含 `address already in use` 的错误；同一端口重复添加返回 `already exists`（控制面依赖这两个文本重试） | `TestListenErrors` |
| R10 | 当删除规则 / 中转链时，应释放端口并断开该端口上的已有连接；gost 模式下 TCP 中转链也能删除 | `TestCloseReleasesPortAndConns`；manager 单测 `TestDelPortNativeInGostMode` |
| R11 | 当规则有 TCP 流量时，应按周期（60s）上报 `data/ReportNetworkTraffic`，口径与旧版 / gost 一致（只计规则入口 TCP 双向字节，UDP 与中转端不计）；上报失败的流量留到下个周期；删规则后不再有常驻协程 | `TestTrafficReport` |
| R12 | 当控制面没有下发证书（旧控制面）时，原生 TLS 中转退回本地 `--gost-cert-file` 等文件；文件不可用时 TLS 规则 / 中转链返回明确错误，不影响 TCP | 代码审查 + 待环境验证 |
| R13 | （性能）当规则经中转且最近 60s 内有使用时，新连接应复用预建好的隧道连接，建连只需约 1 个 RTT（不再额外付出 TCP + TLS 握手） | `TestPoolSavesHandshakeRTT`（注入延迟的代理） |
| R14 | （性能）预建连接被中转端关闭（重启 / 超时）后不得被使用；预建连接在 gost relay 服务端同样可用 | `TestPoolDiscardsDeadConns` / `TestPoolWithGostRelay` |
| R15 | （性能）直连与明文 TCP 中转在 Linux 上走 splice 零拷贝，且不影响流量计数 | `BenchmarkThroughput`（Linux 下与关闭 splice 对比）；`TestTrafficReport` |
| R16 | （性能）直连 UDP 会话每个数据报在转发器内不分配内存、不经额外协程切换 | `BenchmarkUDP`（allocs/op） |

## 接口变更

无。`spec.Actions` 不变；agent 启动参数不变（`--gost-cert-file` / `--gost-key-file` / `--gost-ca-file` 的说明改为「原生与内置 gost 共用」）。

兼容性：

- **控制面 ⇔ agent**：action、字段、语义均不变，v1.0.3 不受影响。
- **节点之间（数据面）**：
  - 新中转节点（TCP 链）同时接受 gost relay 协议与旧版 `<addr>\n` 明文协议（按首字节区分：relay 协议首字节恒为版本号 `0x01`，旧协议首字节是地址的可打印字符），旧入口节点不受影响；
  - 新入口节点经 TCP 链时说 relay 协议，**旧版原生 TCP 中转节点不认**：升级顺序为先升级中转节点（或同时升级）；
  - TLS 链：旧原生实现的证书已过期、本就不通；新实现使用控制面下发的证书，与内置 gost 节点互通。

## 数据变更

无。

## 设计

### relay 协议（与 gost 一致，编码复用 `github.com/go-gost/relay`）

- 请求：`VER=1 | CMD=CONNECT(|FUDP) | FEALEN | FEATURES`，features 为 `AddrFeature`（目标地址）+ UDP 时 `NetworkFeature{UDP}`。
- 响应：`VER=1 | STATUS | FEALEN | FEATURES`。
- UDP 在隧道内按数据报分帧：`2 字节长度（大端） | 数据`，双向相同。

客户端（`relayConn`）：建连后**立即**发出请求头（不等第一包数据，避免 gost 默认 `nodelay=false` 在「服务端先说话」协议下卡住），
**不等待响应**直接返回；第一次 `Read` 时再读响应并校验状态。这样客户端先说话的协议不多一个 RTT，服务端先说话的协议也不会死锁。
兼容 gost 服务端（它会把响应缓存到第一次回包时一起发）。

服务端（`RelayServer`）：30s 内读完请求头（含 TLS 握手）；首字节 `0x01` 走 relay 协议，否则按旧协议读一行地址（最长 4KB）。
拨号目标失败回 `StatusNetworkUnreachable`；成功**立即**回 `StatusOK`（gost 客户端两种时机都能处理）。
请求头之后已缓冲的数据随连接一起转发（修复旧实现丢数据）。

### 转发

- `TCPService`：同步监听（错误直接返回）；每个连接拨号上游（直连 `net.Dialer` 10s 超时 / relay 隧道），用 `pipe` 双向转发。
- `pipe`（参考 gost `internal/net.Pipe`）：两个方向各自 `io.CopyBuffer`；一个方向结束后对目标做 `CloseWrite`（不支持则 `Close`），
  并给目标设 10s 读超时等待另一方向收尾；两个方向都结束后关闭两端。不再有固定 10 分钟超时。
- `UDPService`（参考 gost udp listener 的会话模型）：按客户端地址建会话，会话持有一个上游（直连 UDP / relay 隧道内的 UDP）；
  主读循环只把数据报放进会话的队列（满了丢弃），会话协程负责拨号与写上游，另一个协程把上游回包写回客户端；空闲 30s 回收会话。
- 每个服务记录活跃连接 / 会话，`Close` 时关闭监听并断开它们。

### 性能（低延迟 / 高吞吐）

- **预建连接池**（`pool.go`，影响最大）：relay 协议一条隧道只承载一个连接（为与 gost 互通不做多路复用），新连接现场建隧道要先付
  TCP + TLS 握手约 2 个 RTT。经同一中转节点（地址 + TLS 配置）的规则共用一个池，最近 60s 内有使用时保持 4 条已握手、
  未发请求头的空闲连接，取用即发请求头，建连只剩数据的 1 个 RTT；空闲连接 8s 轮换（gost relay 服务端 15s 收不到请求头即断开），
  取用前用非阻塞 `MSG_PEEK` 探活（微秒级）；预建失败指数退避（1s → 30s）；规则全部删除后按引用计数关闭池。
- **零拷贝**：`pipe` 先剥掉本包的包装层（relay 响应先读掉、bufio 中已缓冲数据先写出），两端都是 `*net.TCPConn` 时用
  `TCPConn.ReadFrom`（Linux 上为 splice）分块（256KB）转发并计数；splice 收到即转，分块不增加延迟。TLS 路径用 16KB 池化缓冲区（实现中由 64KB 调整，见下方对比测试）。
- **TLS**：客户端开启会话恢复（LRU 256），重连同一中转节点省证书链校验与签名；证书为 ECDSA P-256，握手开销小。
- **UDP**：直连会话建好后由读循环直接写上游（不经队列与协程切换）；会话按 `netip.AddrPort` 索引，收包与查会话不分配内存；
  排队 / 分帧缓冲区池化；监听 socket 收发缓冲区设为 4MB（受内核上限约束）；单会话缓冲区 16KB（超过 16KB 的数据报会被截断，
  实际网络中极少见，gost 入口默认仅 4KB），大量会话时内存占用为 64KB 方案的 1/4。
- 不做：多路复用（与 gost relay+tls 不互通）；DNS 缓存（会失去 Happy Eyeballs 与系统解析行为，目标多为 IP）。

### 证书

`applyRelayTLS` 在两种模式下都执行：优先控制面下发的 PEM，否则读本地 `--gost-*-file`。原生实现用同一份证书构造
`tls.Config`：服务端有 CA 时 `RequireAndVerifyClientCert`；客户端带上证书、`ServerName` 取下发值、有 CA 时只信任该 CA，否则用系统根证书。
本地文件读不到时原生 TLS 不可用（TLS 规则 / 中转链返回 `relay tls is not configured`），TCP 不受影响。

### 流量统计

`forward.TrafficCounter(port)`：按端口累加字节数（`sync.Map` + `atomic.Int64`）；agent 启动时 `StartTrafficReporter` 起唯一的上报协程，每 60s 对非零端口 `Swap(0)` 后上报，
失败则加回。只有规则入口的 TCP 服务计数。

### manager

- 原生服务统一登记在 `port → closer` 的表里（加锁），重复端口返回 `port N already exists`；
- `DelPort` 先查原生表，没有再在 gost 模式下删 gost 服务（修复 gost 模式 TCP 中转链删不掉）；端口不存在时原生路径保持旧行为返回 nil；
- 删除 `pkg/connector`、`pkg/connector/udp_chain_connector` 与 `common.TmpCert/TmpKey/TmpCA`；
- 规则 / 中转链类型为空按 TCP 处理，未知类型返回错误（旧实现静默忽略、返回成功）；
- （实现中调整）`InitAgent` 恢复规则时单条失败只记录错误、继续处理其它规则，不再 `panic`：
  原生监听改为同步报错后，端口被占或证书不可用会让旧逻辑在启动时崩溃，被 systemd 反复拉起、触发安装脚本回滚。

## 任务

- [x] T1 `pkg/forward`：relay 协议客户端 / 服务端、pipe、TCP / UDP 服务、TLS 配置、流量统计（验证：`go test ./pkg/forward/`）
- [x] T2 互通测试：原生 ⇔ 内置 gost、旧协议、服务端先说话、半关闭、mTLS、端口错误、关闭释放（验证：同上）
- [x] T3 manager 改用 `pkg/forward`，`DelPort` 兼顾 gost 模式；`stander.go` 两种模式都应用证书并启动流量上报；删除 `pkg/connector` 与硬编码证书（验证：`go test ./pkg/manager/ ./pkg/...`、`go build ./...`）
- [x] T4 文档：`docs/agent.md` 转发引擎一节、`controller/CLAUDE.md` 目录表、启动参数说明
- [x] T5 性能：预建连接池、splice 零拷贝、TLS 会话恢复、UDP 快路径与内存（验证：`TestPool*`、`Benchmark*`，Linux 容器内对比）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

自动化验证（macOS，`go test -race`，`pkg/forward` 连续 5 轮稳定通过）：

| # | 结果 | 依据 |
| --- | --- | --- |
| R1 | 通过 | `TestRuleDirect`（TCP 11000 字节回显；UDP 11 / 8000 字节回显） |
| R2 | 通过 | `TestRuleViaNativeRelayTLS`；manager `TestNativeRuleViaTLSChain`（经 `AddChain` / `AddRule` 全链路） |
| R3 | 通过 | `TestRuleViaNativeRelayTCP` |
| R4 | 通过 | `TestInteropNativeToGost`（含服务端先说话的 banner 协议）/ `TestInteropGostToNative` |
| R5 | 通过 | `TestRelayServerLegacyProtocol`（地址行与 600 字节数据同一次写入，完整回显） |
| R6 | 通过 | `TestRelayServerFirstProtocol`（direct / relay+tcp / relay+tls） |
| R7 | 通过 | `TestHalfClose`（发 100000 字节后 CloseWrite，三种上游都收到完整回复） |
| R8 | 通过 | `TestRelayTLSRequiresClientCert` |
| R9 | 通过 | `TestListenErrors`（TCP / UDP / relay 监听冲突）；manager `TestNativeRuleViaTLSChain`（`already exists`） |
| R10 | 通过 | `TestCloseReleasesPortAndConns`、`TestUDPSessionIdle`；manager `TestDelPortNativeChainInGostMode` |
| R11 | 通过 | `TestTrafficReport`（双向计数、上报失败加回、下一周期补报） |
| R12 | 部分通过 | 无证书时返回 `ErrRelayTLSNotConfigured`、不影响 TCP：manager `TestTLSWithoutRelayCert`；读本地文件的回退路径**待环境验证** |

| R13 | 通过 | `TestPoolSavesHandshakeRTT`：单程延迟 30ms（RTT 60ms）下新连接首个往返 154ms → 66ms |
| R14 | 通过 | `TestPoolDiscardsDeadConns`（去掉探活后该用例失败：请求被发进已关闭的连接，EOF）、`TestPoolWithGostRelay` |
| R15 | 通过 | 见下方基准 |
| R16 | 通过 | `BenchmarkUDP/direct`：每次往返 2 allocs，均来自测试的回显服务端（改用 `netip.AddrPort` 前为 7） |

基准（Linux arm64 容器，10 核，回环口，单连接，`-benchtime 2s` 三次取中）：

| 基准 | 结果 | 对比 |
| --- | --- | --- |
| `BenchmarkThroughput/direct` | 9.4 GB/s | 关闭 splice 8.2 GB/s |
| `BenchmarkThroughput/relay+tcp` | 10.5 GB/s | 关闭 splice 6.5 GB/s |
| `BenchmarkThroughput/relay+tls` | 2.5 GB/s | 受 AES-GCM 限制，与关闭 splice 相同 |
| `BenchmarkConnect/relay+tls` | 0.81 ms | 新连接 + 一次往返（本机，主要是握手 CPU） |
| `BenchmarkConnect/relay+tls/pooled` | 0.43 ms | 同上，使用预建连接池 |
| `BenchmarkUDP/direct` | 6.0 µs | 单会话 512B 往返 |
| `BenchmarkUDP/relay+tls` | 12.5 µs | 同上，经 TLS 隧道 |

### 原生 vs 内置 gost 对比

`STANDER_COMPARE=1 go test -run TestCompareNativeVsGost -v ./pkg/forward/`（`compare_test.go`）：同一进程、同一张证书，
分别搭「原生入口 + 原生中转」与「gost 入口 + gost 中转」（与 `--enable-gost` 生产配置相同）。Linux arm64 容器、10 核、回环口，
两轮结果一致（取第一轮）：

| 项目 | 原生 | gost |
| --- | --- | --- |
| 直连吞吐，1 / 32 连接 | 10.8 / 31.5 GB/s，0.15 / 0.30 CPU 秒/GB | 6.2 / 18.3 GB/s，0.28 / 0.45 CPU 秒/GB |
| relay+tls 吞吐，1 / 32 连接 | 2.6 / 8.1 GB/s | 2.5 / 7.2 GB/s |
| 新连接首个往返（RTT 60ms，客户端先发） | 74ms（无连接池 143ms） | 154ms |
| 新连接收到 banner（RTT 60ms，服务端先发） | 76ms | **3s 内收不到**（gost relay 默认 `nodelay=false`，请求头等客户端第一包数据才发） |
| 短连接，relay+tls，32 并发（默认 GOGC） | 4047 次/秒，p99 22ms | 3831 次/秒，p99 22ms |
| UDP 往返 512B，直连 / relay+tls（p50） | 6µs / 11µs | 7µs / 17µs |
| UDP 可往返的最大包 | 16000 | 4000（gost 入口 `readBufferSize: 4096`） |
| 每个空闲长连接，入口 + 中转合计 | 125 KB，7 协程 | 275 KB，9 协程 |

补充实验：
- **转发缓冲区**：64KB 时每个空闲长连接 322KB（比 gost 还高），16KB 时 125KB；TLS 单连接吞吐只降约 10%，32 连接总吞吐不变，故改为 16KB。
- **短连接受 GC 限制**：默认 GOGC 下该项 10 秒内约 2290 次 GC（每次 TLS 握手分配约 200KB）。GOGC=200 / 400 时原生 7430 / 9814 次/秒，
  gost 5993 / 7465 次/秒；缓冲区越小存活堆越小、GC 越频繁，所以 64KB 时默认 GOGC 下为 6400 次/秒。GC 参数是两种实现共同的调优点。
- **gost 的 nodelay**：只给 gost 客户端开 `nodelay` 时，客户端发完请求头会等响应，而 gost 中转端默认等目标回包才发响应，
  客户端先发的协议全部卡住；两端都开时服务端先发可用（144ms），但客户端先发变为 216ms（多 1 个 RTT），且与未开启的老 gost 中转不兼容。
  原生实现「请求头立即发出、不等响应」，两类协议都约 1 个 RTT，且与任意 gost 中转兼容。

`make check`：全绿（生成物无变化、vet / gofmt、全部单测、构建、前端 typecheck、install.sh 场景测试 72 项）。

发现（不在本 spec 范围）：内置 gost 入口的 UDP 监听配置了 `readBufferSize: 4096`（`pkg/gost/gost.go`），
大于 4096 字节的 UDP 数据报在 gost 入口被截断；原生入口无此限制（测试 8000 字节通过）。

待环境验证（需要真实节点）：

1. 原生入口 + 原生 TLS 中转：控制台建 TLS 中转链与经它的规则，`curl` / `nc -u` 实际访问，确认 TCP、UDP 都通，
   `journalctl -u stander-agent | grep forward` 无错误；
2. 原生入口 ⇔ `--enable-gost` 节点互为入口 / 中转，同上验证；
3. 先升级 TCP 中转节点，确认旧版入口仍可经它转发（旧协议兼容），再升级入口；
4. 跨地域链路上对比有无预建连接池的建连耗时（如 `curl -w '%{time_connect} %{time_starttransfer}'` 经规则访问 HTTP 目标）；
   中转节点上 `ss -tn state established | grep <中转端口>` 可看到入口节点保持的预建连接（有流量时约 4 条 / 入口）；
5. 规则有流量 60s 后，控制台流量统计增加；删除规则后端口释放（`ss -lntup | grep <port>` 无输出），已有连接断开；
6. 旧控制面（不下发证书）+ 本地 `/etc/gost/*.pem`：原生 TLS 中转可用；无本地文件时 TLS 规则添加失败、日志有 `relay tls is not configured`。
