# 0002 agent 内置 gost 引擎，隧道证书由控制面下发

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller / deploy

## 背景

`--enable-gost` 模式下，agent 依赖每台节点上单独部署的 gost 二进制（`scripts/install_gost.sh`）：

- agent 通过 `127.0.0.1:19123` 的 gost HTTP API 下发服务 / 链路，gost 再通过 HTTP observer 回调 agent 的
  `data/ObserverNetworkTraffic` 上报流量。两个进程、两套生命周期，gost 重启后配置全部丢失。
- relay+tls 隧道证书由安装脚本从 `https://file.byte.gs/{certFile,key}.pem` 下载。**这两个地址现已 404**，
  新节点拿不到证书；且私钥曾公开可下载，任何人都能用它连 relay 端口当代理。
- `ObserverNetworkTraffic` 在 agent 上不校验 `X-Key`（spec 中 `From: Gost`），能访问 agent 端口的人可以伪造流量上报，
  经 agent 以节点 key 转报给控制面计费。

## 目标与非目标

- 目标：gost 以 Go 库（`github.com/go-gost/x`）编译进 stander，agent 进程内创建转发服务；隧道证书由控制面在注册时下发；
  升级期间新旧节点隧道互通。
- 非目标：替换自研的原生 TCP / TLS 转发（不带 `--enable-gost` 的节点行为不变）；证书在线轮换（换证书需重启 agent）；
  agent ↔ 控制面链路改 HTTPS。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 agent 带 `--enable-gost` 启动时，应在进程内完成 TCP / UDP 直连转发与经 relay+tls 隧道的转发，不再需要独立 gost 进程 | `pkg/gost` 单测 `TestForwardRuleDirect` / `TestForwardRuleViaRelayTLS`；集群手工验证 |
| R2 | 当规则有流量时，应每 60s 按规则端口把 TCP 服务的流量增量上报 `data/ReportNetworkTraffic`（口径与旧版一致：UDP、中转服务不计） | `TestTrafficReport`；集群手工验证 |
| R3 | 当控制面未配置 `RelayTLS` 时，应在首次启动生成自签证书（兼作 CA）存入 `system_settings`，多副本并发启动也只生成一份，重启后复用 | `pkg/relaytls` 单测；`TestLoadOrCreateMySQL`（需 MySQL）；集群手工验证 |
| R4 | 当 `stander.yaml` 配置 `RelayTLS` 时，应下发该证书；未配 `CAFile` 时不开启 mTLS、用系统根证书校验对端（与旧 gost 一致） | `TestLoadFiles`；集群手工验证 |
| R5 | 当 agent 注册时，`RegisterNode` 响应应携带 `RelayTLS`；agent 用它建隧道，下发了 CA 时 relay 端口拒绝没有该 CA 证书的客户端 | `TestRelayTLSServerRequiresClientCert`；集群手工验证 |
| R6 | 当控制面未下发证书（旧控制面 / 证书初始化失败）时，agent 应退回本地 `--gost-cert-file` 等文件；控制面证书初始化失败不应导致控制面退出 | 集群手工验证 |
| R7 | 注册响应中的私钥不得出现在 agent / 控制面日志中；只给声明 `WantRelayTLS` 的新 agent 下发（v1.0.3 会整体打印注册响应） | `TestRelayTLSFor`；集群手工验证（`grep -c "PRIVATE KEY"`） |
| R8 | 已部署的 v1.0.3 agent 在新控制面下行为不变 | 兼容性分析（下文） |

## 接口变更

修改（新增可选请求 / 响应字段）：

```go
{Group: "node", Name: "RegisterNode", From: Agent, Req: req.RegisterNodeReq{}, Resp: resp.RegisterNodeResp{}, ...}

type RegisterNodeReq struct {
	...
	WantRelayTLS bool `json:"WantRelayTLS,omitempty"` // 新增：新 agent 恒为 true，控制面据此才返回 RelayTLS
}

type RegisterNodeResp struct {
	Chains   []*ChainVO
	Rules    []*RuleVO
	RelayTLS *RelayTLSVO `json:",omitempty"` // 新增
}

type RelayTLSVO struct {
	CA         string `json:",omitempty"` // 为空：系统根证书校验对端，不开启 mTLS
	Cert       string
	Key        string
	ServerName string
}
```

删除：

```go
{Group: "data", Name: "ObserverNetworkTraffic", From: Gost, ...}   // 连同 req.ObserverNetworkTrafficReq、spec.Gost 调用方
```

兼容性：

- `RegisterNode` 只新增可选字段：新 agent 连旧控制面时 `WantRelayTLS` 被忽略、`RelayTLS` 为空，退回本地证书。
  v1.0.3 agent 不带 `WantRelayTLS`，控制面不给它下发证书——v1.0.3 会把注册响应原样打进日志（测试环境实测），否则私钥会落到所有旧节点的日志里。
- `ObserverNetworkTraffic` 的调用方是**同一台节点上**的外部 gost 进程，不是控制面与 agent 之间的协议：
  v1.0.3 agent 自带该接口，不受影响；新 agent 内置 gost、不再有外部 gost 调用它。保留它只会留下一个免鉴权、可伪造流量计费的入口，因此删除。
  `spec.Gost` 调用方随之删除，agent 侧所有接口统一校验 `X-Key`。

## 数据变更

新增表 `system_settings`（`controller/scripts/db_init.sql` 末尾）：通用键值配置，目前只有 `relay_tls` 一行（JSON：CA / Cert / Key / ServerName）。

- 控制面启动时执行 `CREATE TABLE IF NOT EXISTS`（不用 AutoMigrate：多副本并发建表会报 Table already exists），需要 CREATE 权限；
  没有权限时可按 DDL 手工建表。
- 只被 `pkg/relaytls` 使用，模型定义在该包内，**不加入 `make dal`**（dal 生成按表白名单，现有生成物不变）。

## 设计

- `pkg/gost`：按需注册 gost 组件（tcp / udp 转发、relay、tls 监听 / 拨号）；`AddService` / `DeleteService` / `AddChain` 与 gost API
  的 createService / deleteService / createChain 流程一致（解析配置 → 注册 registry → Serve）；进程内 observer 直接调用上报函数。
  服务命名沿用 `tcp-<port>` / `udp-<port>` / `chain-<port>`，错误文本保留 `already exists` / `not found`（manager 依赖）。
- `pkg/relaytls`（控制面）：`Init` 优先读 `RelayTLS` 文件，否则 `LoadOrCreate`（建表 → 读 → 不存在则生成并 `ON CONFLICT DO NOTHING` 插入 → 重读）。
  证书为 ECDSA P-256 自签、`IsCA`、SAN = `stander-relay`、有效期 20 年、同时用于服务端与客户端认证。
- agent 启动顺序：`gost.Init` → `RegisterNode` → `applyRelayTLS`（下发证书写入 0700 临时目录、文件 0600；否则用本地文件）→ `manager.InitAgent`。
- 日志：`client` 不打印 `RegisterNode` 响应体，`RunAgent` 只打印摘要。
- 删除对 `file.byte.gs` 的证书下载和 `scripts/install_gost.sh`。
- 部署：生产控制面挂载可选 Secret `stander-relay-tls` 到 `/etc/stander-relay`（`optional: true`），升级步骤见 `deploy/k8s/README.md`。

## 任务

- [x] T1 `pkg/gost`：嵌入 gost、转发 / 中转 / 流量上报（验证：`go test -race ./pkg/gost`）
- [x] T2 `manager` 改用 `pkg/gost`，删除 gost HTTP 客户端与 `ObserverNetworkTraffic`（验证：`TestHandlersMatchSpec`、`make gen`）
- [x] T3 `pkg/relaytls` + `RegisterNode` 下发 + `system_settings` DDL（验证：`go test ./pkg/relaytls`，MySQL 用例本地 docker 跑通）
- [x] T4 agent 应用下发证书、本地文件兜底、日志脱敏（验证：集群手工验证 R5–R7）
- [x] T5 部署清单可选证书挂载、README / 升级手册（验证：`kubectl kustomize deploy/k8s`）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

- `make check`：全绿。`go.mod` 因 gost 依赖升到 go 1.24.0，vet 新增的 printf 检查暴露 `udp_connector.go` 把地址当格式串，已改为 `fmt.Fprint`。
- R1 / R2 / R5：单测通过（`-race`）。集群隔离命名空间（临时 MySQL + 2 控制面副本 + 2 agent，验证后已删除）：
  直连与经隧道的 TCP / UDP（kube-dns 查询）、HTTP 均通；test-in → test-out:40100 隧道连接存在；60s 后三条规则流量上报，
  经隧道规则按入口 + 中转倍率计费。
- R3：本地 MySQL 8 上 8 副本并发 × 5 轮只生成一行；集群 2 副本首次启动拿到同一证书；全部重启后证书指纹不变、规则自动恢复。
- R4：配置证书 + CA → 下发该证书、mTLS 开启、隧道正常；只配证书（ServerName sf.byte.gs）→ mTLS 关闭、
  客户端按系统根证书校验（自签证书按预期校验失败，生产使用公有证书）。
- R5：无客户端证书 → `certificate required`；非本 CA 证书 → `unknown ca`。
- R6：`RelayTLS` 指向不存在的文件 → 控制面正常启动并记录错误；agent 退回本地文件。
  注意：本地也没有证书时，agent 在 `InitAgent` 创建 TLS 链路失败后 panic（`InitAgent` 既有行为：任一规则失败即 panic），本 spec 未改变。
- R7：修复前 agent 日志含 2 处私钥；修复后 agent / 控制面日志均为 0。
- R8：v1.0.3 agent 不解析 `RelayTLS`；控制面其余 `From: Agent` 接口未变。
- 合并后测试环境复验（sha-5e9df11）发现 v1.0.3 会把注册响应（含私钥）整体打印两次，补充 `WantRelayTLS` 门控（R7），见下方发布记录。
- 附带发现（与本 spec 无关、未修改）：原生模式 `TLSConnector` 硬编码的 `byte.gs` 证书（`pkg/common/connector.go`，ZeroSSL）
  已于 2025-03-28 过期，原生模式 TLS 链路因此不通（v1.0.3 同样）；需要另开 spec 让原生模式也改用下发证书。
- 以上集群验证基于整合 main（0001 接口层重构）之前的实现；整合后的代码经 `make check` 与本地端到端（假控制面 + 真实二进制）复验，待合并后在测试环境再跑一遍。

## 发布记录

- 2026-12-07 测试环境（`latest` = sha-453e105）复验：
  - 新 agent `relay tls provided: true`；原生模式直连 TCP / UDP 转发与流量上报正常。
  - v1.0.3 agent：注册响应不含 `RelayTLS`、日志无私钥；规则下发、TCP 转发、60s 流量上报计费正常。
  - 验证用的节点 / 规则 / 链路及临时 Pod 已删除。
- 2026-12-07 生产：控制面与 admin 升级到 `sha-453e105`，web 保持 `sha-cb347f3`（自 cb347f3 起无改动）。
  - 生产没有 `stander-relay-tls` Secret，控制面走自动生成证书（`system_settings` 已自动建表）。
  - 生产 agent 未动，仍是 v1.0.3；升级前后 `data/ReportNetworkTraffic` 均返回 200。
  - 回滚：`deploy/k8s/kustomization.yaml` 中 controller / admin 改回 `sha-cb347f3` 后 `kubectl apply -k deploy/k8s`。
    `system_settings` 表旧版不读，可保留；可选的证书挂载不影响旧版。
- agent 升级（`deploy/k8s/README.md` 阶段 0–3）尚未进行：
  - 需要发新 GitHub release，并更新 `install.sh` 里的下载地址。
  - 需要逐台登录节点。若要保持与旧 gost 节点的隧道互通，先取出节点上的 `/etc/gost` 旧证书配置阶段 1。
