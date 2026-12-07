# 0004 agent 安装 / 升级脚本重构与 release 流水线

- 状态：已完成
- 负责人：lvgj-stack
- 涉及模块：controller / web / deploy / CI

## 背景

`controller/scripts/install.sh` 只能做全新安装，已部署的节点无法用它升级：

- 下载地址写死 `releases/download/v1.0.3/stander`；且 `/usr/local/bin/stander-agent` 已存在时**跳过下载**，重复执行只会重写 unit。
- 下载失败判断写在 `if` 之后（`$?` 永远是 `if` 的结果），`curl -L` 不带 `-f`，404 页面会被当成二进制装上。
- 没有备份 / 回滚、没有健康检查；`--enable-gost` 节点上的独立 gost 不停掉会和内置 gost 抢端口（spec 0002 的升级手册要人工处理）。
- 没有 agent 发布流水线，release 只有手工上传的 amd64 `stander`；二进制没有版本号，节点上无法确认装的是哪个版本。

## 目标与非目标

- 目标：一个脚本覆盖安装、升级、回滚、卸载；已部署节点（含 v1.0.3 老脚本装的）直接执行即可升级；推 tag 自动产出多架构 release。
- 非目标：agent 自动升级 / 控制面远程触发升级（需要新协议）；agent 向控制面上报版本；修改 agent 线上协议；
  非 systemd 系统。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当在未安装的节点执行 `install.sh <地址> <密钥> [额外参数]`（前端现有命令格式）时，应下载对应架构的最新 release、写 systemd unit 并启动 | `install_test.sh` 用例 fresh install；节点手工验证 |
| R2 | 当在已安装的节点再次执行安装命令时，应备份当前二进制与 unit，替换二进制、按新参数重写 unit 并重启（即「覆盖安装 = 升级」） | `install_test.sh` reinstall |
| R3 | 当执行 `install.sh upgrade` 时，应保留现有 unit（含手工修改）只替换二进制；未安装时报错退出 | `install_test.sh` upgrade / upgrade-not-installed |
| R4 | 当下载的二进制与已装的一致且服务在运行时，`upgrade` 应直接退出不重启；`--force` 时照常重启 | `install_test.sh` upgrade-same |
| R5 | 当指定 `--version vX.Y.Z` 时应安装该版本；未指定时安装 GitHub latest release；release 里没有 `stander-linux-<arch>` 而架构为 amd64 时，应回退到旧资产名 `stander`（v1.0.3） | `install_test.sh` version / legacy-asset |
| R6 | 当 release 带 `sha256sums.txt` 时应校验，不一致则中止且不改动节点；下载失败 / 不是 ELF 文件时同样中止 | `install_test.sh` checksum-mismatch / download-fail |
| R7 | 当新二进制启动后在健康检查窗口内退出（服务非 active 或主进程变化）时，应自动恢复旧二进制与 unit 并重启旧版本，脚本返回非 0；`--no-rollback` 时只报错 | `install_test.sh` health-fail-rollback |
| R8 | 当 unit 带 `--enable-gost` 且独立 `gost` 服务在运行时，应先 `disable --now gost`（不删文件）；回滚时重新启用 | `install_test.sh` gost |
| R9 | 当执行 `install.sh rollback` 时，应恢复最近一次操作前的二进制 / unit / gost 状态；执行 `uninstall` 时停用并删除 agent（不动 gost） | `install_test.sh` rollback / uninstall |
| R10 | 当推送 `v*` tag 时，CI 应构建 linux amd64 / arm64 二进制（`stander-linux-<arch>`）、`sha256sums.txt`，连同 `install.sh` 发布到该 tag 的 release | workflow 文件评审；首次发版时验证 |
| R11 | 当执行 `stander --version` 时，应打印构建版本（release 为 tag，镜像为 `sha-xxx`，本地为 `dev`）并退出；agent 启动日志带版本 | `go build` 后手工执行 |
| R12 | 前端安装指引应同时给出升级命令，并说明重复执行安装命令也会升级 | 页面查看；`make web-check` |

## 接口变更

无。不新增 / 修改任何 action；agent 线上协议不变。

兼容性：

- 前端现有安装命令 `bash <(curl -fsSL …/install.sh) <地址> <密钥>` 格式不变（位置参数兼容）。
- 老脚本装的节点 unit 格式为 `ExecStart=/usr/local/bin/stander-agent -a … -k … <额外参数>`，`upgrade` 不改 unit，覆盖安装按老脚本相同方式生成 `ExecStart`。
- latest 仍为 v1.0.3（只有 amd64 `stander`、无校验文件）时，脚本回退旧资产名并跳过校验（打印警告），行为等同老脚本。

## 数据变更

无。

## 设计

### 脚本用法

```
install.sh <控制端地址> <节点密钥> [额外 agent 参数…]      # 兼容旧命令：安装；已安装则覆盖安装（升级 + 重写 unit）
install.sh install -a <地址> -k <密钥> [--extra "<参数>"]
install.sh upgrade                                      # 只换二进制，保留 unit
install.sh rollback                                     # 恢复上一次操作前的状态
install.sh uninstall
通用选项：--version vX.Y.Z（默认 latest）  --base-url <release 地址，镜像加速用>  --force  --no-rollback
```

位置参数形式中，脚本识别的选项（`--version` `--base-url` `--force` `--no-rollback`）被脚本消费，其余都作为额外 agent 参数原样写进 `ExecStart`。

### 流程（install / upgrade 共用）

1. root 与 systemd 检查；`uname -m` → `amd64` / `arm64`，其他架构报错。
2. 下载到临时目录：`<base>/latest/download/<asset>` 或 `<base>/download/<ver>/<asset>`，`curl -fsSL --retry 3`；
   asset 为 `stander-linux-<arch>`，amd64 失败时回退 `stander`。有 `sha256sums.txt` 就校验；检查 ELF 头。任何一步失败直接退出，节点不变。
3. 新二进制与已装的 sha256 相同、unit 无变化、服务 active，且未 `--force` → 打印「已是该版本」退出。
4. 备份到 `/var/lib/stander-agent/backup/`：`stander-agent`、`stander-agent.service`，并清除上一次的 `gost-disabled` 标记。
5. unit（新的或现有的）含 `--enable-gost` 且 `gost` 服务 active → `systemctl disable --now gost`，写 `gost-disabled` 标记。
6. `systemctl stop` → `install -m 0755` 替换二进制 →（install）写 unit → `daemon-reload` → `enable` → `restart`。
7. 健康检查：默认 15s 内每秒检查 `is-active == active` 且 `MainPID` 不变。失败时打印最近日志并执行回滚（除非 `--no-rollback`），返回 1。

### 回滚

恢复备份的二进制与 unit，`daemon-reload` 后重启；有 `gost-disabled` 标记时 `enable --now gost`。没有备份时报错。

### unit 模板（新装 / 覆盖安装）

相比老模板：`After/Wants=network-online.target`；`StartLimitIntervalSec=0`（不再放弃重启）放到 `[Unit]`；
`RestartSec` 120 → 10；`LimitNOFILE=1048576`（转发节点连接数多）。`ExecStart` 拼接方式与老脚本相同。

### 可测试性

脚本通过环境变量 `STANDER_INSTALL_DIR` / `STANDER_SYSTEMD_DIR` / `STANDER_STATE_DIR` / `STANDER_HEALTH_SECONDS` 改路径与等待时间，
`STANDER_SKIP_ROOT_CHECK=1` 仅供测试。`controller/scripts/install_test.sh` 用 PATH 中的桩命令（`curl` 读本地文件、`systemctl` 记录调用与状态、
`uname`、`sleep`、`journalctl`）覆盖 R1–R9，兼容 macOS 自带 bash 3.2。`make script-check`（`bash -n`、有 shellcheck 时跑 shellcheck、跑测试）纳入 `make check`。

### 版本号与 release

- `main.go` 增加 `var version = "dev"` 与 `--version`；`-ldflags "-X main.version=…"` 注入。Dockerfile 增加 `ARG VERSION`，controller workflow 传 `sha-<short>`。
- `.github/workflows/release.yml`：`push tags v*` → `go test ./...` → 构建两种架构（`CGO_ENABLED=0 -trimpath -s -w`）→ `sha256sums.txt` → `gh release create --generate-notes`，附带 `install.sh`。

## 任务

- [x] T1 `--version` 与 ldflags 注入（main.go / Dockerfile / controller.yml）（验证：`go build -ldflags … && ./stander --version`）
- [x] T2 重写 `install.sh`（验证：`bash -n`）
- [x] T3 `install_test.sh` + `make script-check` 并入 `make check`（验证：`make script-check`）
- [x] T4 release workflow（验证：评审 + 本地按 workflow 命令交叉编译两种架构）
- [x] T5 前端安装指引加升级命令（验证：`make web-check`）
- [x] T6 文档：`deploy/k8s/README.md` 升级手册改用脚本、根 `CLAUDE.md` 约束描述
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

- `make check`：全绿（本机未装 shellcheck 时跳过该步，CI 的 ubuntu runner 自带 shellcheck）。
- shellcheck v0.10.0（docker）对 `install.sh` / `install_test.sh` 无告警。
- `install_test.sh`：25 个场景、72 项断言，在 macOS bash 3.2、`LC_ALL=C`、Debian bookworm bash 5.2 下均通过，覆盖 R1–R9。
  过程中发现 `$var（`（变量后紧跟全角字符）在 bash 3.2 / C locale 下会被解析进变量名，已全部改为 `${var}`。
- 真实 systemd 端到端（docker 内 Debian 12 + systemd，假控制面应答 `RegisterNode`，真实 `stander` 二进制 v1.1.0 / v1.2.0，
  一个启动即退出的「崩溃版本」，release 用 `--base-url file:///rel` 模拟）：
  - R1 全新安装（前端命令格式）→ v1.1.0 active，unit 通过 `systemd-analyze verify`；
  - R4 同版本 upgrade → 不重启；R3/R5 `upgrade --version v1.2.0` → v1.2.0；
  - R7 升级到崩溃版本 → 健康检查失败，自动回滚到 v1.2.0 并 active，返回 1；
  - R2/R3/R8 用**旧脚本**生成的 unit（`--enable-gost`、`RestartSec=120`）+ 运行中的独立 gost 服务：`upgrade` 保留旧 unit、
    停用 gost；`rollback` 恢复旧二进制并重新启用 gost；直接重跑前端安装命令 → 覆盖安装、unit 换新模板、gost 停用；
  - R9 `uninstall` 删除二进制、unit 与备份目录；`bash <(curl …) --help` / 安装路径可用。
- R10：workflow 评审；本地按 workflow 命令用 Go 1.24 交叉编译 amd64 / arm64 成功并生成 `sha256sums.txt`。
  **待首次推 tag 时验证** release 实际产出。（本机 Go 1.26 链接旧版 sonic 失败，与本 spec 无关；CI / Dockerfile 使用 1.24。）
- R11：`go build -ldflags "-X main.version=v9.9.9" && ./stander --version` 输出 `v9.9.9`；e2e 中 release 二进制输出对应 tag。
  镜像 `sha-xxx` 版本号**待 controller workflow 下次运行时验证**。
- R12：`InstallGuide.vue` 增加升级命令与说明，`make web-check` 通过；页面效果待部署后查看。
- 生产节点升级（真实控制面、v1.0.3 amd64 节点）**待环境验证**：发布首个新 release 后，先在测试节点执行
  `install.sh upgrade`，按 `deploy/k8s/README.md` 阶段 2 检查日志与转发。
