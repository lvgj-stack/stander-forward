# 0032 登录改用 Cloudflare Turnstile 人机验证

- 状态：已完成
- 负责人：lvgj
- 涉及模块：controller / web

## 背景

控制台登录要手输 4 位图片验证码（`controller/pkg/console/captcha.go`），看不清、要换、要打字。
它同时是登录接口唯一的防暴力破解手段（没有限速和锁定），所以不能直接去掉，只能换成别的人机验证。
Cloudflare Turnstile 多数情况下自动通过，不用用户做任何事。

## 目标与非目标

- 目标：配置了 Turnstile（两个密钥和允许的域名）时，登录页只填用户名和密码，人机验证交给 Turnstile；没配置时和现在完全一样。
- 非目标：登录限速 / 账号锁定、更换密码哈希算法、其他接口的人机验证。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当 Turnstile 已启用时，登录应在校验密码**之前**向 Cloudflare 核验 `turnstileToken`；缺失或无效一律拒绝 | 单测 `TestLoginTurnstile` |
| R2 | 启用 Turnstile 后，正确的图片验证码也不能代替人机验证 | 单测 `TestLoginTurnstile` |
| R3 | 当核验服务不可达或返回异常时，应拒绝登录（失败关闭），提示与「验证未通过」区分开 | 单测 `TestLoginTurnstile` |
| R4 | 当两个密钥和域名白名单没有配齐时，登录仍用图片验证码 | 单测 `TestLoginCaptchaWithoutTurnstile` |
| R5 | `GET /auth/options` 只返回站点密钥（未启用为空串），任何响应都不含服务端密钥 | 单测 `TestAuthOptions` |
| R6 | 登录页按 `/auth/options` 显示 Turnstile 组件或图片验证码；登录失败后重置组件取新令牌 | 浏览器（本地控制面 + Cloudflare 官方测试密钥） |
| R7 | `/auth/captcha` 始终可用（部署清单的就绪探针访问它） | 单测 `TestAuthOptions`、浏览器 |
| R8 | 当 Turnstile 脚本加载不了时，登录页给出提示和重试按钮，不自动退回图片验证码 | 浏览器（拦截脚本） |
| R9 | 当控制面是旧版本（没有 `/auth/options`）时，新版前端仍用图片验证码登录 | 浏览器（接口返回 404） |
| R10 | 当核验结果的 `hostname` 不在白名单、或 `action` 不是 `login` 时，应拒绝；官方测试密钥的结果不带 `action`，只对它放过这一项 | 单测 `TestLoginTurnstile` |
| R11 | 当令牌超过 2048 字节时，应直接拒绝，不请求 Cloudflare | 单测 `TestLoginTurnstile` |
| R12 | 当图片验证码答案为空时，应拒绝，不论验证码 id 是否存在 | 单测 `TestLoginCaptchaRejectsEmptyAnswer` |

## 接口变更

`spec.Actions` 无变化（控制台登录路由不在 spec 里，`docs/api.md` 不受影响）。

- 新增 `GET /auth/options`（无需登录，`Cache-Control: no-store`）：`{"code":0,"data":{"turnstileSiteKey":""}}`。
- `POST /auth/login` 请求体新增 `turnstileToken`；`captcha` / `captchaId` 不再在绑定阶段标记必填（图片验证码模式下缺失仍会被拒绝，提示「验证码不正确」）。

新增环境变量（控制面）：`STANDER_TURNSTILE_SITE_KEY`、`STANDER_TURNSTILE_SECRET_KEY`、`STANDER_TURNSTILE_HOSTNAMES`（逗号分隔，忽略空格和大小写）。三个配齐才启用。

兼容性：

- agent 不受影响。已签发的登录令牌继续有效。
- 新前端 + 旧控制面：`/auth/options` 返回 404，走图片验证码。
- 旧前端 + 已配密钥的新控制面：**无法登录**（旧页面没有 Turnstile 组件）。所以必须先发布前端，再配置密钥。

## 数据变更

无。

## 设计

- 人机验证二选一，由控制面配置决定，客户端不能选：启用 Turnstile 时忽略验证码字段。
- 核验：`POST https://challenges.cloudflare.com/turnstile/v0/siteverify`（表单 `secret`、`response`），超时 10 秒。
  - `success=false` → 「人机验证未通过，请重试」，日志记录 `error-codes`。
  - `success=true` 但 `hostname` 不在 `STANDER_TURNSTILE_HOSTNAMES`，或 `action` 不是 `login`（登录页渲染组件时带的值）→ 同样按未通过处理，日志记录实际值。组件的域名列表可能比生产域名宽（如含 localhost），所以服务端再查一次。
  - 官方测试密钥的结果不带 `action`（带 `metadata.result_with_testing_key`），只对它放过 `action`；它返回的 `hostname` 固定是 `example.com`，生产上误配测试密钥会被域名校验拦住。
  - 令牌超过 2048 字节直接拒绝。
  - 网络错误 / 非 200 / 响应无法解析 → 「人机验证服务暂时不可用，请稍后重试」。服务端密钥填错属于这一类：实测返回 400 + `invalid-input-secret`，错误码记在日志里。
  - 不传 `remoteip`（可选参数）：控制面在两层反向代理之后，传错反而会误拒。
- 令牌只能用一次，密码输错后前端必须重置组件；重置前先清掉旧令牌，避免慢网络下被二次提交。
- 前端不做「Turnstile 失败就退回验证码」：那样脚本只要不带令牌就能绕过。

已知风险：

- 启用后，控制面访问不到 Cloudflare 时没人能新登录（已登录的不受影响）。回退：删掉密钥并重启控制面。
- 中国大陆网络下 Turnstile 组件可能加载慢或失败。

顺带修正：

- 图片验证码原来出图 80×40，页面按 120×40 铺满显示，上下各被裁掉约 10px。改为出图 120×40。
- 图片验证码的空答案现在直接拒绝：验证码库对不存在的 id 返回空串，和空答案相等时原来会放行。

## 任务

- [x] T1 controller：核验、登录分支、`/auth/options`（验证：`cd controller && go test ./pkg/console/`）
- [x] T2 web：登录页与 Turnstile 组件；mock 支持 `MOCK_TURNSTILE_SITE_KEY`（验证：`make web-check`）
- [x] T3 端到端：本地 MySQL + 控制面 + 前端，用官方测试密钥走浏览器（R6–R9）
- [x] T4 文档：`docs/development.md`、`docs/deploy.md`、`web/README.md`
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 上线步骤（发布时做）

1. 组件已创建（站点密钥 `0x4AAAAAAHMHQM8iRquOJFgf`，公开值）。确认组件的主机名里有 `sf.byte.gs`、`sf-test.byte.gs`。
2. 发布新版 controller 和 web 镜像。此时清单还没引用 Secret，行为不变。
3. k8s-deploy：`stander/base/stander-controller.yaml` 给控制面加三个 `env`，用 `secretKeyRef` 取自 Secret `stander-turnstile`（`optional: true`，和现有 `stander-cloudflare` 的写法一致）。Secret 的键名就是环境变量名，`STANDER_TURNSTILE_HOSTNAMES` 测试环境填 `sf-test.byte.gs`，生产填 `sf.byte.gs`。
4. 先做测试环境：建 Secret（如果还没有）、应用清单，确认能登录、同一令牌重复提交被拒、控制面能访问 `challenges.cloudflare.com`；再做生产。
5. 回退：删除 Secret 并重启控制面，回到图片验证码，不用换镜像。

## 验收记录

本地环境：一次性 MySQL 8.0 容器 + 真实控制面 + Vite，密钥用 Cloudflare 官方测试密钥，`siteverify` 走真实接口。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestLoginTurnstile`；实测无令牌被拒、有效令牌登录成功、密码错仍报「账号或密码不正确」 |
| R2 | 通过：同上（另做过变异检查：让验证码可替代时该测试失败） |
| R3 | 通过：单测覆盖 502、非 JSON、连不上、400 + `invalid-input-secret` |
| R4 | 通过：`TestLoginCaptchaWithoutTurnstile`；实测不配密钥时用图片验证码登录成功 |
| R5 | 通过：`TestAuthOptions` |
| R6 | 通过：浏览器登录进入控制台；密码错或服务端拒绝后组件重置并拿到新令牌；390 / 360px 无横向溢出（360px 用紧凑样式） |
| R7 | 通过：`TestAuthOptions`，实测启用时 `/auth/captcha` 返回 200 |
| R8 | 通过：拦截脚本后显示提示与重试，不发登录请求；放行后重试可登录 |
| R9 | 通过：让 `/auth/options` 返回 404，页面用图片验证码，且不请求 Cloudflare |
| R10 | 通过：`TestLoginTurnstile`；另用测试密钥对真实 `siteverify` 临时跑过，白名单含 `example.com` 放行、只含 `sf.byte.gs` 拒绝 |
| R11 | 通过：`TestLoginTurnstile` |
| R12 | 通过：`TestLoginCaptchaRejectsEmptyAnswer`（修复前失败） |

加上 `action` 和域名校验后重新跑过：浏览器里组件以 `action=login` 渲染，用测试密钥登录成功进入控制台。

真实密钥：服务端密钥经假令牌探测有效（`invalid-input-response`，不是 `invalid-input-secret`）；站点密钥在 localhost 上能渲染，显示需要点击的复选框（没有代点，所以还没有用真实令牌登录过）。

`make check` 通过，`pnpm build` 通过。

**待环境验证**：用真实令牌登录、同一令牌重复提交被拒、组件域名列表是否含 `sf.byte.gs` / `sf-test.byte.gs`、生产控制面能否访问 `challenges.cloudflare.com`、中国大陆网络下的加载情况。
