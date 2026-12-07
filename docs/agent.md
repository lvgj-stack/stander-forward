# 接入转发节点（agent）

agent 和控制面是**同一个二进制** `stander`：不带 `-a` 启动是控制面，带 `-a <控制面地址> -k <节点 key>` 启动是 agent。
节点上的 agent 用节点 key 向控制面注册（`RegisterNode`），接收控制面下发的规则 / 隧道，并定时上报流量（`ReportNetworkTraffic`）。

控制面地址有两种写法：`host:port`（走明文 HTTP，所有版本可用），或 base URL，如 `https://sf.byte.gs`（走 HTTPS，需要 agent v1.1.0+，
见 [spec 0005](../specs/0005-agent-controller-url.md)）。安装命令里的地址不填时有默认值：控制台用 https 打开时是当前 origin，否则是「当前域名:8123」。

## 安装

在控制台「节点」页新建节点，点「安装」，弹窗里会给出带好地址和 key 的一键命令。在目标服务器上以 root 执行：

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/lvgj-stack/stander-forward/main/controller/scripts/install.sh) \
  <控制面地址> <节点 key> [额外 agent 参数，如 --listen-ip / --manager-ip / --enable-gost]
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
| `install.sh uninstall` | 停用并删除 agent（不动独立 gost） |

通用选项：`--version vX.Y.Z`（默认 latest）、`--base-url <release 地址>`（节点访问 GitHub 慢时换镜像）、`--force`（二进制没变也重启）、
`--no-rollback`（健康检查失败时不自动回滚）。新版本启动后 15 秒内退出会自动回滚到旧版本。

v1.0.3 老脚本装的节点直接执行 `upgrade` 即可。完整行为见 `controller/scripts/install.sh` 文件头和 [spec 0004](../specs/0004-agent-install-upgrade.md)。
执行 `stander-agent --version` 可以看到当前版本。

> spec 里 `From` 为 `agent` / `controller` 的 action 是控制面与已部署 agent 之间的线上协议，
> 不能改名、改字段或改语义；需要新能力时新增 action。

生产环境的 agent 经 `stander-gateway` 接入，网关只放行 `RegisterNode` 和 `ReportNetworkTraffic` 两个接口（见 [`deploy/k8s/README.md`](../deploy/k8s/README.md)）。

## 转发引擎：内置 gost

agent 默认使用自研的 TCP / TLS 转发实现；加 `--enable-gost` 后改用**内置的 gost v3 引擎**
（以 Go 库 `github.com/go-gost/x` 的形式编译进 stander，不需要再单独安装 / 运行 gost）。
安装脚本发现 unit 带 `--enable-gost` 且独立 `gost` 服务在运行时，会先停用它，避免抢端口。

### 隧道证书

节点之间 relay+tls 隧道用的证书由**控制面在节点注册时下发**，agent 不再需要本地证书文件：

- 默认：控制面首次启动时自动生成一张自签证书（同时作为 CA），保存在数据库表 `system_settings`
  （启动时自动建表，数据库账号需要 CREATE 权限）。隧道两端互相校验证书（mTLS），
  没有这张证书的客户端无法使用 relay 端口。
- 指定证书：在 `stander.yaml` 里配置 `RelayTLS`（见 [`controller/etc/stander.example.yaml`](../controller/etc/stander.example.yaml)），
  控制面改为下发这份证书。不配 `CAFile` 时与旧版 gost 部署行为一致（系统根证书校验、不开启 mTLS）。
- 控制面是旧版本、没有下发证书时，agent 退回使用本地文件（下面的 `--gost-*-file` 参数）。

agent 只在启动注册时获取证书，控制面换证书后需要重启所有 agent。

| agent 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--enable-gost` | `false` | 使用内置 gost 引擎转发 |
| `--gost-cert-file` | `/etc/gost/certFile.pem` | 控制面未下发证书时使用的本地证书 |
| `--gost-key-file` | `/etc/gost/key.pem` | 同上，私钥 |
| `--gost-ca-file` | 空 | 同上，CA；留空使用系统根证书 |
| `--gost-log-level` | `warn` | 内置 gost 的日志级别 |

### 从旧版本（agent + 独立 gost 进程）升级

分阶段操作，保证升级期间新旧节点的隧道互通，步骤见 [`deploy/k8s/README.md`「升级到内置 gost」](../deploy/k8s/README.md#升级到内置-gost一次性)。
