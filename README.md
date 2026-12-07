# stander-forward

端口转发系统的 mono 仓库：控制面 / agent、管理后端、Web 控制台与 Kubernetes 部署清单。

```
浏览器 ──► web (Vue 3 + Naive UI) ──/api──► admin (naive-admin-go, Gin) ──► controller (stander, Hertz) ──► MySQL
                                                                                   ▲
转发 agent（同一个 stander 二进制）── 注册 / 流量上报 ─────────────────────────────┘
```

| 目录 | 说明 | 镜像 |
| --- | --- | --- |
| [`controller/`](controller) | stander 控制面与 agent（Go 模块 `github.com/Mr-LvGJ/stander`） | `ghcr.io/lvgj-stack/stander-forward` |
| [`admin/`](admin) | 管理后端：登录鉴权、用户 / 角色，代理控制面接口 | `ghcr.io/lvgj-stack/stander-forward/admin` |
| [`web/`](web) | Web 控制台 | `ghcr.io/lvgj-stack/stander-forward/web` |
| [`deploy/k8s/`](deploy/k8s) | 生产环境 Kubernetes 清单（固定镜像版本） | — |
| [`deploy/k8s-test/`](deploy/k8s-test) | 测试环境（跟随 main 自动更新，含测试 agent） | — |
| [`specs/`](specs) | 功能 spec（需求 → 接口 → 设计 → 任务） | — |
| [`docs/api.md`](docs/api.md) | 接口文档（由 spec 生成） | — |

## 开发方式

- **接口只在一处声明**：[`controller/pkg/api/spec/actions.go`](controller/pkg/api/spec/actions.go)。控制面 / agent 路由、admin 代理、
  [`docs/api.md`](docs/api.md) 与前端 action 清单都由它派生，新增接口 = 登记 spec + 写 handler + 登记一行实现。
- **spec 驱动**：非琐碎改动先在 [`specs/`](specs) 写 spec（模板 `specs/_template.md`），确认后按任务清单实现。
- **一条命令自检**：`make check`（生成物最新 + vet/gofmt + 单测 + 构建 + 前端类型检查），CI 跑同一命令；`make help` 查看全部命令。
- **给 agent 的说明**：[`CLAUDE.md`](CLAUDE.md)（`AGENTS.md` 同内容）与各模块下的 `CLAUDE.md`；Claude Code 项目 skill：`spec`、`add-action`。

## 本地开发

```bash
make dev-controller / make dev-admin / make dev-web   # 等价于下面三组命令

# 控制面（配置模板：controller/etc/stander.example.yaml）
cd controller && cp etc/stander.example.yaml etc/stander.yaml && go run . -c etc/stander.yaml

# 管理后端（admin/go.mod 通过 replace 直接引用 ../controller，改动立即生效）
cd admin && cp .env.example .env && go run .

# 前端（默认代理到 localhost:8085）
cd web && cp .env.example .env && pnpm install && pnpm dev
```

## 构建镜像

```bash
docker build -t stander controller
docker build -f admin/Dockerfile -t naive-admin-go .   # 上下文是仓库根目录（需要 controller 代码）
docker build -t stander-web web
```

推送到 `main` 时，`.github/workflows/` 下的 workflow 按目录变化分别构建并推送镜像，测试环境随后自动更新；
生产发布流程见 [`deploy/k8s-test/README.md`](deploy/k8s-test/README.md)。

## 历史

本仓库由三个仓库合并而来，原提交历史均已保留：

- `controller/`：原 stander-forward（本仓库），agent 安装脚本使用的 release（v1.0.3）不变
- `admin/`：原 [lvgj-stack/naive-admin-go](https://github.com/lvgj-stack/naive-admin-go)（已归档）
- `web/`：原 [lvgj-stack/stander-web](https://github.com/lvgj-stack/stander-web)（已归档）
