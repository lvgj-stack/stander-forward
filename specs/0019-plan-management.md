# 0019 套餐管理：新建、编辑、删除

- 状态：已完成
- 负责人：
- 涉及模块：controller / web

## 背景

流量套餐（`traffic_plan`）目前只有 `plan/ListPlans` 一个只读接口；spec 0013 把「套餐本身的增删改」列为非目标，
新建套餐、改流量 / 周期 / 名称都要运维直接改数据库。「用户与套餐」页（`web/src/views/Users.vue`）顶部的套餐卡片只做展示。

本 spec 让超级管理员在控制台完成套餐的新建、编辑、删除。

## 目标与非目标

- 目标：
  - 超级管理员可以在「用户与套餐」页新建套餐、修改套餐名称 / 每周期流量 / 周期、删除没有用户绑定的套餐。
  - 编辑已被用户绑定的套餐时，行为明确且与 spec 0013 的周期模型一致（见「设计 · 编辑对已绑定用户的影响」）。
  - 三个写接口仅超级管理员可调用。
- 非目标：
  - 不改用户绑定 / 换套餐 / 续期逻辑（仍是 `user/EditUser`，spec 0013）。
  - 不做「编辑套餐时批量重置绑定用户的周期」；需要时仍按用户在「套餐」对话框里勾选「从现在开始新周期」。
  - 不做套餐价格、排序、上下架等新属性；不改表结构。
  - 不做强制限流（同 spec 0013）。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | 当超级管理员调用 `AddPlan`，名称（去首尾空格后）为 1–64 个字符、每周期流量 > 0、周期为 0–3 时，系统应创建套餐并返回其 `ID`；`ListPlans` 随即包含它 | 单测 `TestPlanOf` + MySQL 集成测试 `TestMySQLPlanManage` |
| R2 | 当名称为空 / 超过 64 字符、流量 ≤ 0、周期不在 0–3 时，`AddPlan` / `EditPlan` 应报错且不写库 | 单测 `TestPlanOf` |
| R3 | 当名称与另一个未删除的套餐重名时，`AddPlan` / `EditPlan` 应报错「套餐名称已存在」；`EditPlan` 保持自身名称不变时不算重名 | `TestMySQLPlanManage` |
| R4 | 当超级管理员调用 `EditPlan` 时，系统应更新该套餐的名称、每周期流量与周期；套餐不存在（或已删除）时报错「套餐 N 不存在」 | `TestMySQLPlanManage` |
| R5 | 当被编辑的套餐有用户绑定时：名称与每周期流量应立即生效（`ListUsers` / `GetUserPlanInfo` 的套餐名、总量、`Status` 按新值计算，`period_used` 不变）；周期变化不改动用户当前的重置时间与到期时间，从下一次顺延起按新周期推进 | `TestMySQLPlanManage` |
| R6 | 当超级管理员调用 `DeletePlan` 且仍有用户绑定该套餐时，系统应拒绝并提示绑定人数；没有用户绑定时应删除（软删除），之后 `ListPlans` 不再返回它、`EditUser` 绑定它报「套餐 N 不存在」 | `TestMySQLPlanManage` |
| R7 | 当非超级管理员（含无身份）调用 `AddPlan` / `EditPlan` / `DeletePlan` 时，系统应返回 `permission deny` | 单测 `TestPlanManagePermissions` |
| R8 | 用户与套餐页：套餐区始终显示（没有套餐时也显示「新建套餐」入口）；可新建套餐（名称、每周期流量 GB、周期）；每张套餐卡片可编辑与删除；有用户绑定的套餐删除按钮禁用并提示原因；编辑已绑定套餐时对话框提示影响（见设计）；保存后套餐卡片、用户列表、新建用户 / 换套餐下拉同步刷新 | `make web-check` + `pnpm mock` 页面操作 |

## 接口变更

新增 `spec.Actions` 条目（均为 `From: Web`，只有控制台调用）：

```go
{Group: "plan", Name: "AddPlan", From: Web, Req: req.AddPlanReq{}, Resp: resp.AddPlanResp{},
	View: Field("ID"),
	Doc:  "新建流量套餐：名称 1–64 字符且不重名、每周期流量（字节）> 0、周期 0 月 / 1 季 / 2 半年 / 3 年（仅超级管理员）。"},
{Group: "plan", Name: "EditPlan", From: Web, Req: req.EditPlanReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "修改套餐名称 / 每周期流量 / 周期，校验同 AddPlan（仅超级管理员）。绑定该套餐的用户：名称与流量立即生效，周期从下一次重置起生效。"},
{Group: "plan", Name: "DeletePlan", From: Web, Req: req.DeletePlanReq{}, Resp: resp.EmptyResp{},
	View: Empty(),
	Doc:  "删除套餐（软删除，仅超级管理员）；仍有用户绑定时拒绝。"},
```

请求 / 响应结构体：

```go
// req
type AddPlanReq struct {
	PlanName     string `json:"PlanName"`     // 去首尾空格后 1–64 字符，不与未删除的套餐重名
	TotalTraffic int64  `json:"TotalTraffic"` // 每周期计费流量（字节），> 0
	Period       int32  `json:"Period"`       // 0 月 / 1 季 / 2 半年 / 3 年
}

// EditPlanReq 整体替换套餐的三个属性（控制台编辑对话框总是提交全部字段），校验同 AddPlanReq。
type EditPlanReq struct {
	ID           int64  `json:"ID,required"`
	PlanName     string `json:"PlanName"`
	TotalTraffic int64  `json:"TotalTraffic"`
	Period       int32  `json:"Period"`
}

type DeletePlanReq struct {
	ID int64 `json:"ID,required"`
}

// resp
type AddPlanResp struct {
	ID int64
}
```

兼容性：

- 不涉及 `From: Agent / Controller` 的 action，已部署 agent 不受影响。
- 只新增 action，`ListPlans` 及其返回不变；旧前端不受影响。

## 数据变更

无。`traffic_plan` 已有 `deleted_at`（gorm 软删除），`ListPlans`、`findPlan`、`Preload(TrafficPlan)` 都已自动排除已删除的套餐。

## 设计

### 校验（纯函数）

`planOf(name string, total int64, period int32) (*entity.TrafficPlan, error)`：去首尾空格后校验名称长度（按字符计，1–64）、
`total > 0`、`period` 在 `entity.Month..entity.Year`，返回规范化后的套餐（不含 ID）。`AddPlan` 与 `EditPlan` 共用。
（实现时由草稿中返回列 map 的 `planFields` 改为返回实体：新建直接 `Create`，编辑取其字段写三列，少一次转换。）

重名检查：查 `plan_name = ? AND id <> ?`（新建时 id 为 0）的未删除套餐，存在则报「套餐名称「X」已存在」。
`EditPlan` 只在名称有变化时查重，存量数据里已经同名的套餐仍可编辑其它属性。
并发新建同名套餐的竞态不处理（表上没有唯一索引，仅超级管理员操作，可接受）。

### 编辑对已绑定用户的影响

与 spec 0013 的周期模型一致：用户的 `reset_traffic_time`（当前周期结束时刻）、`expiration_time`、`period_used` 都存在
`user` 表上，套餐只提供「每周期流量」与「周期长度」。

| 修改 | 影响 |
| --- | --- |
| 名称 | 立即生效（各处都是查询时 Preload 套餐） |
| 每周期流量 | 立即生效：`planStatusOf` 按新总量判断 `exceeded`；本期已用不变。调小到已用之下会立刻变为「流量用尽」，调大会恢复为「正常」 |
| 周期 | 不改任何用户的当前重置时间和到期时间；当前周期按原结束时刻结束，之后 `rollPlanPeriods` 按新周期顺延。与 0013 中「换套餐保留当前周期，下次顺延按新套餐周期」相同 |

前端编辑对话框在套餐有绑定用户时提示：「已有 N 位用户使用该套餐：名称与流量立即生效；周期变化从各用户下一次重置起生效。」

### 删除

1. 统计 `user.plan_id = ID` 的用户数，> 0 时报错「仍有 N 位用户使用该套餐，请先为他们更换或解绑套餐」。
2. 否则软删除（`dal.TrafficPlan.Delete`，写 `deleted_at`），套餐不存在时报「套餐 N 不存在」。

统计与删除之间如果恰好有管理员把某用户绑定到该套餐（竞态，仅超级管理员操作，概率极低）：该用户会显示为「未绑定」状态
（`planStatusOf` 看到套餐行不存在）、顺延任务跳过并告警；管理员给他重新选择套餐即可恢复。不为此加锁。

### 权限

`AddPlan` / `EditPlan` / `DeletePlan` 第一步判断 `callerOf(c).superAdmin()`，否则 `permissionDenyError`（不碰数据库）。
`ListPlans` 不变。

### 前端

- `api/index.ts`：`planApi.add / edit / remove`。
- `Users.vue` 套餐区：
  - 始终显示；末尾一张虚线「新建套餐」卡片。
  - 每张卡片右上角两个小按钮：编辑、删除（`NPopconfirm`）；有绑定用户时删除按钮禁用，悬停提示「N 位用户在使用，先为他们更换套餐」。
  - 新建 / 编辑共用一个对话框：名称（必填）、每周期流量（`NInputNumber`，单位 GB，最小 0.01，两位小数）、周期（月 / 季 / 半年 / 年）。
    编辑时若流量的 GB 值未改动，提交原字节数，避免四舍五入改动存量套餐的精确值。
  - 保存 / 删除成功后重新拉取套餐列表并刷新用户表格。
- `mock/server.mjs`：实现 `AddPlan` / `EditPlan` / `DeletePlan`（含重名、绑定用户时拒绝删除）。

## 任务

- [x] T1 接口：`req` / `resp` 结构体、`spec.Actions` 三个条目、`planOf` + 三个 handler + 实现表登记（验证：`go test ./pkg/...`，`TestHandlersMatchSpec`、`TestPlanOf`、`TestPlanManagePermissions`）
- [x] T2 MySQL 集成测试 `TestMySQLPlanManage`：新建 / 重名 / 编辑 / 编辑对绑定用户的影响 / 有绑定时拒绝删除 / 删除后不可见（验证：本地 MySQL 容器 `go test -tags mysql -run MySQLPlanManage ./pkg/service/`）
- [x] T3 前端：`planApi`、`Users.vue` 套餐区与对话框、mock（验证：`make web-check` + `pnpm mock` 页面操作）
- [x] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

实现中的调整（不改变接口与语义）：

- 校验函数由草稿中返回列 map 的 `planFields` 改为返回实体的 `planOf`；`EditPlan` 只在名称变化时查重（见「设计 · 校验」）。
- 编号：起草时用 0018，发现另一个分支（`lvgj-stack/feat-rules-traffic-time`）已占用 `0018-rule-traffic-range.md`，改为 0019。

2026-12-07，`make check` 全绿（gen-check / vet / gofmt / go test / build / web typecheck / install.sh 112 项断言；本机未装 shellcheck，CI 执行）。
MySQL 集成测试在本地 MySQL 8.0.46 容器执行：`STANDER_TEST_DSN_ADDR=127.0.0.1:13329 go test -tags mysql -run 'MySQLPlan|MySQLStats' ./pkg/service/`，
`TestMySQLPlanManage`、`TestMySQLPlanPeriods`、`TestMySQLPlanBackfill`、`TestMySQLPlanColumnMissing`、`TestMySQLStats` 全部通过。
（同一容器上全量 `-run MySQL` 时，spec 0017 的 `TestMySQLExitNodeMigration` 失败：它断言 `INSTANT_COLS > 0`，而 MySQL 8.0.29+
该列仍存在但恒为 0，跳过条件不生效；与本 spec 无关，未改动。）

| # | 结果 |
| --- | --- |
| R1 | 通过：`TestPlanOf`（名称去空格、64 字符边界、四种周期）；`TestMySQLPlanManage` 新建后 `ListPlans` 包含新套餐且名称已去空格。 |
| R2 | 通过：`TestPlanOf`（空 / 空白名称、65 字符、流量 0 与负数、周期 -1 与 4 均报错）；`TestMySQLPlanManage` 中周期 9、空名称编辑报错。 |
| R3 | 通过：`TestMySQLPlanManage`（新建「月付」与已有「 月付 」重名、编辑改成另一个套餐的名字均报「已存在」；保持名称不变可编辑；存量同名套餐保持名称时仍可编辑；删除后的名称可复用）。 |
| R4 | 通过：`TestMySQLPlanManage`（改名 / 流量 / 周期落库；ID 999 与已删除套餐报「不存在」）。 |
| R5 | 通过：`TestMySQLPlanManage`（流量 1000 → 500 后已用 800 的用户立即 `exceeded`，再调到 5000 恢复 `active`；改名后 `GetUserPlanInfo` 返回新名称；用户的重置时间、到期时间、已用不变；季付改月付后，停在过去的周期按月顺延）。 |
| R6 | 通过：`TestMySQLPlanManage`（有 1 位用户时拒绝且套餐仍在；解绑后删除成功，`deleted_at` 已写入，`ListPlans` 不再返回，`EditPlan` / `EditUser` 绑定 / 再次删除均报「不存在」）。 |
| R7 | 通过：`TestPlanManagePermissions`（普通用户与无身份调用三个接口均为 `permission deny`，不访问数据库）。 |
| R8 | 通过（mock，`MOCK_PORT=8139 pnpm mock` + vite）：套餐区末尾显示虚线「新建套餐」卡片；空名称提示「请输入套餐名称」；与「基础版」重名时提示已存在且对话框不关闭；新建「季付 300G」300.5 GB / 季付后卡片显示 300.5 GB、0 位用户、删除可用；编辑「基础版」（2 位用户）时对话框显示影响提示，改为「基础版 Plus」300 GB 后卡片与用户列表同步更新，alice 由「流量用尽」变为 71%；有用户的套餐删除按钮禁用并悬停提示「2 位用户在使用，先为他们更换或解绑套餐」；确认删除「季付 300G」后卡片消失；深色主题显示正常；浏览器控制台无警告 / 错误。 |

生产待环境验证：部署后用超级管理员新建一个测试套餐 → 改名 / 改流量 → 删除；对一个有用户的套餐把流量调小，确认该用户状态立即变为「流量用尽」，再改回。

测试环境（2026-12-07，sha-c786a0a，随 spec 0018 一起发布前验证）：经 `/api/v1` 以超级管理员新建套餐「tmp-0018-release-check」1 GB / 月付 →
改名、改为 2 GB / 季付后 `ListPlans` 返回新值 → 删除后 `ListPlans` 不再返回。有用户套餐的流量调小 / 状态变化未在真实环境验证，生产仍待验证。
