---
name: spec
description: 在 stander-forward 中按 spec 驱动开发——把需求写成 specs/NNNN-*.md（需求 / 接口 / 数据 / 设计 / 任务），确认后按任务清单实现并用 make check 自证完成。用于新功能、跨模块改动、协议或数据结构变化；用户说「写个 spec」「按 spec 实现 0003」时使用。
---

# spec 驱动开发

## 判断是否需要 spec

需要：新功能、新增 / 修改接口、改表结构、跨 controller / admin / web 的改动、改变现有行为。
不需要：拼写、样式、单文件小修复、纯重构且行为不变（直接改并 `make check`）。

## A. 起草 spec

1. 读根目录 `CLAUDE.md`、`specs/README.md`、`docs/api.md`（现有接口），以及与需求相关的 `controller/pkg/service/*.go`、`web/src/views/*.vue`。
2. 取 `specs/` 下最大编号 +1，复制 `specs/_template.md` 为 `specs/NNNN-<英文短横线 slug>.md`。
3. 填写：
   - **需求与验收标准**：每条写成「当 … 时，系统应 …」，并给出验证方式（单测名 / 命令 / 页面操作）。
   - **接口变更**：直接写出要加到 `controller/pkg/api/spec/actions.go` 的条目和 req / resp 结构体；说明 `From`（web / internal / agent / controller / gost）和前端返回形状（`Page` / `Field` / `Empty` / 原样）。
   - **兼容性**：涉及 `From: agent / controller / gost` 必须说明如何兼容已部署 agent（v1.0.3）——通常是新增 action 而不是修改。
   - **数据变更**：改 `controller/scripts/db_init.sql` 的 DDL 与迁移方式。
   - **任务**：按可独立验证切分，最后一项固定为「make gen + make check + 更新状态」。
4. 在 `specs/README.md` 索引中加一行，状态 `草稿`。
5. 把需求、接口变更、兼容性和有疑问的点简要汇报给用户确认；用户确认后状态改为 `已确认`。用户明确说「直接做」时可以跳过等待。

## B. 实现 spec

1. 读整份 spec，状态改为 `进行中`。
2. 按任务顺序实现。接口类任务遵循 skill `add-action`。每完成一项：跑相关测试（`cd controller && go test ./pkg/...`、`cd admin && go test ./...`、`make web-check`），通过后在 spec 里勾选。
3. 实现中发现设计需要调整：先改 spec 对应章节（写明原因），再改代码。
4. 收尾：
   - `make gen && make check` 必须全绿，失败就修，不要跳过；
   - 在「验收记录」逐条写验证结果；需要真实环境（MySQL、agent）的验收项写清手工步骤，标注「待环境验证」，不要声称已验证；
   - 状态改为 `已完成`，同步 `specs/README.md` 索引。
5. 向用户汇报：完成了哪些验收标准、哪些待环境验证、`make check` 结果。
