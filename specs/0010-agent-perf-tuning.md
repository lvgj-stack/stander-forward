# 0010 agent 性能调优：Go 1.26 + GC 参数 + 节点网络调优

- 状态：已完成
- 负责人：
- 涉及模块：controller（agent）/ scripts / web / CI

## 背景

spec 0009 的「原生 vs 内置 gost 对比」发现：

- **短连接吞吐主要受 GC 限制**：每次 TLS 握手约分配 200KB，默认 `GOGC=100` 下 10 秒压测触发约 2300 次 GC；
  `GOGC=400` 时原生短连接从 4047 升到 9814 次/秒。
- **对比是在 Go 1.26 下测的，但线上二进制由 Go 1.24 编译**（`go.mod` 为 `go 1.24.0`，release / check workflow 用
  `go-version-file`，镜像用 `golang:1.24-alpine`）。Go 1.26 默认启用 Green Tea GC，官方给出的 GC 开销降低 10–40%。
  实测（见验收记录）对短连接场景帮助很小，主要收益来自调高 GOGC；升级工具链仍然要做，以保持与测试环境一致并获得安全补丁。
- 跨境链路上真正的瓶颈多是丢包与 RTT：BBR 拥塞控制、更大的 TCP 窗口比转发代码本身的优化收益大；
  `udpSocketBuffer`（4MB）也受内核 `net.core.rmem_max`（默认约 208KB）限制而不生效。

## 目标与非目标

- 目标：
  1. 构建工具链升级到 Go 1.26（CI、release、镜像）。
  2. agent 启动时调高 GC 阈值，并按机器 / cgroup 内存设软上限兜底；可用参数或环境变量覆盖。
  3. install.sh 提供**可选**的节点网络调优（BBR + fq + TCP 窗口等 sysctl），可单独执行、可撤销；控制台安装弹窗可勾选。
- 非目标：
  - 不改控制面进程的 GC（跑在 K8s，内存由 limits 管）。
  - 不默认修改节点系统参数（必须显式 `--tune-net`）。
  - kTLS、UDP 批量收发、nftables 内核转发、QUIC 传输等留给后续 spec。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 CI / release / 镜像构建时，应使用 Go 1.26.x 最新补丁版 | `go.mod`、workflow、Dockerfile 审阅；`make check` 通过 |
| R2 | 当 agent 启动且未指定参数、未设置 `GOGC` 环境变量时，应设置 GC 百分比为 400 | 单测 `TestPlanGC` |
| R3 | 当 agent 启动且未设置 `GOMEMLIMIT` 时，应把内存软上限设为可用内存（cgroup 限制与物理内存取小）的 1/2，最低 64MiB；拿不到内存信息时不设置 | 单测 `TestPlanGC`、`TestParseCgroupLimit` |
| R4 | 当设置了 `GOGC` / `GOMEMLIMIT` 环境变量且未显式传对应参数时，应保留环境变量的设置；显式传参时以参数为准 | 单测 `TestPlanGC` |
| R5 | 当传 `--gogc 0` / `--memory-limit -1` 时，应分别不调整 GC 百分比 / 不设内存上限 | 单测 `TestPlanGC` |
| R6 | 当执行 `install.sh tune-net` 或安装 / 升级带 `--tune-net` 时，应写入 `/etc/sysctl.d/99-stander-net.conf` 并立即生效；内核支持 BBR 时启用 bbr + fq，并写 `/etc/modules-load.d/stander-bbr.conf` 让重启后自动加载 | `install_test.sh`：`test_tune_net*` |
| R7 | 当内核不支持 BBR 时，应跳过拥塞控制相关项并给出警告，其余项照常写入 | `test_tune_net_no_bbr` |
| R8 | 当部分 sysctl 无权限（容器 / OpenVZ）时，应警告但不让安装 / 升级失败 | `test_tune_net_sysctl_fail` |
| R9 | 写入的配置文件应以注释记录各项的原值，便于手工恢复；`install.sh untune-net` 与 `uninstall` 应删除这两个文件并按原值恢复 | `test_untune_net`、`test_uninstall` |
| R10 | 当控制台安装弹窗勾选「网络调优」时，安装命令与升级命令都应追加 `--tune-net` | `make web-check`；页面操作 |

## 接口变更

无。agent 新增启动参数：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--gogc` | `400` | GC 百分比；`0` 表示不调整（沿用 `GOGC` 环境变量或 Go 默认 100） |
| `--memory-limit` | `0` | 内存软上限（MiB）；`0` 自动（可用内存的 1/2），`-1` 不设置 |

install.sh 新增：通用选项 `--tune-net`；子命令 `tune-net`、`untune-net`。

兼容性：不涉及 agent ↔ 控制面协议。旧版 agent 不认识 `--gogc`，但这两个参数不会出现在安装命令里（默认值即生效）。
`--tune-net` 由脚本消费，不会写进 agent 的 ExecStart。

## 数据变更

无。

## 设计

### GC（`controller/pkg/tune`）

`plan(cfg, explicit, env, totalMem) → (gogc, limit)` 为纯函数，`ApplyGC` 读取环境变量与内存后调用
`debug.SetGCPercent` / `debug.SetMemoryLimit` 并打一行日志。可用内存（Linux）：
cgroup v2 `/sys/fs/cgroup/memory.max`、v1 `/sys/fs/cgroup/memory/memory.limit_in_bytes`（`max` 或 ≥ 物理内存视为不限）与
`sysinfo` 物理内存取小；其他系统不自动设上限。

为什么是 400 + 1/2 内存：`GOGC` 只决定两次 GC 之间垃圾能涨多少，存活内存不变；内存上限是软上限，
堆接近上限时 GC 自动变频繁（Go 把这时的 GC CPU 限制在约 50%），不会因此 OOM。1000 条空闲长连接的存活内存约 125MB，
512MB 的机器上限为 256MB，仍有余量。

### 网络调优（install.sh）

```
net.core.default_qdisc = fq                       # BBR 可用时
net.ipv4.tcp_congestion_control = bbr             # BBR 可用时
net.core.rmem_max = 33554432                      # 32MB：1Gbps × 250ms 的 BDP；也让 UDP 4MB 缓冲生效
net.core.wmem_max = 33554432
net.ipv4.tcp_rmem = 4096 131072 33554432
net.ipv4.tcp_wmem = 4096 65536 33554432
net.ipv4.tcp_slow_start_after_idle = 0            # 连接池里空闲的隧道连接复用时不回到慢启动
net.ipv4.tcp_mtu_probing = 1                      # 绕过 PMTU 黑洞
net.core.somaxconn = 4096                         # 短连接突发时的 accept 队列
net.ipv4.tcp_max_syn_backlog = 8192
```

- BBR 检测：`modprobe tcp_bbr`（失败忽略），再看 `net.ipv4.tcp_available_congestion_control` 是否含 `bbr`。
- 生效：`sysctl -e -p <文件>`，失败只警告。`default_qdisc` 只影响之后创建的 qdisc；BBR 自 4.13 起自带 pacing，不依赖 fq。
- 原值记录为文件头注释 `# 原值 key = value`；`untune-net` 删除文件后逐项按原值 `sysctl -w` 恢复。
- `--tune-net` 在安装 / 升级成功（或二进制未变化）后执行；健康检查失败回滚时不执行。
- 测试可用 `STANDER_SYSCTL_DIR`、`STANDER_MODULES_DIR` 覆盖目录。

## 任务

- [x] T1 Go 1.26：`go.mod`、`Dockerfile`、check / release workflow（验证：`make check`）
- [x] T2 `pkg/tune` + `main.go` 参数（验证：`go test ./pkg/tune/`）
- [x] T3 install.sh `--tune-net` / `tune-net` / `untune-net`，uninstall 清理（验证：`make script-check`）
- [x] T4 控制台安装弹窗「网络调优」勾选项（验证：`make web-check`）
- [x] T5 文档：`docs/agent.md`
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

环境：macOS 本机单测与脚本测试；Linux 验证在 OrbStack 容器（arm64，10 核）。

| # | 结果 |
| --- | --- |
| R1 | `go.mod` 为 `go 1.26.0`；check / release workflow 改为 `go-version: '1.26.x'` + `check-latest`；镜像 `golang:1.26-alpine`。hertz 依赖的 `bytedance/sonic` v1.12.0 在 Go 1.26 / amd64 上链接失败（引用了已删除的 `encoding/json.unquoteBytes`；本机 arm64 不受影响，CI 才暴露），升级到 v1.15.5；`make build` 增加 linux amd64 / arm64 完整链接检查，防止再次漏掉。amd64 容器中 `go vet` + `go test ./...` 通过 |
| R2–R5 | `TestPlanGC`、`TestParseCgroupLimit` 通过。Linux 容器实测启动日志：`--memory 512m` → `GOGC=400, memory limit=256MiB`；`--memory 128m` → 上限 64MiB；不限 → 物理内存 16029MiB 的一半；`GOGC=150 GOMEMLIMIT=100MiB` 环境变量 → 保留 150 / 100MiB；环境变量 + `--gogc 200 --memory-limit -1` → 200 / off |
| R6–R9 | `install_test.sh` 新增 8 个场景全部通过（共 108 项断言）；shellcheck（Docker `koalaman/shellcheck:stable`）无告警，并顺带修了一处已有的 SC2337。真实内核（容器）验证：特权容器中各项写入并读回一致，`untune-net` 恢复原值；非特权容器中逐项列出未生效的参数且退出码为 0（busybox `sysctl -p` 失败时也返回 0，因此改为逐项读回校验）。**BBR 启用路径待真实节点验证**：OrbStack 内核没有 `tcp_bbr`，只验证了「不支持 BBR」分支 |
| R10 | `make web-check` 通过；勾选后安装与升级命令都追加 `--tune-net`。页面效果待控制台部署后确认 |

短连接（relay+tls 新建连接 + 一次往返，32 并发，`TestCompareNativeVsGost/short-connections`，每组 2 轮取均值）：

| 工具链 / GOGC | native | gost | native p50 |
| --- | --- | --- | --- |
| Go 1.24，默认 100（当前线上） | 4027 次/秒 | 3572 次/秒 | 7.4ms |
| Go 1.26，默认 100 | 3969 次/秒 | 3698 次/秒 | 7.4ms |
| Go 1.24，400 | 9044 次/秒 | 7135 次/秒 | 3.1ms |
| **Go 1.26，400（本 spec）** | **9814 次/秒** | 7510 次/秒 | **2.9ms** |

结论：调高 GOGC 让短连接吞吐提升约 2.4 倍、p50 延迟从 7.4ms 降到 2.9ms；Go 1.26 本身在默认 GOGC 下与 1.24 持平，在 GOGC=400 下再快约 8%。

待环境验证：

1. 在一台真实节点（内核 ≥ 4.9）执行 `install.sh tune-net`，确认 `sysctl net.ipv4.tcp_congestion_control` 为 `bbr`、`lsmod | grep tcp_bbr` 有输出，重启后仍生效；再执行 `untune-net` 确认恢复。
2. 发布新版本后观察 agent 内存：`systemctl status stander-agent` 的 Memory 不应超过启动日志里的 memory limit 太多。
