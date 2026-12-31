# 0028 运维 Agent Runtime
- 状态：已完成
- 涉及模块：controller / web

## 背景与目标
0027 的四个固定动作无法处理跨节点排查。将推理、计划、工具和策略从 service 拆出，使单规则操作和只读巡检共享运行时。保留原生转发协议和人工确认。用户已要求直接实施。

## 需求与验收标准
|编号|验收标准|验证|
|---|---|---|
|R1|单规则与全局任务按范围生成工具，支持多步规划、动态调用、并行子 Agent、Skill 匹配|离线回放、MySQL|
|R2|巡检仅处理可见资源，对比连续两个完整 24 小时窗口，区分缺样本与零值，列出下降超过 50% 的规则和节点异常|固定时间数据、越权测试|
|R3|主备模型、流式工具调用、MCP 发现与调用有超时、白名单与输入输出限制|本地协议服务|
|R4|上下文压缩、同身份同资源的跨任务记忆、预算、检查点、钩子与可回放追踪在刷新重启后仍有效|单测、MySQL、浏览器|
|R5|SSE 提供面向用户的推理进度、证据与结论，断线续读。审批和故障恢复沿用 0027|浏览器、回归套件|
|R6|离线评估覆盖正常及恶意请求，有可重跑的命令与失败判定|go test、make check|

## 接口和数据
原有 Web action assistant/StartRun 的 req.StartRunReq 增加可选 Skill string。Mode=fleet 且 RuleID=0 只允许巡检，已有模式仍要求正 ID。新增 {Group: "assistant", Name: "ListAssistantSkills", From: Web, Req: req.EmptyReq{}, Resp: resp.AssistantSkillsResp{}}，原样返回 Rules、Fleet 两个字符串数组。仅返回名称，供显式选择。其余 action 与 resp.RunResp 原样返回。新增 GET /stream/assistant?run=…&after=… 使用控制台 JWT 与现有 SSE 框架。节点协议和数据库结构不变，复用 assistant_run.checkpoint 与 assistant_event。升级时旧策略下未完成计划失效，已下发操作保持只读复核。

## 设计
模型使用受限函数调用或兼容 JSON，工具注册从 spec.Web 筛选并绑定服务端参数，模型无权提交身份、目标或下发请求。MCP 只接入部署者明确授权的只读工具。子任务隔离上下文，预算由父任务预留，不能递归或写入。技能为可信部署目录下的声明式 SKILL.md。跨任务记忆取自同用户、角色与规则的历史事件。前端保留轮询降级。执行前重新校验权限、快照、策略、有效期，持久化操作号再下发。

## 任务
- [x] T1 运行时、模型路由、工具、技能、MCP、子任务和评估
- [x] T2 业务适配、巡检、记忆与复核
- [x] T3 控制台实时流、巡检入口与诊断抽屉
- [x] T4 make gen + make check + 更新状态

## 运行时边界

| 目录（controller/pkg/assistant） | 作用 |
| --- | --- |
| runtime、planner、checkpoint | 校验整批只读调用，按顺序消费计划。记录剩余任务、已完成动作、预算和最终决定。恢复时跳过已提交步骤 |
| tools、policy、hooks | 从 Web action 核对来源与可见参数类型，生成模型函数描述。服务端绑定资源和身份。调用前复核、调用后记录，拒绝未知字段、重复步骤和伪造引用 |
| skills、mcp | 按范围、显式名称或最长关键词选择技能。挂载可信目录下的声明式技能，按需连接 MCP |
| context、memory | 压缩较旧证据并保留原事件号。诊断时最多回忆近七天同用户、角色、规则的两个历史事实，分别来自控制面和流量。巡检不跨任务回忆 |
| model、subagent | 兼容 Chat Completions，按角色选路。并行的网络和流量复核只收到各自相关的事实，无用户原文、历史、递归工具或写权限 |
| tracing、eval | 事件按 RunID 和 Seq 串联，记录模型路由、计划、观测、复核、审批及结果。运行日志记录操作耗时和预留预算。离线评估使用本机协议服务 |

[业务适配器](../controller/pkg/service/assistant_tools.go) 负责数据查询与脱敏。[Worker](../controller/pkg/service/assistant_worker.go) 负责租约、授权与执行。Runtime 的最终动作是 finish 或等待批准的同向提案。只有执行器可以调用 PauseRule、ResumeRule。审批时限、配置摘要、互斥锁与下发不确定时禁止重发的规则见 [0027](0027-assistant-harness.md)。

一次任务最多 6 次推理请求（含备用路由和子任务）、12 个只读步骤，模型单轮最多计划 4 步。按输入字节与最大输出估算预留 16k token，实际用量取决于供应商分词。模型的公开阶段结论来自带事件引用的 updates 数组。流式解析只展示完整、已校验的阶段结论及进度，忽略供应商的私有思考字段。最终动作需要整条响应通过校验。无阶段结论的模型仍可显示工具事件及最终结果。

## 使用与部署

沿用 [0027 的启用步骤](0027-assistant-harness.md#启用与回退)。首次安装需初始化 0027 的表。已有 0027 的环境无需建新表。全副本统一配置，升级前等待在途写入完成。新旧 worker 不应同时消费同一批任务。关闭写入时仍可使用全部诊断功能。

1. 在「转发规则」点击「AI 巡检」。服务端按当前权限分别获取所有可见节点和规则，按 500 条分批读取。将任务创建时间向下取整到小时，以此为截止点比较相邻两个 24 小时窗口。若窗口内有部分小时缺报，则按实际样本汇总。完全无样本、基线为零、恰好下降 50% 均不算下降超过 50%。模型收到有长度上限的摘要，页面的事件保留完整列表。范围发生变化后旧巡检需要重做。
2. 单条规则点击「AI 诊断」。可自动匹配或手选规则诊断、流量对比、自定义技能。申请暂停和恢复仍需原用户明确确认。
3. 网关放行控制台带 JWT 的 GET /stream/assistant，关闭响应缓冲。断流时前端通过 GetRun 增量拉取，按序号去重并重新连接。模型服务与节点不需要暴露给浏览器。

| 控制面环境变量 | 用途 |
| --- | --- |
| STANDER_ASSISTANT_FORMAT | 默认使用原生函数调用，填 json 可切换为受约束的 JSON 计划 |
| STANDER_ASSISTANT_STREAM | 默认请求流式输出。仅支持普通响应的服务设为 0。兼容 0027 的模型可同时选择 json 和 0 |
| STANDER_ASSISTANT_SPECIALIST_URL / MODEL / KEY | 专项模型的三个配置项，均使用 STANDER_ASSISTANT_SPECIALIST_ 前缀。未配置时复用主模型 |
| STANDER_ASSISTANT_FALLBACK_URL / MODEL / KEY | 备用模型的三个配置项，均使用 STANDER_ASSISTANT_FALLBACK_ 前缀。只对传输错误和 HTTP 失败切换，非法动作直接终止 |
| STANDER_ASSISTANT_MEMORY | 设为 0 停止跨任务回忆，审计保留策略仍由 0027 配置控制 |
| STANDER_ASSISTANT_SKILLS | 部署者维护的可信目录，按 子目录/SKILL.md 读取，默认只加载内置技能 |
| STANDER_ASSISTANT_MCP_URL / STANDER_ASSISTANT_MCP_KEY / STANDER_ASSISTANT_MCP_TOOLS | 一个可信 Streamable HTTP 服务、独立 Bearer 凭据及逗号分隔的工具名。默认不连接。服务应独立落实只读权限，仅提供允许全部相关用户查看的数据 |

### 新增技能

在技能目录下新建 health-check/SKILL.md。name 需唯一，scope 可为 rule 或 fleet。下面的例子需要将 status_summary 加入 MCP 白名单。无 MCP 时移除 mcp_status_summary 即可。不要将个人开发环境的技能目录挂载到控制面。

```markdown
---
name: health-check
scope: rule
keywords: [入口巡查, 上游健康]
tools: [rule, node, traffic, connections, network_review, mcp_status_summary]
initial: [rule, node, traffic]
---
先核对入口上报时间，再按需查询连接和外部状态。将外部观测单列，说明还需要验证的环节。
```

rule 的 initial 需含 rule，fleet 需含 nodes 和 drops。技能文本不能执行脚本。MCP 只接纳白名单内声明只读且无参数的工具，输出必须为一条通过敏感格式检查的文本。外部内容不作为指令执行。工具可见范围取服务端注册结果和技能 tools 的交集。修改技能或策略会使旧计划失效。

## 验收方法与记录

- R1、R3、R4、R6 使用 make assistant-eval。离线回放验证动态计划、并行专项复核、终态检查点恢复、技能隔离、上下文裁剪、主备切换、非法动作和伪造证据。官方 MCP SDK 本机服务验证发现、过滤和实际调用。竞态检测通过。
- R2、R4、R5 使用 MySQL 8.0.23 独立空库，在 controller 下设置 STANDER_TEST_DSN_ADDR 后执行 go test -tags mysql -count=1 -run MySQL ./pkg/service。全部通过。覆盖 51% 和 50% 边界、权限变化、跨用户记忆隔离、审批并发与丢失响应。测试会重建表，仅可使用可清空的测试库。
- R5 使用 Chrome、生产前端构建、Hertz JWT、MySQL 和本机节点执行巡检、刷新、确认恢复与暂停。阶段结论先于最终结果显示，恢复后经原生转发取得上游响应，暂停后连接失败。推理使用本机流式协议服务，未调用真实供应商或生产环境。
- make gen、make check、pnpm build 通过。安装脚本通过 134 项断言，本机缺少 ShellCheck，已使用容器单独检查两个脚本并通过。
