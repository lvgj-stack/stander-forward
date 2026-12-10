# stander-forward — 给 agent 的工作手册

端口转发系统 mono 仓库。先读这一页，再按需读模块内的 `CLAUDE.md`。

```
web (Vue3) ──/api/auth|user|role|stander/{group}?Action=──► controller (Hertz：控制台 pkg/console + 控制面) ──► MySQL
                                                                     │  ▲ /api/v1（RegisterNode / ReportNetworkTraffic）
                                          下发 AddRule/AddChain… ──► agent（同一个二进制，带 -a 参数启动）
```

| 目录 | 内容 | 细则 |
| --- | --- | --- |
| `controller/` | 控制面 + 控制台接口（登录 / 用户 / 角色）+ agent（Go，module `github.com/Mr-LvGJ/stander`） | [controller/CLAUDE.md](controller/CLAUDE.md) |
| `web/` | 控制台前端（Vue 3 + Naive UI） | [web/CLAUDE.md](web/CLAUDE.md) |
| `specs/` | 功能 spec（需求 → 设计 → 任务），开发从这里开始 | [specs/README.md](specs/README.md) |
| `docs/api.md` | **生成的**接口文档（全部 action、字段、调用方、前端返回形状） | 不要手改 |
| （不在本仓库） | K8s 清单与集群运维在私有仓库 `~/code/k8s-deploy`：`stander/` 生产（固定版本）、`stander-test/` 测试（跟随 latest） | 该仓库的 `CLAUDE.md` |

## 单一事实来源：API spec

所有接口都登记在 `controller/pkg/api/spec/actions.go`（`spec.Actions`）。由它派生：

- controller / agent 路由：`rpc.Mount` 按 spec 挂载，启动时和单测里都校验「spec ⇔ 实现」一一对应、类型一致；
- 控制台 `/stander/{group}`：`controller/pkg/console/stander.go` 只放行 `From: spec.Web` 的 action，进程内执行并按 `View` 整形返回值；
- `docs/api.md` 与 `web/src/api/actions.gen.ts`：`make gen` 生成，`make check` 校验是否最新。

因此**加 / 改接口 = 改 spec + 写 handler + 登记一行**，控制台无需改动，前端只加一行调用。完整步骤见 skill `add-action`（`.claude/skills/add-action/SKILL.md`）。

## 工作流（spec 驱动）

1. 非琐碎需求先写 spec：`specs/NNNN-<slug>.md`（模板 `specs/_template.md`，流程见 skill `spec`）。
2. 按 spec 的任务清单逐项实现，每项完成后跑相关测试。
3. 收尾必须 `make check` 全绿（= CI 的 `check` workflow）；把 spec 状态改为「已完成」。

## 命令

```bash
make check          # 提交前必跑：生成物最新 + go vet/gofmt + 单测 + 构建 + 前端 typecheck
make gen            # spec 改动后重新生成 docs/api.md 与 actions.gen.ts
make script-check   # agent 安装脚本：bash -n + shellcheck + 场景测试（install_test.sh）
make test / vet / build / web-check
make dev-controller / dev-web
```

单测不依赖 MySQL 和外网；需要数据库的验证请在 spec 里写清手工步骤。

## 不可破坏的约束

- **agent 线上协议兼容**：spec 中 `From` 为 `agent` / `controller` 的 action 是控制面与已部署 agent（线上节点最低 v1.1.0，v1.0.3 的兼容已在 spec 0012 删除；安装 / 升级脚本 `controller/scripts/install.sh` 默认装 latest release，推 `v*` tag 由 `release` workflow 发布）之间的协议。不要改名字、字段名、JSON 结构和语义；需要新能力时新增 action。agent 常驻 WebSocket（`controller/pkg/agentlink`，spec 0016）同样是线上协议：已有消息的 `Type` / 字段不改，新增消息即可（双方都忽略未知 `Type`）。
- **响应格式**：`/api/v1` 成功 `200 {"Result": ...}`、失败 `500 {"Error": "..."}`；控制台接口对前端统一 HTTP 200 + `{code, message, data}`，`code == 0` 为成功。
- **身份**：前端走控制台路由（`controller/pkg/console`），用 JWT（`JWT_SIGNING_KEY`）鉴权，用户 / 角色管理接口只允许当前角色为 `SUPER_ADMIN` 的用户调用，切换角色只能切到自己拥有的角色。`/api/v1` 不做登录鉴权，信任请求头 `X-User-Id` / `X-Role-Id`，靠内部令牌 `X-Internal-Token`（环境变量 `STANDER_INTERNAL_TOKEN`，见 `controller/pkg/api/auth.go`）限制调用方；`From: Agent` 的接口免令牌、用 `X-Key`（节点 key）鉴权。新增 `From: Agent` 的接口会自动免令牌，务必确认确有必要；生产环境还要同步放行 k8s-deploy 仓库 `stander/stander-gateway.yaml` 的白名单。权限判断用 `callerOf(c)`，超级管理员角色为 `SUPER_ADMIN`。
- 不要手改生成的文件：`docs/api.md`、`web/src/api/actions.gen.ts`、`controller/pkg/model/**/*.gen.go`（表结构变化用 `make dal` 重新生成）。
- 不要提交 `.env`、`controller/etc/stander.yaml` 等含密钥的本地配置。
