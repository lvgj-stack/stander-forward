# specs — 功能规格

非琐碎的改动（新功能、跨模块改动、协议 / 数据结构变化、行为变化）先在这里写 spec，再写代码。
spec 是人和 agent 之间的契约：人审需求与设计，agent 按任务清单实现并自证完成。

## 流程

1. **起草**：复制 [`_template.md`](_template.md) 为 `NNNN-<slug>.md`（编号递增），填写背景、需求（验收标准）、接口 / 数据变更、设计、任务清单。状态 `草稿`。
2. **评审**：人确认需求与设计（尤其是「接口变更」和「兼容性」两节），状态改为 `已确认`。
3. **实现**：按任务清单逐项完成并勾选；每完成一项跑相关测试。实现中发现设计要变，先改 spec 再改代码。
4. **验收**：`make check` 全绿，逐条核对验收标准（需要真实环境的写清手工验证结果），状态改为 `已完成`。

在 Claude Code 中可直接用 skill：`spec`（起草 / 实现一份 spec）、`add-action`（新增或修改接口的标准步骤）。

## 写好 spec 的要点

- 验收标准写成可检验的句子：「当 … 时，系统应 …」，避免「优化」「更好」这类不可验证的词。
- 接口变更直接写成 `spec.Actions` 的条目（Group / Name / From / Req / Resp / View），实现时原样落到 `controller/pkg/api/spec/actions.go`。
- 涉及 `From: agent / controller` 的协议必须说明对已部署 agent（最低 v1.1.0）的兼容方式。
- 任务按「可独立验证」切分，每项写明验证方式（哪个测试 / 哪条命令 / 哪个页面操作）。

## 索引

| 编号 | 标题 | 状态 |
| --- | --- | --- |
| [0001](0001-api-spec-refactor.md) | 以 API spec 为单一事实来源重构控制面接口层 | 已完成 |
| [0002](0002-embedded-gost.md) | agent 内置 gost 引擎，隧道证书由控制面下发 | 已完成 |
| [0003](0003-merge-admin-into-controller.md) | 把 admin（naive-admin-go）合并进控制面 | 已完成 |
| [0004](0004-agent-install-upgrade.md) | agent 安装 / 升级脚本重构与 release 流水线 | 已完成 |
| [0005](0005-agent-controller-url.md) | agent 控制端地址：默认值与 HTTPS 地址 | 已完成 |
| [0006](0006-readme-landing.md) | README 改为落地页：中英双语、截图、MIT 许可证 | 已完成 |
| [0007](0007-console-visual-redesign.md) | 控制台视觉改版：「夜间线路图」 | 已完成 |
| [0008](0008-version-and-install-options.md) | 控制台展示版本 + 安装命令自定义参数 | 已完成 |
| [0009](0009-native-relay-rewrite.md) | 原生转发重写：参考 gost 重新实现 relay 场景 | 已完成 |
| [0010](0010-agent-perf-tuning.md) | agent 性能调优：Go 1.26 + GC 参数 + 节点网络调优 | 已完成 |
| [0011](0011-traffic-stats-refactor.md) | 流量统计与运行指标采集重构 | 已完成 |
| [0012](0012-drop-v103-compat.md) | 删除 v1.0.3 兼容逻辑 | 已完成 |
| [0013](0013-plan-logic-refactor.md) | 套餐逻辑重构：周期计量、到期与管理 | 已完成 |
| [0014](0014-rule-list-filters.md) | 规则列表增加筛选条件 | 已完成 |
| [0015](0015-daily-traffic-query.md) | 按天查询流量：入口节点 / 规则 + 日期范围 | 已完成 |
| [0016](0016-live-node-status.md) | 节点页实时状态：agent 常驻 WS，上报兜底 | 已完成 |
| [0017](0017-node-traffic-breakdown.md) | 按机器查看流量分布（入口 / 出口） | 已完成 |
| [0018](0018-rule-traffic-range.md) | 规则页按时间范围展示流量 | 已完成 |
| [0019](0019-plan-management.md) | 套餐管理：新建、编辑、删除 | 已完成 |
| [0020](0020-node-allowed-exits.md) | 入口可选出口：管理员限制节点可以使用哪些出口 | 已完成 |
| [0021](0021-rule-pause-resume.md) | 规则暂停 / 启动 | 已完成 |
| [0022](0022-node-chain-grants.md) | 节点与隧道授权：控制台按角色授权节点和隧道 | 已完成 |
| [0023](0023-agent-no-log.md) | 安装时可关闭 agent 日志 | 已完成 |
| [0024](0024-domain-dns.md) | 域名管理与 DNS 解析 | 已完成 |
| [0025](0025-nginx.md) | 边缘 Nginx 配置管理 | 已完成 |
| [0026](0026-rule-domains.md) | 从转发规则绑定域名 | 已完成 |
| [0027](0027-assistant-harness.md) | 控制台 AI 运维助手：故障诊断、审批变更与执行复核 | 已完成 |
| [0028](0028-agent-runtime.md) | 运维 Agent Runtime、技能、工具与多节点巡检 | 已完成 |
| [0029](0029-runtime-reliability.md) | 运维助手审查修复与规则写入可靠性 | 已完成 |
| [0030](0030-floating-assistant.md) | 全局悬浮对话与节点离线提醒 | 已完成 |
| [0031](0031-cow-cat-redesign.md) | 控制台视觉改版「黑白奶牛」与奶牛猫助手 | 已完成 |
| [0032](0032-login-turnstile.md) | 登录改用 Cloudflare Turnstile 人机验证 | 已完成 |
| [0033](0033-multi-edge-and-proxy-presets.md) | 多边缘 Nginx 节点托管与反代预设（流式 / AI 网关 / 固定回源证书） | 已完成 |
