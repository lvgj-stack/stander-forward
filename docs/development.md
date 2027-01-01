# 本地开发

## 仓库结构

| 目录 | 内容 | 镜像 |
| --- | --- | --- |
| [`controller/`](../controller) | 控制面（含登录、用户 / 角色等控制台接口）与 agent（Go / Hertz，module `github.com/Mr-LvGJ/stander`） | `ghcr.io/lvgj-stack/stander-forward` |
| [`web/`](../web) | Web 控制台（Vue 3 + Naive UI） | `ghcr.io/lvgj-stack/stander-forward/web` |
| [`specs/`](../specs) | 功能 spec（需求 → 接口 → 设计 → 任务） | — |
| [`docs/api.md`](api.md) | 接口文档（全部 action、字段、调用方），**由 spec 生成** | — |

Kubernetes 清单不在本仓库，见 [deploy.md「部署清单」](deploy.md#部署清单)。

每个模块下都有一份 `CLAUDE.md`，写明目录职责和约定，人和 coding agent 都可以从那里开始读。

## 跑起来

依赖：Go（版本见 `controller/go.mod`）、Node 22 + pnpm 10、MySQL。

```bash
# 1. 控制面 + 控制台接口：:8123（配置模板 controller/etc/stander.example.yaml，建表脚本 controller/scripts/db_init.sql；
#    登录令牌签名密钥 JWT_SIGNING_KEY 未设置时 make 使用仅限本地的开发密钥）
cp controller/etc/stander.example.yaml controller/etc/stander.yaml
make dev-controller

# 2. 前端：Vite 开发服务器（:3200），/api 代理到 localhost:8123
cp web/.env.example web/.env && (cd web && pnpm install)
make dev-web
```

没有数据库时，可以用内置 mock 后端预览前端：`cd web && pnpm mock & pnpm dev`，账号 `admin` / `123456`，验证码任意。
README 里的截图就是这样生成的。

本地试 Turnstile 登录用 Cloudflare 官方测试密钥：控制面设置 `STANDER_TURNSTILE_SITE_KEY=1x00000000000000000000AA`、
`STANDER_TURNSTILE_SECRET_KEY=1x0000000000000000000000000000000AA`（总是通过；服务端密钥换成 `2x0000000000000000000000000000000AA` 则总是拒绝）
和 `STANDER_TURNSTILE_HOSTNAMES=example.com`（测试密钥的核验结果固定返回这个域名）。

`etc/stander.yaml` 和 `.env` 含密钥，已被忽略，不要提交。

本地运维助手可在 `~/.config/stander/assistant.env` 中用 `export` 设置 `STANDER_ASSISTANT=1`、`STANDER_ASSISTANT_URL`（完整 Chat Completions 地址）、`STANDER_ASSISTANT_MODEL` 和 `STANDER_ASSISTANT_KEY`。仅在这四个变量均未设置时，`make dev-controller` 才会用 shell 加载该文件。只使用本人维护的配置，并将配置和密钥文件权限设为 `600`。默认仅开放诊断。临时关闭可运行 `STANDER_ASSISTANT=0 make dev-controller`。

## 接口只声明一次

所有接口都登记在 [`controller/pkg/api/spec/actions.go`](../controller/pkg/api/spec/actions.go)，其余部分由它派生：

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="diagrams/api-spec-dark.svg">
  <img alt="接口的单一事实来源：spec/actions.go 派生出控制面 / agent 路由（与 handlers.go 实现表一一校验）、控制台 /stander 放行表、docs/api.md 和前端 actions.gen.ts" src="diagrams/api-spec.svg">
</picture>

- **路由**：`rpc.Mount` 按 spec 把 action 挂到控制面或 agent 上；启动时和单测都会校验 spec 与 `handlers.go` 实现表一一对应、类型一致。
- **控制台 `/stander/{group}`**（`controller/pkg/console`）：只放行 `From: Web` 的 action，在进程内执行并按 `View` 整理返回结构。加接口时这里不用改。
- **生成文件**：`make gen` 生成 `docs/api.md` 和 `web/src/api/actions.gen.ts`，`make check` 检查它们是否最新。

所以加 / 改一个接口 = 改 spec + 写 handler + 在实现表登记一行，前端在 `web/src/api/index.ts` 加一行调用即可。

## spec 驱动

非琐碎的改动（新功能、跨模块、协议或数据结构变化）先在 [`specs/`](../specs) 写 spec（模板 `specs/_template.md`），
确认后按任务清单实现，收尾时 `make check` 全绿并把 spec 状态改为「已完成」。在 Claude Code 中可以直接用项目 skill
`spec` 和 `add-action`。

## 常用命令

| 命令 | 作用 |
| --- | --- |
| `make check` | **提交前必跑**，与 CI 的 `check` workflow 一致：生成文件最新 + `go vet` / gofmt + 单测 + 构建 + 前端类型检查 + 安装脚本测试 |
| `make gen` | 改 spec 后重新生成 `docs/api.md` 与 `actions.gen.ts` |
| `make test` / `vet` / `build` / `web-check` / `script-check` | 单项检查；单测不依赖 MySQL 和外网 |
| `make dal` | 表结构变化后重新生成 `controller/pkg/model`（需要 MySQL） |
| `make help` | 列出全部命令 |
