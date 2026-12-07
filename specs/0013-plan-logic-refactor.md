# 0013 套餐逻辑重构：周期计量、到期与管理

- 状态：已完成
- 负责人：
- 涉及模块：controller / web

## 背景

套餐（`traffic_plan`）绑定到用户（`user.plan_id / expiration_time / reset_traffic_time`），控制面每 30 秒按
「`reset_traffic_time` 往前一个周期」的日期窗口对 `user_daily_traffic` 求和得出本期已用流量，缓存在进程内存
（`service/traffic.go`）。梳理后发现的问题：

| # | 问题 | 位置 |
| --- | --- | --- |
| P1 | **超额即重置**：已用 > 套餐总量时用户被交给 `resetUserTraffic`，后者把重置时间设为「现在 + 一个周期」，统计窗口随之变成 `[昨天, 现在 + 周期]`，已用流量几乎清零——用超了反而拿到新配额（到期时间足够远时）；到期时间不够远时每 30 秒打一条误导性的 `user expired!` 日志 | `traffic.go` `refreshUserPlanUsage` / `resetUserTraffic` |
| P2 | **窗口边界重叠 / 漂移**：窗口是 `[重置时间 − 周期 − 1 天, 重置时间]` 的日期闭区间，边界当天的流量同时计入相邻两个周期；周期结束后按「现在」而不是原边界顺延，控制面停机后周期锚点会漂移 | 同上 |
| P3 | **永不过期的用户永远不重置流量**：前端「永不过期」= 到期时间为空，但 `resetUserTraffic` 把空到期时间当作已过期跳过，`reset_traffic_time` 停在过去，「本期已用」一直是那个旧窗口的值 | `traffic.go` |
| P4 | **续期后周期不恢复**：只有「到期时间 + 5 小时 > 现在 + 一个周期」才顺延重置时间。续期不足一个周期（如月付用户点「+30 天」遇到 31 天的月份）或处于最后一个不完整周期时，重置时间停在过去，用量显示停滞 | `traffic.go` |
| P5 | **「永不过期」保存无效**：前端传 `ExpirationTime: null`，`EditUser` 遇到 nil 直接跳过，到期时间不会被清空 | `user.go` `editUser` |
| P6 | **无法更换套餐 / 手动重置**：套餐只能在新建用户时绑定，之后没有任何入口修改；也没有手动开始新周期的入口 | `plan.go`、`Users.vue` |
| P7 | **新建用户不选套餐会报错**：套餐下拉可清空，前端传 `planId: 0`，`AssociatePlan` 查不到套餐返回 `record not found`，此时用户已经建好，页面却提示失败 | `plan.go`、`console/user.go` |
| P8 | **越权**：`user/GetUserPlanInfo` 可查任意用户；`user/ListUsers`、`user/EditUser` 没有任何权限校验——普通用户可以列出全部用户、**给自己续期** | `user.go` |
| P9 | **未绑定套餐时返回假数据**：套餐名默认「测试套餐」，到期 / 重置时间默认「现在」，首页把未绑定套餐的账号显示成一个 0 流量、今天到期的「测试套餐」 | `user.go` `getUserPlanInfo`、`Dashboard.vue` |
| P10 | 每 30 秒对每个用户各跑一次 `SUM` 查询；用量只在内存里，多副本各算各的、重启后 30 秒内显示 0；每分钟把所有用户的用量打一遍日志 | `traffic.go` |
| P11 | `scripts/db_init.sql` 没有 `traffic_plan`、`user_daily_traffic` 表，`user` 表也没有套餐相关列，按它初始化的库跑不起套餐功能 | `db_init.sql` |

## 目标与非目标

- 目标：
  - 本期已用流量精确、可解释：每个计费字节只计入一个周期，超额不会重置，周期按固定锚点顺延、与到期时间解耦。
  - 管理员能在控制台更换套餐、解绑、设置 / 清空到期时间、手动开始新周期；新建用户可以不绑定套餐。
  - 套餐相关接口按角色鉴权；未绑定套餐时如实返回。
  - 给出明确的套餐状态（未绑定 / 正常 / 流量用尽 / 已过期）供前端展示。
- 非目标：
  - **不做强制限制**：流量用尽或过期后不停止转发、不拦截新建规则（现状也没有）。需要时另起 spec，本 spec 提供的 `PlanStatus` 可直接作为判断依据。
  - 不做套餐本身的增删改（`traffic_plan` 仍由运维直接维护）。
  - 不改 agent 协议与流量上报 / 计费口径（spec 0011）。
  - 不整体修订 `db_init.sql` 中与套餐无关的过期 DDL。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当一批上报落库时，系统应把每个用户的计费流量增量在同一事务内累加到 `user.period_used`；批次重复（`BatchID` 已处理）时不累加 | 单测 `TestBuildStatsWrites`（增量来源不变）+ MySQL 集成测试 `TestMySQLStats` 断言 `period_used` |
| R2 | 当用户本期已用超过套餐总量时，系统不应重置已用流量或改动重置时间，只应把状态报告为 `exceeded` | 单测 `TestPlanStatusOf`；代码中不再存在「超额 → 重置」分支 |
| R3 | 当用户绑定了套餐且 `reset_traffic_time` ≤ 现在（或为空）时，后台任务应在 1 分钟内把已用清零，并把重置时间设为「从原重置时间起按整周期顺延后第一个晚于现在的时刻」（为空时为「现在 + 一个周期」），**无论到期时间是否为空或已过**；多副本并发时只生效一次 | 单测 `TestNextResetTime`；条件更新（CAS）见设计 |
| R4 | 当套餐周期值未知（不在 0–3）时，系统不应顺延（不死循环），并记录告警 | 单测 `TestNextResetTime` |
| R5 | 当超级管理员调用 `EditUser` 时：给 `ExpirationTime` 应设置到期时间；`NeverExpire: true` 应清空到期时间；两者同时给出应报错 | 单测 `TestEditUserFields` |
| R6 | 当超级管理员调用 `EditUser` 给出 `PlanId` 时：`0` 应解绑（清空重置时间、已用清零）；绑定另一个存在的套餐时，若用户原来未绑定或没有重置时间，应开始新周期（已用清零、重置时间 = 现在 + 新套餐周期），否则保留当前周期与已用；套餐不存在应报错且不修改任何字段 | 单测 `TestEditUserFields` |
| R7 | 当超级管理员调用 `EditUser` 带 `ResetTraffic: true` 时，系统应立即开始新周期（已用清零、重置时间 = 现在 + 一个周期）；用户（修改后）未绑定套餐时应报错 | 单测 `TestEditUserFields` |
| R8 | 当新建用户时 `planId` 为 0，系统应正常创建且不绑定套餐；不为 0 时绑定该套餐，到期时间与重置时间均为「现在 + 一个周期」，已用为 0 | 单测 `TestAddUser*`（console）+ `TestStartPeriodFields` |
| R9 | 当非超级管理员调用 `ListUsers` / `EditUser`，或调用 `GetUserPlanInfo` 查询他人时，系统应返回 `permission deny` | 单测 `TestPlanPermissions` |
| R10 | 当用户未绑定套餐时，`GetUserPlanInfo` 应返回 `PlanId: 0`、`PlanName: ""`、`Status: "none"`、到期 / 重置时间为 `null`，仍返回近 30 天每日流量；首页显示「未绑定套餐」 | 单测 + 页面（mock） |
| R11 | `ListUsers` / `GetUserPlanInfo` 应返回 `Status`（`none` / `active` / `exceeded` / `expired`，过期优先于用尽）与直接读自数据库的已用字节；旧字段 `UsedTraffic` / `PlanTraffic`（GB）继续返回 | 单测 `TestPlanStatusOf` + `make check` |
| R12 | 当控制面首次加上 `period_used` 列时，系统应按每日流量回填每个已绑定套餐用户的当前周期用量（并顺延停在过去的重置时间）；加列失败时不影响流量统计落库，只是套餐用量不累加 | MySQL 集成测试 `TestMySQLPlanBackfill`；生产待环境验证 |
| R13 | 用户管理页：每个用户可在「套餐」对话框中更换 / 解绑套餐、设置或清空到期时间、勾选「从现在开始新周期」；用量列显示状态与下次重置日期；首页套餐卡片显示状态，到期时间为空时显示「永不过期」 | 页面操作（mock） |

## 接口变更

修改的 `spec.Actions` 条目（均为 `From: Web`，只有控制台调用，可以直接改）：

```go
{Group: "user", Name: "GetUserPlanInfo", From: Web, Req: req.GetUserPlanInfoReq{}, Resp: resp.GetUserPlanInfoResp{},
	Doc: "用户套餐信息（状态、本期已用、到期 / 重置时间）与最近 30 天每日流量。普通用户只能查自己。"},
{Group: "user", Name: "ListUsers", From: Web, Req: req.ListUsersReq{}, Resp: resp.ListUsersResp{},
	View: Page("Users", "TotalCount"),
	Doc:  "分页查询用户及套餐状态、本期已用流量（仅超级管理员）。"},
{Group: "user", Name: "EditUser", From: Web, Req: req.EditUserReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "修改用户套餐：到期时间 / 永不过期、更换或解绑套餐、从现在开始新的流量周期（仅超级管理员）。"},
{Group: "plan", Name: "AssociatePlan", From: Internal, Req: req.AssociatePlanReq{}, Resp: resp.EmptyResp{},
	Doc: "新建用户时绑定套餐：PlanId 为 0 时不绑定；否则到期时间与流量重置时间设为一个周期之后、已用清零（控制台在进程内调用）。"},
```

请求 / 响应结构体：

```go
// req
type EditUserReq struct {
	ID             int32      `json:"ID,required"`
	ExpirationTime *time.Time `json:"ExpirationTime"` // 设置到期时间；为空不修改
	NeverExpire    bool       `json:"NeverExpire"`    // 清空到期时间（永不过期），不能与 ExpirationTime 同时给出
	PlanId         *int64     `json:"PlanId"`         // 更换套餐：0 解绑；为空不修改
	ResetTraffic   bool       `json:"ResetTraffic"`   // 从现在开始新的流量周期（已用清零）
}

// resp
type GetUserPlanInfoResp struct {
	Username         string
	PlanId           int64
	PlanName         string
	PlanPeriod       int32      // 0 月 / 1 季 / 2 半年 / 3 年
	Status           string     // none / active / exceeded / expired
	ExpirationTime   *time.Time // null = 永不过期（或未绑定）
	ResetTrafficTime *time.Time // 本周期结束 = 下次重置；未绑定时 null
	PlanTraffic      int32      // GB（取整），保留兼容；新代码用 PlanBytes
	UsedTraffic      int32      // GB（取整），保留兼容；新代码用 UsedBytes
	PlanBytes        int64
	UsedBytes        int64
	DailyTraffics    []DailyTraffic
}

type UserTo struct {
	*entity.User          // 新增 periodUsed（本期已用字节）
	Status      string    // none / active / exceeded / expired
	UsedTraffic int64     // GB（取整），保留兼容；新代码用 UsedBytes
	UsedBytes   int64
}
```

兼容性：

- 不涉及 `From: Agent / Controller` 的 action，已部署 agent 不受影响。
- `EditUser` 新字段都是可选的；旧前端只传 `ExpirationTime` 时行为不变（旧前端「永不过期」原本就不生效）。
- `GetUserPlanInfo` 的 `ExpirationTime` / `ResetTrafficTime` 由零值时间改为可为 `null`；前端已有 `isValidTime` 兼容两种形式。
- `ListUsers` / `EditUser` 改为仅超级管理员：前端只有「用户与套餐」页（`admin: true`）调用，不影响普通用户页面。

## 数据变更

`user` 表新增一列（控制面启动时由 `model.Migrate` 自动添加，与 spec 0008 的 `agent_version` 相同方式，多副本并发加列时后到者收到 1060 视为成功）：

```sql
ALTER TABLE user ADD COLUMN period_used BIGINT NOT NULL DEFAULT 0 COMMENT '当前流量周期已用计费流量（字节）';
```

- 首次加列成功的副本执行一次回填（见设计「迁移与回填」）。
- `scripts/db_init.sql` 补上 `traffic_plan`、`user_daily_traffic` 两张表和 `user` 的 `plan_id / expiration_time / reset_traffic_time / period_used` 列（P11）。
- 需要 `make dal`：本地 MySQL 8.0 容器按现有 entity 建表、确认基线重新生成零差异后加列再生成，最终 diff 只有 `user` 的新增字段。

## 设计

### 模型

- **周期**：`reset_traffic_time` 是当前流量周期的结束时刻（也是下次重置时刻），周期长度由套餐 `period` 决定。周期只由「锚点 + 整周期」推进，与到期时间无关。
- **已用**：`user.period_used` 是当前周期已用的计费字节，和 `user_daily_traffic`、`rules.traffic` 在同一个统计事务里累加（spec 0011 的 `saveStats`），批次去重天然覆盖。不再从每日流量按日期窗口反推，也不再有进程内缓存。
- **到期**：`expiration_time` 为空表示永不过期；只影响状态，不影响周期推进。
- **状态**（纯函数 `planStatusOf`）：未绑定套餐 → `none`；到期时间非空且 ≤ 现在 → `expired`；套餐总量 > 0 且已用 ≥ 总量 → `exceeded`；否则 `active`。

### 周期顺延（后台任务，每分钟）

```
users := plan_id != 0 AND (reset_traffic_time IS NULL OR reset_traffic_time <= now)
for u in users:
    next, ok := nextResetTime(u.reset_traffic_time, period, now)   // 纯函数
    if !ok { warn(未知周期); continue }
    UPDATE user SET period_used = 0, reset_traffic_time = next
     WHERE id = u.id AND reset_traffic_time <=> 旧值          -- CAS：多副本只有一个生效
```

`nextResetTime`：旧值为空 → `now + 1 周期`；否则从旧值起反复 `+1 周期` 直到晚于 `now`（保持锚点，不漂移）；周期未知返回 `ok = false`；循环设上限防御异常数据。

周期边界附近最多约 1 分钟（顺延任务间隔 + agent 上报间隔）的流量会计入上一个周期，可接受。

### 管理操作（`EditUser`，仅超级管理员）

纯函数 `editUserFields(user, newPlan, req, now) (map[string]any, error)` 计算要更新的列，handler 只负责查库与写库：

1. `ExpirationTime` 与 `NeverExpire` 同时给出 → 报错；`ExpirationTime` → 设置；`NeverExpire` → 置 `NULL`。
2. `PlanId`：
   - `0` → `plan_id = 0, reset_traffic_time = NULL, period_used = 0`；
   - 等于当前套餐 → 不变；
   - 其他 → 先查套餐，不存在报错（整个请求不写库）；`plan_id = X`；原来未绑定或没有重置时间时开始新周期，否则保留当前周期锚点与已用（升级 / 降级当期不清零；下次顺延按新套餐周期）。
3. `ResetTraffic` → 以（修改后的）套餐开始新周期：`period_used = 0, reset_traffic_time = now + 周期`；未绑定套餐报错。
4. 没有任何字段要改 → 直接成功。

「开始新周期」统一由 `startPeriodFields(period, now)` 生成；`AssociatePlan`（新建用户）复用它并额外把到期时间设为 `now + 周期`，`PlanId == 0` 时直接返回成功。

### 权限

- `GetUserPlanInfo`：`UserId` 必须等于当前用户，超级管理员不限。
- `ListUsers` / `EditUser`：仅超级管理员。
- `ListPlans`：不变（套餐列表不敏感）。

### 迁移与回填

`model.Migrate` 改为返回本次新加的列。`period_used` 是本副本新加的时，`service.Setup` 在启动后台任务前执行一次回填：

```
for u in 已绑定套餐且周期已知的用户:
    end   := 重置时间在未来 ? 重置时间 : nextResetTime(重置时间, 周期, now)
    start := end − 1 周期
    used  := SUM(user_daily_traffic.total_traffic WHERE user_id = u AND date >= DATE(start))
    UPDATE user SET reset_traffic_time = end, period_used = used WHERE id = u
```

回填按天粒度，是一次性的近似（周期起始当天的流量整天计入）。加列失败（例如账号无 ALTER 权限）时：
`service` 记录「套餐用量不可用」，统计事务不再累加 `period_used`、顺延任务不启动，流量统计照常落库；
页面上已用显示为 0。

### 前端

- `Users.vue`：「续期」改为「套餐」对话框：套餐下拉（含「不绑定」）、到期时间（快捷 +30 / 90 / 180 / 365 天、永不过期）、勾选「从现在开始新周期（已用清零）」；只提交有变化的字段。用量列下方显示「N 天后重置」，状态为 `exceeded` 时显示「流量用尽」。
- `Dashboard.vue`：`PlanId` 为 0 时显示「未绑定套餐」；到期为空显示「永不过期」；状态为 `exceeded` / `expired` 时显示标签。
- `mock/server.mjs` 同步新字段与 `EditUser` 语义。

## 任务

- [x] T1 数据：`db_init.sql` 补齐套餐 DDL；本地 MySQL 容器 `make dal`，diff 只有 `user.period_used`（验证：`git diff --stat controller/pkg/model`）
- [x] T2 迁移：`model.Migrate` 加 `period_used` 列并返回新加的列；`RunController` 传给 `service`（验证：`go test ./pkg/model/`）
- [x] T3 计量：`saveStats` 在事务里累加 `period_used`；删除 `traffic.go` 的内存缓存、按窗口求和与超额重置逻辑（验证：`go test ./pkg/service/`、MySQL 集成测试）
- [x] T4 周期：`nextResetTime`、`planStatusOf`、`startPeriodFields` 纯函数 + 单测；每分钟顺延任务（CAS）；回填（验证：`TestNextResetTime`、`TestPlanStatusOf`、`TestMySQLPlanBackfill`）
- [x] T5 接口：`EditUser` 新语义（`editUserFields` + 单测）、`AssociatePlan` 允许 0、`GetUserPlanInfo` / `ListUsers` 新字段与权限（验证：`TestEditUserFields`、`TestPlanPermissions`）
- [x] T6 控制台：新建用户 `planId` 为 0 不报错（验证：`TestAssociatePlanZero`；console 侧只改了失败提示）
- [x] T7 前端：`types.ts` / `index.ts`、`Users.vue` 套餐对话框与用量列、`Dashboard.vue` 套餐卡片、mock（验证：`make web-check` + `pnpm mock` 页面操作）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

实现中的调整（均不改变上文的接口与语义）：

- `make dal` 原来在 `controller/` 下执行 `go run ./dal/cmd`，而生成器的输出路径相对当前目录，会写到仓库外；改为在 `controller/dal/cmd` 下执行。
- `db_init.sql` 里 `INSERT INTO user VALUES (...)` 没写列名，加列后会失败，改为显式列名。
- 统计事务里 `user_daily_traffic` 的多行 upsert 与 `period_used` 累加都按用户 ID 排序，固定不同节点并发批次的加锁顺序。
- 已知约束（后续可优化）：遗留 `user` 表的 `id` 没有索引，`UPDATE user … WHERE id = ?` 会扫全表并加锁，各节点的统计事务在 `user` 表上串行（用户表很小，单次为毫秒级；加锁顺序一致，不会死锁）。需要时可给 `user.id` 加普通索引（会改变生成的 entity 标签，另行处理）。

## 验收记录

2026-12-07，`make check` 全绿（gen-check / vet / gofmt / go test / build / web typecheck / install.sh 112 项断言；本机未装 shellcheck，CI 执行）。
MySQL 集成测试在本地 MySQL 8.0 容器执行：`STANDER_TEST_DSN_ADDR=127.0.0.1:13307 go test -tags mysql -run MySQL ./pkg/service/`，
`TestMySQLStats`、`TestMySQLPlanPeriods`、`TestMySQLPlanBackfill`、`TestMySQLPlanColumnMissing` 全部通过。

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestMySQLStats` 断言重复批次后 `period_used` 为 900 / 2000（与每日流量一致）。 |
| R2 | 通过：`TestPlanStatusOf`（已用 ≥ 总量 → `exceeded`）；「超额 → 重置」分支已随 `traffic.go` 的旧逻辑删除。 |
| R3 | 通过：`TestNextResetTime`（保持锚点、空值、等于 now）；`TestMySQLPlanPeriods`：周期已过的用户（含永不过期、已过期）清零并按锚点顺延，连跑两次结果不变，进行中的周期不动。 |
| R4 | 通过：`TestNextResetTime`（未知 / 负周期 ok=false，极旧数据有上限）；`TestMySQLPlanPeriods` 中周期无效的用户不被修改。 |
| R5 | 通过：`TestEditUserFields`（设置 / 清空 / 同时给出报错）；`TestMySQLPlanPeriods` 验证永不过期落库为 NULL。 |
| R6 | 通过：`TestEditUserFields` + `TestMySQLPlanPeriods`（换套餐保留周期与已用、解绑、从未绑定到绑定开始新周期、套餐不存在不写任何字段）。 |
| R7 | 通过：`TestEditUserFields`（开始新周期、未绑定 / 解绑同时重置报错、套餐周期无效报错）。 |
| R8 | 通过：`TestAssociatePlanZero`、`TestAssociatePlanFields`、`TestMySQLPlanPeriods`（0 不绑定、不存在报错、绑定后到期 = 重置时间）。控制台绑定失败时提示「用户已创建，但绑定套餐失败」。 |
| R9 | 通过：`TestPlanPermissions`（普通用户 / 无身份调用 ListUsers、EditUser、查他人 GetUserPlanInfo 均为 permission deny）；`TestMySQLPlanPeriods` 中普通用户查自己成功、改自己被拒。 |
| R10 | 通过：`TestPlanInfoOf`；页面（mock）：解绑后首页套餐卡片显示「未绑定套餐」。 |
| R11 | 通过：`TestPlanStatusOf`、`TestUserTo`、`TestPlanInfoOf`（旧 GB 字段仍返回）。 |
| R12 | 通过：`TestMySQLPlanBackfill`（周期内每日流量求和、停在过去的重置时间顺延）、`TestMySQLPlanColumnMissing`（缺列时统计落库与新建用户绑定套餐都成功；`Migrate` 只在本次新加时返回该列，再跑一次为空）。生产待环境验证：部署后看控制面日志有 `[plan] backfill user …`、无 `[model] migrate failed`，并抽查几位用户的「本期已用」与近一个周期的每日流量之和一致。 |
| R13 | 通过（mock，`pnpm mock` + vite）：用户列表显示「流量用尽」标签与下次重置日期，未绑定用户显示「未绑定」/「—」；「套餐」对话框给未绑定用户选择套餐时提示「绑定后从现在开始新的流量周期」，+30 天后保存，列表变为 0 B / 200 GB 并显示新的重置与到期日期；对已超额用户点「永不过期」并勾选「从现在开始新周期」，保存后已用清零、到期显示「永不过期」；首页套餐卡片显示到期 / 重置时间，解绑后显示「未绑定套餐」。浏览器控制台无报错。 |
