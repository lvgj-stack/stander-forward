# 0003 把 admin（naive-admin-go）合并进控制面

- 状态：已完成
- 负责人：
- 涉及模块：controller / admin（删除）/ web（仅部署配置）/ deploy / CI

## 背景

- `naive-admin-go` 是一个单独的 Gin 服务（`admin/`，约 1400 行），只做三件事：登录（验证码 + JWT）、用户 / 角色管理、把 `/stander/{group}` 代理到控制面。
- 它和控制面连**同一个库**、单副本（验证码在内存里），控制面也是单副本。多一个 Pod 带来的只有成本：多一个镜像 / CI workflow / Deployment / Service，一次多余的 HTTP 跳转，以及为了让这次跳转安全而引入的内部令牌。
- 合并后 web → controller 一跳即可，`/stander/{group}` 在进程内分发到 action，不再经过 HTTP。

## 目标与非目标

- 目标：控制面进程直接提供前端需要的全部接口（路径、参数、`{code, message, data}` 响应格式不变），下线 `naive-admin-go` 的镜像、CI 和 K8s 资源，删除 `admin/` 目录。
- 非目标：
  - 不把登录 / 用户管理改造成 spec action（前端调用方式不变，以后需要再单独做）；
  - 不改密码存储方式（仍是 md5，另开 spec）；
  - 不改控制面 ↔ agent 协议，不改 `/api/v1`（agent、`setup-agents.sh` 仍按原方式调用，内部令牌保留）；
  - 不改表结构。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当前端调用 `/auth/captcha`、`/auth/login`、`/auth/logout`、`/auth/current-role/switch/:role` 时，控制面应返回与 admin 相同的数据和格式（验证码 id 在 `X-Captcha-Id` 头）；切换角色只能切到自己拥有的角色 | 单测 `TestCaptcha`、`TestSwitchRole`；登录（需要数据库）在测试环境验证 |
| R2 | 当请求不带 / 带错 / 带过期的 Bearer token 时，应返回 `{code: 401}`，且 HTTP 状态为 200（与现在一致） | `TestJWTMiddleware` |
| R3 | 合并前签发的 token 在合并后仍然有效（同一 `JWT_SIGNING_KEY`、同一 claims 结构），用户无需重新登录 | `TestJWTCompatible`：用旧 `admin/utils` 的签发逻辑生成的 token 能被新中间件解析 |
| R4 | 当前端调用 `POST /stander/{group}?Action=X` 时：X 不在 spec 或 `From != web` 应返回 `action not found`；否则在进程内执行该 action，并按 View 整形后用 `{code:0,data}` 返回，控制面错误映射为 `{code:20001,message}` | `TestConsoleStander`（替换原 `admin/api/stander_test.go` 的全部用例） |
| R5 | `/user*`、`/role` 中前端用到的 8 个路由行为与 admin 一致（权限按「设计 · 权限」收紧）；新建用户后在进程内绑定套餐 | 代码审查 + 测试环境：新建用户、改密码、禁用、删除、改资料 |
| R6 | 当控制面启动时 `JWT_SIGNING_KEY` 为空，应拒绝启动（admin 原来会用空密钥签名） | `TestConsoleRequiresKey`、`TestControllerAndConsoleRoutes` |
| R7 | `/api/v1` 的行为不变：agent 两个接口免令牌，其余要求 `X-Internal-Token` | 现有 `pkg/api` 测试、`TestControllerAndConsoleRoutes`；`stander-gateway` 配置不变 |
| R8 | 部署清单中不再有 `naive-admin-go`；`stander-web` 直接反代到 `stander-controller:8123`；`/api/api/v1/*` 不能经 web 访问到控制面内部接口 | `kubectl kustomize deploy/k8s` / `deploy/k8s-test` 输出审查；测试环境 `curl https://…/api/api/v1/node?Action=ListNodes` 返回 403 |
| R9 | `make check` 只构建 / 测试 controller，全绿；仓库内不再有 `admin/` 和 `admin.yml` | `make check` |

## 接口变更

`spec.Actions`：无。`plan/AssociatePlan`（`From: Internal`）保留，改为由控制面进程内调用。

控制面新增的 HTTP 路由（与 admin 现有路由一一对应，前端无改动）：

| 路由 | 鉴权 | 说明 |
| --- | --- | --- |
| `GET /auth/captcha`、`POST /auth/login` | 无 | |
| `POST /auth/logout`、`POST /auth/current-role/switch/:role` | JWT | |
| `GET /user/detail`、`PATCH /user/profile/:id` | JWT | 当前用户 |
| `GET /user`、`POST /user`、`PATCH /user/:id`、`PATCH /user/password/reset/:id`、`DELETE /user/:id`、`GET /role` | JWT | 见「设计 · 权限」 |
| `POST /stander/:group` | JWT | 原 admin 代理，改为进程内分发 |

**不迁移**（前端从未调用，naive-admin 模板遗留）：`/auth/password`、`/role` 的增删改 / 分页 / 加减用户、`/role/permissions/tree`、`/permission/*`。对应表保留不动。

兼容性：
- 前端：路径、参数、响应格式不变；仅部署时 `BACKEND_HOST` 改指向控制面。
- agent（v1.0.3）：不受影响，`/api/v1` 与 `stander-gateway` 均不变。
- 运维脚本：`setup-agents.sh` 走 `/api/v1` + 内部令牌，不变。

## 数据变更

无表结构变化。admin 的 6 张表（`user`、`profile`、`role`、`user_roles_role`、`permission`、`role_permissions_permission`）原本就在控制面同一个库里。

> ⚠️ 时区：admin 进程以 `Asia/Shanghai` 写 `user.createTime/updateTime`，控制面以 `UTC` 运行（DSN `loc=Local`）。合并后新建用户的这两个字段将按 UTC 写入（与控制面其它时间字段一致），老数据不动。前端只在「个人资料 · 注册于」按日期显示该字段，影响为北京时间 0–8 点注册的用户日期差一天。（已确认，见 Q1）

## 设计

### 代码结构

新增 `controller/pkg/console/`（Hertz），只在控制面角色挂载：

```
console/
  console.go     Mount(h *server.Hertz)：注册路由、JWT 中间件、可选 CORS
  resp.go        {code, message, data, error, originUrl} 响应（HTTP 恒为 200），与 admin/api/base.go 一致
  jwt.go         CustomClaims / 签发 / 解析，claims 字段与 admin/utils/jwt.go 完全一致
  captcha.go     base64Captcha 内存存储（单副本，与现在相同）
  auth.go user.go role.go
  stander.go     /stander/:group 进程内分发
  model.go       6 张表中用到的 4 张的 gorm 结构体（手写，见下）
```

- **表模型**：控制面的 `pkg/model` 由 `make dal` 生成且需要真实数据库，本次不重新生成；`console/model.go` 沿用 admin 手写的结构体，经 `model.GetDb()` 复用控制面的连接池。
- **进程内分发**：`rpc.Handler` 增加一个内部方法 `call(ctx, c) (any, error)`（`rpc.H` 实现为「绑定校验 → 执行」，`rpc.Raw` 返回不支持），导出 `rpc.Invoke(ctx, c, h)`。`/stander/:group` 流程：查 spec（`From == Web`）→ 把 JWT 中的 uid / roleCode 按 `common.HeaderUserKey/HeaderRoleKey` 写进 `RequestContext`（与 `/api/v1` 的 identity 中间件相同）→ `rpc.Invoke` → 结果 `json.Marshal` 后 `View.Apply` → `{code:0,data}`。service 层的 `callerOf(c)` 无需任何修改。
- **新建用户绑定套餐**：调用 `service.AssociatePlan(ctx, userID, planID)`（`plan/AssociatePlan` handler 的进程内入口），不再走 HTTP。
  （实现时调整：原计划经 `rpc.Invoke`，但 `Invoke` 从当前请求绑定参数，而新建用户请求的 body 不是 `AssociatePlanReq`，直接调函数更简单。）
- **CORS**：仅在 `CORS_ORIGINS` 非空时启用（`hertz-contrib/cors`）。生产经 web nginx 同源访问，不需要；原 admin 在 `CORS_ORIGINS=""` 时允许任意来源，此行为取消。
- **配置**：控制面新增读取环境变量 `JWT_SIGNING_KEY`（必填）、`CORS_ORIGINS`（可选）。`STANDER_URL`、`APP_PORT`、`Mysql` 不再需要。

### 权限（已确认，见 Q2）

admin 现状：除登录外只校验「已登录」，**任何普通用户都能调用 `PATCH /user/:id` 修改任意用户的密码、启用状态和角色**（包括给自己加 `SUPER_ADMIN`），也能新建 / 删除用户。合并时一并收紧：

| 路由 | 规则 |
| --- | --- |
| `GET /user`、`POST /user`、`DELETE /user/:id`、`PATCH /user/password/reset/:id`、`GET /role` | 当前角色为 `SUPER_ADMIN` |
| `PATCH /user/:id` | 超管可改任何字段；本人只能带 `oldPassword + newPassword` 改自己的密码 |
| `PATCH /user/profile/:id` | 超管，或资料属于本人 |
| `GET /user/detail` | 本人 |
| `POST /auth/current-role/switch/:role` | 只能切换到令牌中 `RoleCodes` 含有的角色（原实现可切到任意角色，包括 `SUPER_ADMIN`，会让上面的收紧形同虚设） |

前端现状与之相符：用户管理页 `meta.admin: true` 只对超管显示，个人资料页只改自己的资料和密码。

### 部署与发布

- `stander-controller` 增加 `JWT_SIGNING_KEY` 环境变量（来自已有的 `stander-secrets`），`readinessProbe` 改为 `httpGet /auth/captcha`。
- `stander-web` 的 `BACKEND_HOST` 改为 `stander-controller.<ns>.svc.cluster.local:8123`；`web/deploy/nginx.conf` 增加 `location /api/api/ { return 403; }`，避免经 web 触达 `/api/v1`。
- 删除 `deploy/k8s/naive-admin-go.yaml`、kustomization 中的 admin 镜像与 k8s-test 中对应 patch、`image-updater.yaml` 中的 admin 条目；`secret.example.yaml` 去掉 `Mysql` 键的说明（保留键不影响）。
- 发布顺序（测试环境 → 生产）：`kubectl apply -k` 之后手动 `kubectl -n <ns> delete deploy/naive-admin-go svc/naive-admin-go`（kustomize 不会自动删除）。
- 回滚：`git checkout <上一版本> -- deploy/k8s && kubectl apply -k deploy/k8s`，admin 镜像 `sha-453e105`（当前生产版本）仍在 ghcr，可直接恢复。

### 仓库清理

- 删除 `admin/`、`.github/workflows/admin.yml`；`Makefile` 的 `GO_MODULES` 只剩 `controller`，删除 `dev-admin`；`check.yml` 去掉 `admin/go.sum`。
- `web/vite.config.ts` 默认代理目标改为 `http://localhost:8123`，`web/.env.example`、`web/README.md` 同步。
- 文档：根 `CLAUDE.md` 架构图与表格、`controller/CLAUDE.md`、`spec.go` / `doc.go` 中「经 admin」的描述（`make gen` 重新生成 `docs/api.md`）、`deploy/k8s/README.md`、`deploy/k8s-test/README.md`。

## 已确认的决定

- **Q1 时区**：新建用户的 `createTime` 按 UTC 写入，与控制面其它数据一致，老数据不动。
- **Q2 权限收紧**：本次一并修复越权问题，规则见「设计 · 权限」。

## 行为修正（合并中顺带修复）

1. 用户 / 角色管理接口按「设计 · 权限」收紧（Q2）；切换角色只能切到自己拥有的角色。
2. 用原密码改密码时原密码错误返回「原密码不正确」（原来静默成功、实际未修改）。
3. `GET /user/detail` 不再返回密码哈希。
4. 可以新建「禁用」状态的用户（原 Gin 的 `binding:"required"` 会拒绝 `enable: false`）。
5. `PATCH /user/:id`、`/user/password/reset/:id` 要求路径 id 与 body 中的 `id` 一致。
6. 数据库错误会返回给前端（原实现忽略了大部分写操作的错误）。
7. JWT 只接受 HMAC 签名算法；`JWT_SIGNING_KEY` 为空时拒绝启动；CORS 只在设置了 `CORS_ORIGINS` 时启用。

发现但未处理（行为保持不变，需要时另开 spec）：

- 被禁用的用户仍然可以登录（原实现登录时不检查 `enable`）。
- 密码仍为无盐 md5。
- 新建用户时 `planId` 为 0 或套餐不存在：用户已创建，但接口返回错误（与原实现一致）。

## 任务

- [x] T1 `rpc.Invoke`：进程内执行 action（验证：`TestInvoke`）
- [x] T2 `pkg/console`：响应、JWT（兼容旧 token）、验证码、CORS、路由挂载；控制面启动时挂载并校验 `JWT_SIGNING_KEY`（验证：`TestJWTMiddleware`、`TestJWTCompatible`、`TestCaptcha`、`TestConsoleRequiresKey`）
- [x] T3 `/stander/:group` 进程内分发（验证：`TestConsoleStander`，覆盖原 admin 代理的全部用例）
- [x] T4 auth / user / role 路由迁移 + 权限规则（验证：`TestCheckUpdateUser`、`TestSuperAdminRoutes`、`TestSwitchRole`；读写数据库的部分待测试环境验证）
- [x] T5 删除 `admin/`、admin workflow；更新 Makefile、check.yml、web 开发代理与 nginx（验证：`make check`）
- [x] T6 部署清单：controller 环境变量 / 探针、web 后端地址、删除 naive-admin-go、k8s-test patch、image-updater（验证：`kubectl kustomize` 两个目录）
- [x] T7 文档：CLAUDE.md（根 / controller）、spec 注释与 `make gen`、deploy README
- [x] 收尾：`make gen` + `make check` 全绿；更新本文状态与 specs/README.md 索引
- [x] 测试环境按 R1 / R5 / R8 手工验证（见验收记录）
- [x] 生产发布（`sha-73a4773`）

## 验收记录

单测 / 本地（2026-12-07，`make check` exit 0）：

| # | 结果 |
| --- | --- |
| R1 | `TestCaptcha`（图片 + `X-Captcha-Id`、大小写不敏感、一次性）、`TestSwitchRole` 通过；**登录待测试环境验证** |
| R2 | `TestJWTMiddleware`：缺失 / 乱码 / 过期 / 其他密钥 / `alg: none` 均返回 HTTP 200 + `code 401` |
| R3 | `TestJWTCompatible`：用与原 `GenerateToken` 相同结构签发的令牌可解析；新令牌 JSON key 与旧令牌一致 |
| R4 | `TestConsoleStander`：Page / Field 整形、大整数不丢精度、身份写入 `callerOf` 使用的键、action 错误映射为 20001、非 web / 未知 action 拒绝、未登录 401 |
| R5 | 权限判定 `TestCheckUpdateUser`、`TestSuperAdminRoutes` 通过；**读写数据库的行为待测试环境验证** |
| R6 | `TestConsoleRequiresKey`、`TestControllerAndConsoleRoutes` 通过 |
| R7 | `pkg/api` 测试通过；`TestControllerAndConsoleRoutes` 确认两套路由同时注册后 `/api/v1` 仍要求内部令牌 |
| R8 | `kubectl kustomize deploy/k8s`、`deploy/k8s-test` 渲染成功，输出中不再有 naive-admin-go，web 的 `BACKEND_HOST` 指向控制面；**`/api/api/v1` 403 待测试环境验证** |
| R9 | `admin/`、`admin.yml` 已删除；`make check` 全绿 |

测试环境（2026-12-07，`sha-73a4773`）：

| 验收项 | 结果 |
| --- | --- |
| R1 登录 | 验证码返回 PNG + `X-Captcha-Id`；错误验证码被拒；用新建用户 + 验证码真实登录成功；同一验证码重复使用被拒 |
| R3 令牌兼容 | 按原 admin 结构签发的令牌可正常访问 `/user/detail`、`/user`、`/role` |
| R4 `/stander` | ListNodes / ListPlans / ListUsers / ListRules 正常；普通用户调用 `plan/AssociatePlan` 返回 `action not found` |
| R5 超管 | 新建用户并绑定套餐（`planId` 1，到期时间 +1 月，`createTime` 为 UTC）、禁用、重置密码、删除均成功；路径 id 与 body 不一致返回 `id mismatch`；用户详情不再含密码字段 |
| R5 普通用户 | `GET /user`、`GET /role`、`POST /user`、`DELETE /user/:id`、重置他人密码、改他人密码、给自己加角色 / 改启用状态、切换到 `SUPER_ADMIN`、改他人资料全部 `403`；改自己资料成功；原密码错误提示「原密码不正确」，原密码正确时修改成功 |
| R8 | `https://sf.byte.gs:8444/api/api/v1/...` 返回 403 |

验证用的临时用户已删除。另外发现：新建用户时用户名超过 `profile.nickName` 列长度会报错并整体回滚（原 admin 忽略该错误，会留下没有资料行的用户）。

生产发布（2026-12-07，控制面与 web 均为 `sha-73a4773`）：

- `kubectl apply -k deploy/k8s` 后控制面与 web 正常就绪，随后删除 `naive-admin-go` 的 Deployment 与 Service。
- 检查：验证码 200、`/api/api/v1` 403、未登录 401、首页 200；公网 agent 网关仍只放行两个接口（`ListNodes`、`/auth/captcha` 均 403）。
- agent：重启后 `ReportNetworkTraffic` 均为 200；只有控制面重启那几秒出现 1 次 502（`Recreate` 策略，属预期）。
  `RegisterNode` 的 500 来自同一个外部地址用不存在的节点 key 反复注册，发布前即存在，与本次无关。
- 回滚：把 `deploy/k8s` 恢复到本次 release 提交之前的版本后 `kubectl apply -k deploy/k8s`，即恢复 naive-admin-go（`sha-453e105`）与旧控制面 / web。

发布中的问题：测试环境的 image-updater 只更新镜像、不应用清单，合并后新控制面镜像先于 `JWT_SIGNING_KEY` 环境变量上线，
测试环境控制面因缺少密钥拒绝启动约 5 分钟，`kubectl apply -k deploy/k8s-test` 后恢复。以后改动 Deployment 配置（环境变量、探针等）的发布，
需要在合并后立即 apply 测试环境清单。
