# 0008 控制台展示版本 + 安装命令自定义参数

- 状态：已完成
- 负责人：
- 涉及模块：controller / agent / web / deploy（CI）

## 背景

1. 控制台看不到任何版本信息：控制面二进制有构建注入的 `main.version`（release 为 tag，镜像为 `sha-xxx`，见 `controller/main.go:20`），
   但只在 `--version` 和 agent 启动日志里出现；web 镜像没有注入版本；agent 注册时不上报版本，控制面不知道每个节点跑的是哪个版本，
   升级（spec 0004）后也无从确认。
2. `install.sh` 早已支持在密钥后追加任意 agent 参数（`install.sh <地址> <密钥> --enable-gost`，见 spec 0004），
   但控制台「安装引导」（`web/src/components/InstallGuide.vue`）生成的命令只有地址和密钥，想开内置 gost / 优先 IPv6 只能手改命令。

## 目标与非目标

- 目标：
  - 控制台显示控制面版本与前端版本；节点列表显示每个节点 agent 的版本。
  - 安装引导可勾选常用参数（内置 gost、优先 IPv6、关闭 UDP、指定版本）并填写其他参数，实时拼进一键安装命令。
- 非目标：
  - 不做「有新版本可升级」的比对提示（控制面镜像是 `sha-xxx`，与 agent 的 release tag 不可比）。
  - 不改已有 action 的语义；不做远程升级 agent。
  - 不修 `db_init.sql` 中与现有表结构不一致的历史遗留（只追加本 spec 的字段）。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当登录用户调用 `system/GetVersion` 时，应返回控制面二进制的构建版本（未注入时为 `dev`） | 单测 `TestGetVersion` |
| R2 | 当打开控制台任意页面时，侧栏底部（展开时，分两行「控制面 X」「前端 Y」）与用户菜单中应显示两者版本；前端版本取构建时的 `VITE_APP_VERSION`，未注入时显示 `dev` | `make web-check`；页面查看 |
| R3 | web 镜像构建时应注入 `sha-<短 sha>` 作为前端版本 | `web.yml` / `web/Dockerfile` 审阅；待环境验证（镜像构建后查看页面） |
| R4 | 当新版 agent 启动注册时，`RegisterNode` 请求应带 `AgentVersion`（构建版本）；控制面把它写到节点的 `agent_version` | 单测 `TestRegisterNodeReqAgentVersion`（序列化）；待环境验证 |
| R5 | 当 v1.0.3 agent 注册（不带该字段）时，注册行为不变，节点版本记为空，前端显示「未知」 | 代码审阅（字段 omitempty、写版本失败只记日志）；待环境验证 |
| R6 | 当控制面启动且 `nodes` 表没有 `agent_version` 列时，应自动加列；多副本并发加列（列已存在）不报错；加列失败只记错误日志、不影响启动，且注册时写版本失败不影响注册 | 单测 `TestIsDuplicateColumn`；待环境验证 |
| R7 | 节点列表应有「版本」列，显示 agent 版本，空值显示「未知」 | `make web-check`；页面查看 |
| R8 | 当在安装引导勾选「内置 gost」「优先 IPv6」「关闭 UDP」、填写版本或其他参数时，一键安装命令应依次追加 `--version vX`、`--enable-gost`、`--prefer-ipv6`、`--enable-udp=false`、其他参数；升级命令只追加 `--version`；选项保存在浏览器本地 | 前端无单测框架：`make web-check` + 用 node 直接跑 `buildInstallArgs` + 页面操作 |
| R9 | 当版本号含非法字符（不匹配 `^v?[0-9A-Za-z._-]+$`）或其他参数里包含 `-a` / `-k` 时，引导应提示错误，且不把非法版本 / 冲突的其他参数拼进命令 | 页面操作 |
| R10 | `install.sh <地址> <密钥> --version vX --enable-gost --prefer-ipv6 --enable-udp=false` 应安装 vX，unit 的 ExecStart 带上后三个参数 | `make script-check` 新增场景 |

## 接口变更

新增：

```go
// ---- system ----
{Group: "system", Name: "GetVersion", From: Web, Req: req.EmptyReq{}, Resp: resp.GetVersionResp{},
	Doc: "返回控制面构建版本。"},
```

```go
// resp
type GetVersionResp struct {
	Version string `json:"Version"`
}
```

前端返回形状：原样（`{Version: string}`）。

修改（新增可选字段）：

```go
type RegisterNodeReq struct {
	...
	// AgentVersion 新版 agent 上报自身构建版本；v1.0.3 不带。
	AgentVersion string `json:"AgentVersion,omitempty"`
}
```

`ListNodes` 返回的节点实体多一个 `agentVersion` 字段（随 entity 生成）。

兼容性：
- v1.0.3 agent → 新控制面：不带 `AgentVersion`，注册逻辑不变，版本记为空。
- 新 agent → 旧控制面：多出的 JSON 字段被忽略。
- `RegisterNode` 的名字、已有字段、响应结构与语义都不变；写版本是注册成功路径之外的独立更新，失败只记日志。

## 数据变更

`nodes` 表新增列：

```sql
ALTER TABLE nodes ADD COLUMN agent_version VARCHAR(64) NULL;
```

- `controller/scripts/db_init.sql` 的 `nodes` 建表语句追加该列。
- 迁移：控制面启动时检查列是否存在，不存在则执行上面的 `ALTER`（需要 ALTER 权限）；并发加列遇到 MySQL 1060（Duplicate column）视为成功。
  不用 AutoMigrate（与 relaytls 同理，多副本并发会冲突，且会去改其他列）。失败时只记日志：查询用 `SELECT *` 不受影响，注册时写版本会失败但被吞掉。
- entity / dal 用 `make dal` 重新生成（本地临时 MySQL）。

## 设计

### 版本来源

- 新增 `controller/pkg/buildinfo`：`var Version = "dev"`。`main` 启动时 `buildinfo.Version = version`，ldflags 不变（仍注入 `main.version`）。
- 控制面 `system/GetVersion` 返回 `buildinfo.Version`；agent 注册时 `req.AgentVersion = buildinfo.Version`。
- 前端：`import.meta.env.VITE_APP_VERSION`；`web/Dockerfile` 增加 `ARG VERSION=dev` → `ENV VITE_APP_VERSION=$VERSION`；`web.yml` 传 `VERSION=sha-<短 sha>`（与 controller.yml 一致）。

### 控制台展示

- `stores/app.ts` 增加 `versions`（controller / web），登录后的布局挂载时请求一次 `GetVersion`，失败显示「未知」。
- `MainLayout.vue`：侧栏底部（展开时）在角色下方显示一行小字；用户下拉菜单加一条不可点的版本项（覆盖收起侧栏与移动端）。
- `Nodes.vue`：新增「版本」列。

### 安装命令参数

- `stores/app.ts` 增加 `installOpts = { gost, preferIpv6, disableUdp, version, extra }`，存 localStorage。
- 纯函数 `utils/install.ts`：`buildInstallArgs(opts) → { args: string[], errors: string[] }`，InstallGuide 用它拼命令并显示错误。
- 其他参数原样追加（用户自己的命令，不做 shell 转义），但含 `-a` / `-k` / `--controller-addr` / `--node-key` 时提示与地址、密钥冲突。
- 升级命令保留现有 unit 参数，只追加 `--version`，并在提示里说明「改参数请重新执行安装命令」。

## 任务

- [x] T1 `buildinfo` 包 + `system/GetVersion` action + 单测 `TestGetVersion`（验证：`go test ./pkg/...`）
- [x] T2 `RegisterNodeReq.AgentVersion`，agent 上报，控制面写 `agent_version`；启动时加列；`db_init.sql`；`make dal`（验证：`go test ./pkg/...`）
- [x] T3 前端：版本展示（布局 + 节点列表），`VITE_APP_VERSION`，web Dockerfile / workflow，mock（验证：`make web-check`）
- [x] T4 前端：安装引导参数（验证：`make web-check` + 页面操作）
- [x] T5 `install_test.sh` 新增 R10 场景（验证：`make script-check`）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

2026-12-07，`make check` 全绿（gen-check / vet / gofmt / go test / build / web typecheck / install.sh 75 项断言）。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestGetVersion`。 |
| R2 | 通过（mock）：`VITE_APP_VERSION=sha-test123 pnpm dev` + `pnpm mock`，侧栏底部显示「控制面 mock」「前端 sha-test123」，用户菜单末尾显示「控制面 mock · 前端 sha-test123」。 |
| R3 | 待环境验证：合入 main 后 web 镜像由 `web.yml` 传 `VERSION=sha-<短 sha>`，部署后在侧栏确认。 |
| R4 | 单测 `TestRegisterNodeReqAgentVersion` 通过；端到端待环境验证：新 agent 启动后节点列表「版本」列显示其版本。 |
| R5 | 单测覆盖 v1.0.3 请求体解析为空；版本写入是注册成功后的独立 `UpdateSimple`，失败只 `Warnf`。端到端待环境验证（v1.0.3 节点重启后注册成功、版本显示「未知」）。 |
| R6 | `TestIsDuplicateColumn` 通过；另在本地 MySQL 8.0 容器手工验证：`nodes` 无该列时 4 个连接并发 `Migrate` 均返回 nil（后到的收到 1060 被吞掉），再执行一次仍为 nil，列为 `varchar(64) NULL`。生产需要账号有 ALTER 权限，待环境验证（看控制面启动日志无 `[model] migrate failed`）。 |
| R7 | 通过（mock）：节点列表出现「版本」列，空值显示「未知」。 |
| R8 | 通过：node 直接调用 `buildInstallArgs` 验证参数顺序与升级命令只带 `--version`；页面勾选 gost / 关闭 UDP、填 `v1.2.0` 与 `--listen-ip 0.0.0.0` 后命令为 `… <地址> <密钥> --version v1.2.0 --enable-gost --enable-udp=false --listen-ip 0.0.0.0`，升级命令为 `… upgrade --version v1.2.0`。 |
| R9 | 通过（mock）：版本填 `v1;rm`、其他参数填 `-k foo` 时显示两条错误，命令里两者都不出现。 |
| R10 | 通过：`install_test.sh` 新增 `test_console_options`。 |

entity / dal 生成方式：本地 MySQL 8.0 容器按现有 entity 建表（并把 `nodes.id`、`traffic_plan.id`、`user.id` 调成与线上一致的类型，确保基线重新生成零差异），再加 `agent_version` 列后运行 `dal/cmd`，最终 diff 只有 `nodes` 的新增字段。
