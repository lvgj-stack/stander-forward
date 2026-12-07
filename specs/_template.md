# NNNN 标题

- 状态：草稿 | 已确认 | 进行中 | 已完成 | 已放弃
- 负责人：
- 涉及模块：controller / admin / web / deploy

## 背景

为什么要做，现状有什么问题（链接相关 issue / 代码位置）。

## 目标与非目标

- 目标：
- 非目标：明确不做的事，防止范围蔓延。

## 需求与验收标准

| # | 验收标准（当 … 时，系统应 …） | 验证方式 |
| --- | --- | --- |
| R1 | | 单测 `TestXxx` / `make check` / 页面操作步骤 |

## 接口变更

新增 / 修改的 `spec.Actions` 条目（无则写「无」）：

```go
{Group: "", Name: "", From: Web, Req: req.XxxReq{}, Resp: resp.XxxResp{}, View: ..., Doc: ""},
```

请求 / 响应结构体（`controller/pkg/service/req`、`resp`）：

```go
type XxxReq struct {
}
```

兼容性：是否影响已部署 agent（v1.0.3）或前端现有调用？如何兼容？

## 数据变更

表结构 / 索引变化（`controller/scripts/db_init.sql`），迁移方式，是否需要 `make dal`。无则写「无」。

## 设计

关键流程、权限规则、边界情况与错误处理。复杂流程可以画时序图。

## 任务

- [ ] T1 …（验证：…）
- [ ] T2 …
- [ ] 收尾：`make gen` + `make check` 全绿，更新本文状态与 specs/README.md 索引

## 验收记录

实现完成后填写：每条验收标准的验证结果、手工验证步骤与结论。
