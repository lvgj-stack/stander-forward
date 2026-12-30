# 接入转发节点（agent）

agent 和控制面是**同一个二进制** `stander`：不带 `-a` 启动是控制面，带 `-a <控制面地址> -k <节点 key>` 启动是 agent。
节点上的 agent 用节点 key 向控制面注册（`RegisterNode`），接收控制面下发的规则 / 隧道，并定时上报流量（`ReportNetworkTraffic`）。

控制面地址有两种写法：`host:port`（走明文 HTTP，所有版本可用），或 base URL，如 `https://sf.byte.gs`（走 HTTPS，需要 agent v1.1.0+，
见 [spec 0005](../specs/0005-agent-controller-url.md)）。安装命令里的地址不填时有默认值：控制台用 https 打开时是当前 origin，否则是「当前域名:8123」。

## 安装

在控制台「节点」页新建节点，点「安装」，弹窗里会给出带好地址和 key 的一键命令。在目标服务器上以 root 执行：

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/lvgj-stack/stander-forward/main/controller/scripts/install.sh) \
  <控制面地址> <节点 key> [--no-log] [额外 agent 参数，如 --listen-ip / --manager-ip / --enable-gost]
```

脚本下载对应架构（linux amd64 / arm64）的**最新 release**，校验 `sha256sums.txt`，安装到 `/usr/local/bin/stander-agent`，
注册为 systemd 服务 `stander-agent` 并做健康检查。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme/install-dark.webp">
  <img alt="控制台「接入节点」弹窗：控制端地址、节点密钥、一键安装命令和升级命令" src="assets/readme/install-light.webp" width="720">
</picture>

## 升级、回滚、卸载

| 命令 | 作用 |
| --- | --- |
| `install.sh <地址> <key> [参数…]` | 安装；已安装时覆盖安装（换二进制 + 按新参数重写 unit） |
| `install.sh upgrade` | 只换二进制，保留现有 systemd unit（含手工修改）；二进制没变且服务在运行时直接退出 |
| `install.sh rollback` | 恢复上一次安装 / 升级之前的二进制、unit 与 gost 状态 |
| `install.sh uninstall` | 停用并删除 agent（不动独立 gost），并撤销网络调优 |
| `install.sh tune-net` | 只做节点网络调优（见下文「性能调优」） |
| `install.sh untune-net` | 撤销网络调优，按记录的原值恢复 |

通用选项：`--version vX.Y.Z`（默认 latest）、`--base-url <release 地址>`（节点访问 GitHub 慢时换镜像）、`--force`（二进制没变也重启）、
`--no-rollback`（健康检查失败时不自动回滚）、`--tune-net`（安装 / 升级成功后同时做网络调优，控制台安装弹窗可勾选）。
新版本启动后 15 秒内退出会自动回滚到旧版本。

完整行为见 `controller/scripts/install.sh` 文件头和 [spec 0004](../specs/0004-agent-install-upgrade.md)。
执行 `stander-agent --version` 可以看到当前版本。

> spec 里 `From` 为 `agent` / `controller` 的 action 是控制面与已部署 agent 之间的线上协议，
> 不能改名、改字段或改语义；需要新能力时新增 action。

生产环境的 agent 经 `stander-gateway` 接入，网关只放行 `RegisterNode` 和 `ReportNetworkTraffic` 两个接口（见 [deploy.md「自己部署要点」](deploy.md#自己部署要点)）。

## 小磁盘节点的日志设置

agent 默认把日志写到标准错误，按本仓库脚本安装时通常由 systemd 的 journal 收集。agent 自身不创建日志文件。
运行时 `--log-level` 默认为 `3`（Notice），内置 gost 的 `--gost-log-level` 默认为 `warn`。
上游不可达时，频繁的转发连接失败可能产生大量告警。先在节点上以 root 查看最近的报错和磁盘占用：

```bash
journalctl -u stander-agent -n 30 --no-pager
journalctl --disk-usage
du -ah /var/log | sort -rh | head
```

`--disk-usage` 统计整机 journal。也要检查 `/var/log/syslog` 或 `/var/log/messages` 等文件。
**关闭日志只影响之后的输出，不会释放已有日志占用的空间。**
若确认 journal 占用过大且可以删除**所有服务**的旧日志，可运行
[`journalctl --rotate --vacuum-size=100M`](https://man7.org/linux/man-pages/man1/journalctl.1.html)。
这会轮转并清理最旧的归档，100 MiB 是本次归档清理目标，不限制后续增长。

### 安装时关闭

在控制台「节点 → 安装」勾选「关闭日志」，或使用支持该选项的新版安装脚本（自定义脚本地址也需更新）：

```bash
bash install.sh "$CONTROLLER_ADDR" "$NODE_KEY" --no-log
```

使用 `install` 子命令时，开关放在 `--extra` 之外，例如 `bash install.sh install -a "$CONTROLLER_ADDR" -k "$NODE_KEY" --no-log --extra "--enable-gost"`。

`--no-log` 由安装脚本处理。它在 `stander-agent.service` 中设置
[`StandardOutput=null` 和 `StandardError=null`](https://man7.org/linux/man-pages/man5/systemd.exec.5.html)，
丢弃 agent 及内置 gost 的输出，**包括启动错误和崩溃信息**。systemd 仍可记录服务启停，流量上报和健康检查照常运行。

`upgrade` 保留当前日志设置。要恢复输出，取消勾选或去掉 `--no-log`，保留原有版本和其他所需参数，重新执行安装命令。
覆盖安装会重写服务文件，重启会断开已有转发连接。

### 已安装节点直接关闭，无需下载或升级

磁盘空间紧张时，可单独给该服务添加[覆盖配置](https://man7.org/linux/man-pages/man5/systemd.unit.5.html)。
以下命令会重启 agent，建议在可中断转发时执行：

```bash
mkdir -p /etc/systemd/system/stander-agent.service.d
cat > /etc/systemd/system/stander-agent.service.d/90-no-log.conf <<'EOF'
[Service]
StandardOutput=null
StandardError=null
EOF
systemctl daemon-reload
systemctl restart stander-agent
systemctl show stander-agent -p ActiveState -p StandardOutput -p StandardError
```

确认 `ActiveState=active` 且两项输出均为 `null`。手工添加的覆盖配置在重新安装后仍生效。
要撤销上面的配置，只移除刚创建的文件并重启：

```bash
rm /etc/systemd/system/stander-agent.service.d/90-no-log.conf
systemctl daemon-reload
systemctl restart stander-agent
```

如果安装时也使用了 `--no-log`，还需按上一节恢复服务文件中的日志设置。

## 转发引擎

agent 有两套转发实现，控制面下发的规则 / 中转链在两种模式下语义相同：

| | 原生（默认） | 内置 gost（`--enable-gost`） |
| --- | --- | --- |
| 实现 | `controller/pkg/forward`（[spec 0009](../specs/0009-native-relay-rewrite.md)） | gost v3 库 `github.com/go-gost/x` 编译进 stander（[spec 0002](../specs/0002-embedded-gost.md)） |
| 规则直连 | TCP + UDP | TCP + UDP |
| 规则经 TLS 中转链 | TCP + UDP 走 relay+tls 隧道 | 同左 |
| 规则经 TCP 中转链 | TCP + UDP 走 relay+tcp 隧道 | 直连目标，不经中转 |
| 中转节点 | relay 服务端；TCP 链兼容旧版明文协议 `<addr>\n` | TLS 链用 gost relay 服务；TCP 链用原生实现 |

两套实现在节点之间说**同一个 relay 协议**（[`github.com/go-gost/relay`](https://github.com/go-gost/relay)），
原生节点与 gost 节点可以互为入口 / 中转。原生实现参考 gost：TCP 半关闭（一端发完后另一方向最多再等 10 秒）、
UDP 按客户端地址建会话（空闲 30 秒回收）、删除规则时断开该端口上的已有连接。
流量只统计规则入口的 TCP 双向字节，每 60 秒上报一次（与 gost 口径一致）。

原生实现针对延迟与吞吐做了这些处理（细节与基准见 spec 0009「性能」）：

- **预建连接池**：规则经中转且最近 60 秒有使用时，入口节点对每个中转节点保持约 4 条已完成 TCP + TLS 握手的空闲连接（8 秒轮换），
  新连接拿来即用，建连从约 2 个 RTT 降到 1 个 RTT。中转节点上因此会看到入口节点的少量常驻连接，属正常现象。
- **零拷贝**：直连与 TCP 中转在 Linux 上用 splice 转发；TLS 中转用 16KB 池化缓冲区（空闲长连接内存约为 gost 的一半），开启 TLS 会话恢复。
- **UDP**：直连会话在收包循环里直接转发，不分配内存；单个数据报上限 16KB（更大的会被截断）。

安装脚本发现 unit 带 `--enable-gost` 且独立 `gost` 服务在运行时，会先停用它，避免抢端口。

> 原生 TCP 中转链升级注意：新入口节点经 TCP 链时说 relay 协议，旧版（v1.0.x）原生中转节点不认识，
> 请**先升级中转节点**（新中转节点同时兼容新旧协议）。旧版原生 TLS 中转使用的内置证书已于 2025-03-28 过期，本就不通，升级后改用控制面下发的证书。

### 性能调优

见 [spec 0010](../specs/0010-agent-perf-tuning.md)。

**GC**：agent 默认把 GC 百分比调到 400（TLS 握手分配多，默认 100 时短连接吞吐约减半），
同时把内存软上限设为可用内存（cgroup 限制与物理内存取小）的 1/2、最低 64MiB，堆接近上限时 GC 自动变频繁，不会因此 OOM。
启动日志 `gc: GOGC=…, memory limit=…` 显示实际生效值。设置了 `GOGC` / `GOMEMLIMIT` 环境变量时以环境变量为准，显式传参时以参数为准。

| agent 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--gogc` | `400` | GC 百分比；`0` 表示不调整 |
| `--memory-limit` | `0` | 内存软上限（MiB）；`0` 自动，`-1` 不设置 |

**节点网络调优**（可选，`install.sh tune-net` 或安装 / 升级时加 `--tune-net`）：写入 `/etc/sysctl.d/99-stander-net.conf` 并立即生效。
内核支持时启用 BBR + fq（同时写 `/etc/modules-load.d/stander-bbr.conf`，重启后自动加载模块），并把 TCP 收发窗口上限调到 32MB、
关闭空闲后慢启动（连接池里的隧道连接复用时不降速）、开启 MTU 探测、加大 accept 队列；`net.core.rmem_max` 调大后 UDP 4MB 的 socket 缓冲才能生效。
配置文件头部以注释记录了各项原值，`install.sh untune-net`（或 `uninstall`）删除配置并按原值恢复。
容器 / OpenVZ 等没有权限的环境下，未生效的参数会列在警告里，不影响安装。

### 隧道证书

节点之间 relay+tls 隧道用的证书由**控制面在节点注册时下发**，原生实现与内置 gost 共用，agent 不再需要本地证书文件：

- 默认：控制面首次启动时自动生成一张自签证书（同时作为 CA），保存在数据库表 `system_settings`
  （启动时自动建表，数据库账号需要 CREATE 权限）。隧道两端互相校验证书（mTLS），
  没有这张证书的客户端无法使用 relay 端口。
- 指定证书：在 `stander.yaml` 里配置 `RelayTLS`（见 [`controller/etc/stander.example.yaml`](../controller/etc/stander.example.yaml)），
  控制面改为下发这份证书。不配 `CAFile` 时与旧版 gost 部署行为一致（系统根证书校验、不开启 mTLS）。
- 控制面没有下发证书时（证书初始化失败），TLS 规则 / 中转链不可用（原生模式添加失败：`relay tls is not configured`），TCP 不受影响。
  agent 不再读取本地证书文件（spec 0012）。

agent 只在启动注册时获取证书，控制面换证书后需要重启所有 agent。

| agent 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--enable-gost` | `false` | 使用内置 gost 引擎转发 |
| `--gost-cert-file` / `--gost-key-file` / `--gost-ca-file` | — | 已废弃并忽略（spec 0012），保留只为带着它们的旧 unit 仍能启动 |
| `--gost-log-level` | `warn` | 内置 gost 的日志级别 |

### 从旧版本（agent + 独立 gost 进程）升级

分阶段操作，保证升级期间新旧节点的隧道互通，步骤见私有部署仓库 k8s-deploy 的 `stander/README.md`「升级到内置 gost（一次性）」。
