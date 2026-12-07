# stander-forward

多节点端口转发系统：在 Web 控制台里管理节点、中转链和转发规则，控制面把配置实时下发到各节点上的 agent，
用户流量经「入口节点 →（中转链）→ 出口节点」转发到目标服务。本仓库是 mono 仓库，包含控制面 / agent、管理后端、
Web 控制台和 Kubernetes 部署清单。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/architecture-dark.svg">
  <img alt="stander-forward 系统架构：Web 控制台 → admin → controller → MySQL；controller 向入口 / 出口节点 agent 下发规则与中转链，agent 回报注册与流量；客户端流量经入口、出口节点转发到目标服务" src="docs/diagrams/architecture.svg">
</picture>

## 核心概念

| 概念 | 说明 |
| --- | --- |
| **节点** | 一台运行 agent 的服务器。在控制台新建节点得到节点 key，agent 用它向控制面注册（`RegisterNode`）并定时上报流量 |
| **中转链** | 出口节点上的一个监听端口（TCP / TLS），供入口节点把流量转进来；多条中转链可组成**中转链组** |
| **规则** | 入口节点上的 `ListenPort` → 中转链（可省略，直连）→ `RemoteAddr`。新建 / 修改规则时控制面先下发到 agent，成功后才落库 |
| **用户 / 套餐** | 普通用户只能看到自己有权限的节点、中转链和规则；流量按节点倍率计入套餐 |

controller 和 agent 是**同一个二进制**：不带 `-a` 启动是控制面，带 `-a <控制面地址> -k <节点 key>` 启动是 agent。

## 仓库结构

| 目录 | 内容 | 镜像 |
| --- | --- | --- |
| [`controller/`](controller) | 控制面与 agent（Go / Hertz，module `github.com/Mr-LvGJ/stander`） | `ghcr.io/lvgj-stack/stander-forward` |
| [`admin/`](admin) | 管理后端：登录、用户 / 角色，代理控制面接口（Go / Gin） | `ghcr.io/lvgj-stack/stander-forward/admin` |
| [`web/`](web) | Web 控制台（Vue 3 + Naive UI） | `ghcr.io/lvgj-stack/stander-forward/web` |
| [`deploy/`](deploy) | Kubernetes 清单：`k8s/` 生产（固定版本）、`k8s-test/` 测试（跟随 main）、`mysql/` 备份 | — |
| [`specs/`](specs) | 功能 spec（需求 → 接口 → 设计 → 任务） | — |
| [`docs/api.md`](docs/api.md) | 接口文档（全部 action、字段、调用方），**由 spec 生成** | — |

每个模块下都有一份 `CLAUDE.md`，写明目录职责和约定，人和 coding agent 都可以从那里开始读。

## 本地开发

依赖：Go（版本见 `controller/go.mod`）、Node 22 + pnpm 10、MySQL。

```bash
# 1. 控制面：:8123（配置模板 controller/etc/stander.example.yaml，建表脚本 controller/scripts/db_init.sql）
cp controller/etc/stander.example.yaml controller/etc/stander.yaml
make dev-controller

# 2. 管理后端：:8085（admin/go.mod 用 replace 直接引用 ../controller，改 controller 立即生效）
cp admin/.env.example admin/.env
make dev-admin

# 3. 前端：Vite 开发服务器，/api 代理到 localhost:8085（没有后端时可用 cd web && pnpm mock）
cp web/.env.example web/.env && (cd web && pnpm install)
make dev-web
```

`etc/stander.yaml` 和 `.env` 含密钥，已被忽略，不要提交。

## 接入转发节点

在控制台「节点」页新建节点并复制 key，把 [`controller/scripts/install.sh`](controller/scripts/install.sh) 拷到目标服务器上，以 root 运行：

```bash
bash install.sh <控制面地址:8123> <节点 key> [额外参数，如 --listen-ip / --manager-ip]
```

脚本下载 release **v1.0.3** 的二进制，并注册为 systemd 服务 `stander-agent`。生产环境的 agent 经
`stander-gateway` 接入，网关只放行 `RegisterNode` 和 `ReportNetworkTraffic` 两个接口（见 [`deploy/k8s/README.md`](deploy/k8s/README.md)）。

> 已部署的 agent 固定在 v1.0.3。spec 里 `From` 为 `agent` / `controller` 的 action 是线上协议，
> 不能改名、改字段或改语义；需要新能力时新增 action。

### 转发引擎：内置 gost

agent 默认使用自研的 TCP / TLS 转发实现；加 `--enable-gost` 后改用**内置的 gost v3 引擎**
（以 Go 库 `github.com/go-gost/x` 的形式编译进 stander，不需要再单独安装 / 运行 gost）。

#### 隧道证书

节点之间 relay+tls 隧道用的证书由**控制面在节点注册时下发**，agent 不再需要本地证书文件：

- 默认：控制面首次启动时自动生成一张自签证书（同时作为 CA），保存在数据库表 `system_settings`
  （启动时自动建表，数据库账号需要 CREATE 权限）。隧道两端互相校验证书（mTLS），
  没有这张证书的客户端无法使用 relay 端口。
- 指定证书：在 `stander.yaml` 里配置 `RelayTLS`（见 [`controller/etc/stander.example.yaml`](controller/etc/stander.example.yaml)），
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

#### 从旧版本（agent + 独立 gost 进程）升级

分阶段操作，保证升级期间新旧节点的隧道互通，步骤见 [`deploy/k8s/README.md`「升级到内置 gost」](deploy/k8s/README.md#升级到内置-gost一次性)。

## 开发方式

### 接口只声明一次

所有接口都登记在 [`controller/pkg/api/spec/actions.go`](controller/pkg/api/spec/actions.go)，其余部分由它派生：

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/api-spec-dark.svg">
  <img alt="接口的单一事实来源：spec/actions.go 派生出控制面 / agent 路由（与 handlers.go 实现表一一校验）、admin 代理放行表、docs/api.md 和前端 actions.gen.ts" src="docs/diagrams/api-spec.svg">
</picture>

- **路由**：`rpc.Mount` 按 spec 把 action 挂到控制面或 agent 上；启动时和单测都会校验 spec 与 `handlers.go` 实现表一一对应、类型一致。
- **admin 代理**：只放行 `From: Web` 的 action，并按 `View` 整理返回结构。加接口时 admin 不用改。
- **生成文件**：`make gen` 生成 `docs/api.md` 和 `web/src/api/actions.gen.ts`，`make check` 检查它们是否最新。

所以加 / 改一个接口 = 改 spec + 写 handler + 在实现表登记一行，前端在 `web/src/api/index.ts` 加一行调用即可。

### spec 驱动

非琐碎的改动（新功能、跨模块、协议或数据结构变化）先在 [`specs/`](specs) 写 spec（模板 `specs/_template.md`），
确认后按任务清单实现，收尾时 `make check` 全绿并把 spec 状态改为「已完成」。在 Claude Code 中可以直接用项目 skill
`spec` 和 `add-action`。

### 常用命令

| 命令 | 作用 |
| --- | --- |
| `make check` | **提交前必跑**，与 CI 的 `check` workflow 一致：生成文件最新 + `go vet` / gofmt + 单测 + 构建 + 前端类型检查 |
| `make gen` | 改 spec 后重新生成 `docs/api.md` 与 `actions.gen.ts` |
| `make test` / `vet` / `build` / `web-check` | 单项检查；单测不依赖 MySQL 和外网 |
| `make dal` | 表结构变化后重新生成 `controller/pkg/model`（需要 MySQL） |
| `make help` | 列出全部命令 |

## 构建与发布

```bash
docker build -t stander controller
docker build -f admin/Dockerfile -t naive-admin-go .   # 构建上下文是仓库根目录（需要 controller 代码）
docker build -t stander-web web
```

```
推送 main ──► GitHub Actions 按目录变化构建镜像（latest + sha-xxxxxxx，amd64 / arm64）
          ──► 测试环境每 2 分钟检查 latest，有变化自动滚动更新
          ──► 验证通过后，把 deploy/k8s/kustomization.yaml 的标签改成该 sha，kubectl apply -k deploy/k8s
```

部署细节：生产见 [`deploy/k8s/README.md`](deploy/k8s/README.md)，测试环境见 [`deploy/k8s-test/README.md`](deploy/k8s-test/README.md)，
数据库备份见 [`deploy/mysql/README.md`](deploy/mysql/README.md)。

## 历史

本仓库由三个仓库合并而来，原提交历史均已保留：

- `controller/`：原 stander-forward（即本仓库），agent 安装脚本使用的 release v1.0.3 不变
- `admin/`：原 [lvgj-stack/naive-admin-go](https://github.com/lvgj-stack/naive-admin-go)（已归档）
- `web/`：原 [lvgj-stack/stander-web](https://github.com/lvgj-stack/stander-web)（已归档）

README 中的架构图源文件在 [`docs/diagrams/`](docs/diagrams)（`*.html`，浅色 / 深色各一份），SVG 由其导出。
