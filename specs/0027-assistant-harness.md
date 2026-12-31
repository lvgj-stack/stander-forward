# 0027 控制台运维 Agent 与执行框架

- 状态：已完成
- 后续版本见 [0028](0028-agent-runtime.md)，模型格式、技能、记忆及巡检以新版本为准。
- 涉及模块：controller / web
- 实施范围：单规则诊断、暂停与恢复。为防止模型误判操作意图，用户显式选择目标动作（pause / resume），服务端只接受同方向提案。诊断先采集三项固定证据，模型可追加查询小时流量。每一轮单独提交检查点，版本即事件序号。

## 背景与目标

在 [规则页](../web/src/views/Rules.vue) 选中一条规则后，用户可以问「为什么没流量？如果是暂停了，帮我恢复」。助手查询当前用户可见的数据，给出带时间和来源的判断。只有用户明确要求变更时才生成具体方案，用户逐次确认后执行，最后报告能验证到哪一步。

保留现有节点 agent 的转发职责。模型运行在控制面配置的推理服务，节点无需模型、凭据或新协议。第一版支持单规则诊断、暂停与恢复。批量操作、删除、DNS、Nginx 写入及无人值守修复暂不开放。

## Harness 选型

| 参考实现 | 采用的机制 | 在本仓库中的取舍 |
| --- | --- | --- |
| [OpenAI Agents SDK](https://github.com/openai/openai-agents-python/blob/main/docs/human_in_the_loop.md) | 敏感工具中断，保存状态，人工决定后继续 | 保存结构化提案，确认后由 Go 直接执行，模型没有批准工具 |
| [LangGraph](https://github.com/langchain-ai/langgraph/blob/main/libs/langgraph/README.md) | 持久化执行、人工介入和流式事件 | 用现有 MySQL 做检查点，按事件序号续读，避免引入独立 Python 调度服务 |
| [Claude Agent SDK](https://github.com/anthropics/claude-agent-sdk-python/blob/main/README.md) | 自定义工具、调用钩子和轮次上限 | 在 Go 工具入口统一做授权、限额和输出过滤，禁用通用命令执行 |

采用单个推理循环。诊断、变更规划是不同任务模板，授权、执行、复核由确定性代码完成。三者共享同一条规则的证据，拆成多个模型会增加上下文复制和授权传递成本。后续扩展按任务注册工具集、证据要求、风险级别和回放用例。

## 设计

```text
Rules.vue → 助手抽屉 → console JWT → service/assistant.go → MySQL 任务与事件
                                           ↑                  ↕
                                    任务专用适配器 ← service.diagnose → Model
                                           ↓
                           既有 service 权限与业务逻辑 → 现有节点 agent
```

- controller/pkg/assistant 定义任务、模型适配器、动作校验和预算。service 实现状态机、存储和工具。仅控制面启动 worker。模型按 JSON 返回 hour、pause、resume 或 finish，未知字段和无效证据引用均拒绝。
- 每次运行固定用户、当前角色、规则、任务类型和策略版本。默认只读。资源 ID 由服务端绑定。模型只接收问题、模式、脱敏观测与预算，不跨任务复用记忆。
- 每用户最多 2 个并发任务，每任务最多 6 轮、4 条观测、累计预留 16k token（按输入字节和最大输出估算），主动运行 90 秒。调用前预留预算，失败也计数。重复补查相同小时桶时停止。模型不可用时展示已取得的事实，禁止生成变更。
- 输出为事实、推断、未知项和下一步。事实由服务端按证据模板生成，模型只能引用当前运行的有效事件号。界面把推断单列，拒绝任意 HTML 和模型生成的操作按钮。

### 工具与权限

| 工具 | 既有能力 | 返回或限制 |
| --- | --- | --- |
| rule_snapshot | rule/ListRules 精确筛选 | 匿名规则代号、暂停状态、直连或隧道，空结果统一不可用 |
| node_health | stats/ListNodeStatus | 只取该入口且当前用户可见的节点，按现有 180 秒口径显示上报新鲜度 |
| traffic | stats/ListRuleStats | 仅该规则，固定最近一小时或一天，区分无记录和零流量 |
| propose | rule/PauseRule 或 ResumeRule | 只生成前后状态、影响范围和验证条件，目标已满足则跳过 |

[控制台](../controller/pkg/console/stander.go) 的 From=Web 只定义路由可见性。工具单独白名单，构建时校验引用的 action 存在且来自 Web。禁止模型提交 group、URL、身份请求头、SQL、脚本或任意 RPC。严格拒绝未知字段。节点名称、备注和错误文本视为不可信数据，默认只传枚举和数字。JWT、节点 key、地址、域名、原始请求和推理过程均不进入模型或事件日志。用户输入先做敏感内容检测，命中则拒绝并提示删减。

同步入口用 callerOf(c)。后台从任务读取 UID 和角色，重新查询账号有效性与角色归属，构造独立的调用上下文，复用 service 的对象级鉴权。不得保存 Hertz 请求指针或长期 JWT。每次读取、批准、执行和展示历史都复核权限及角色，撤权后隐藏结果并停止后续调用。超级管理员也不能代批他人的任务。

### 状态、审批与故障恢复

1. 创建任务后进入 queued。worker 通过版本号条件更新取得 running 租约。每轮以事务写入事件、预算和下一检查点。过期租约可从最后一次已提交观察继续，旧 worker 的版本写入失败即退出。
2. 诊断完成进入 done。提案进入 waiting，释放租约。抽屉显示规则 ID、所属用户、端口、当前与目标状态、可能中断连接或重新暴露端口的风险，提供确认、拒绝和取消。批准仅接受原用户当前角色的显式按钮请求，绑定任务、版本、规范化参数、配置摘要和 5 分钟有效期。聊天文本不能批准。
3. 确认以条件更新进入 approved，重复提交返回当前状态。worker 在与普通编辑、删除、暂停、恢复共用的规则互斥区内重新鉴权并核对快照。多副本用同一 MySQL 主库专用连接上的规则级命名锁，超时放弃，连接丢失按结果未知处理。配置、权限或策略变化时废弃提案，需重新诊断。批准过期即失效。
4. 唯一操作号和 executing 状态先提交，再调用一次既有业务逻辑。执行后进入 verifying，重新读取规则与节点观测。执行中断、超时或远端成功但落库失败时只允许读回，不能自动重发。无法判定则进入 uncertain，展示人工核查步骤。跨库与节点调用无法保证原子性。需要反向操作时重新提案审批。
5. 拒绝、过期、取消、失败分别终止为 rejected、expired、cancelled、failed。取消与执行以条件更新竞争，进入 executing 后不能承诺撤销，继续复核。关闭写开关阻止新执行并使待批提案失效，保留在途复核与审计。

**例子**　规则 42 的快照显示已暂停，入口 35 秒前上报，最近一小时无流量。助手说明暂停足以解释当前无法接入，无法确定过去整小时的原因。用户确认恢复后，[resumeRule](../controller/pkg/service/rule.go) 成功且读回未暂停，显示「节点已接受下发，控制面已恢复，端到端连通性待验证」。若端口被占用，显示仍暂停并提示核查端口占用。暂停时 connection refused 也可能落库成功，此时只显示「已记录暂停，监听状态未知」。不通过模型探测任意地址。

## 接口变更

在 controller/pkg/api/spec/actions.go 增加以下条目，service/handlers.go 注册同名实现。控制台使用 POST /api/stander/assistant?Action=…，沿用 HTTP 200 和 code/message/data，View 原样。现有 Web 调用、v1.1.0 起节点协议和 agentlink 消息均保持兼容。

```go
{Group: "assistant", Name: "StartRun", From: Web, Req: req.StartRunReq{}, Resp: resp.RunResp{}, Doc: "提交单规则运维任务"},
{Group: "assistant", Name: "GetRun", From: Web, Req: req.GetRunReq{}, Resp: resp.RunResp{}, Doc: "读取任务及增量事件"},
{Group: "assistant", Name: "DecideRun", From: Web, Req: req.DecideRunReq{}, Resp: resp.RunResp{}, Doc: "确认或拒绝指定版本的提案"},
{Group: "assistant", Name: "CancelRun", From: Web, Req: req.CancelRunReq{}, Resp: resp.RunResp{}, Doc: "取消尚未执行的任务"},

// service/req
type StartRunReq struct {
    RequestID, Question, Mode string // 客户端 UUID，最多 1000 字，diagnose、pause 或 resume
    RuleID int64
}
type GetRunReq struct {
    RunID string
    After int64
}
type DecideRunReq struct {
    RunID, ProposalID, Decision string // approve 或 reject
    Version int64
}
type CancelRunReq struct { RunID string }

// service/resp
type RunResp struct {
    RunID, State string
    RuleID int64
    Version int64
    Events []RunEvent
    Proposal *ChangeProposal
    HasMore bool
}
type RunEvent struct {
    Seq, AtUnix int64
    Kind, Text string
    Evidence []int64
}
type ChangeProposal struct {
    ProposalID, Action, Before, After, Impact string
    OwnerID, Port int32
    RuleID, ExpiresUnix int64
}
```

相同用户和 RequestID 重试返回同一任务，内容不同则拒绝。GetRun 每次按 Seq 升序返回 After 之后最多 50 条，前端按序号去重，有积压立即拉取，否则每 2 秒轮询，终态读完停止。路由记录 RunID 供刷新恢复。批准只传引用，执行参数从数据库读取。错误用既有非零 code 和脱敏 message，版本过期时重读卡片。应用层拒绝未经过控制台 JWT 的助手入口，防止内部调用直接代批。

## 数据变更

在 controller/scripts/db_init.sql 和存量库增量迁移中加入以下两表，使用 InnoDB，沿用项目数据库连接的本地时区，执行 make dal。先建表再启用只读任务，回退时停 worker 并保留审计数据。

```sql
CREATE TABLE assistant_run (
  id CHAR(36) PRIMARY KEY, uid BIGINT NOT NULL, role_code VARCHAR(64) NOT NULL,
  request_id CHAR(36) NOT NULL, request_digest CHAR(64) NOT NULL, rule_id BIGINT NOT NULL,
  state VARCHAR(24) NOT NULL, version BIGINT NOT NULL DEFAULT 1,
  checkpoint JSON NOT NULL, proposal JSON, expires_at DATETIME(6),
  operation_id CHAR(36) UNIQUE, lease_owner VARCHAR(128), lease_until DATETIME(6),
  created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL,
  UNIQUE KEY dedup (uid, request_id), KEY queue_scan (state, lease_until),
  KEY history (uid, created_at)
) ENGINE=InnoDB;

CREATE TABLE assistant_event (
  run_id CHAR(36) NOT NULL, seq BIGINT NOT NULL, kind VARCHAR(32) NOT NULL,
  actor VARCHAR(96) NOT NULL, payload JSON NOT NULL, created_at DATETIME(6) NOT NULL,
  PRIMARY KEY (run_id, seq), KEY retention (created_at)
) ENGINE=InnoDB;
```

checkpoint 保存脱敏问题、模式、版本、预算、摘要和最后事件号。proposal 保存规范化计划，配置摘要存入 checkpoint，审批记录存入事件表。事件追加记录发起、工具结果、策略拒绝、审批人、操作号、执行与复核结果。终态 7 天后清空问题和摘要，90 天后按任务清理事件及主记录，期限可配置。指标只按工具和状态聚合，跟踪耗时、消耗、拒绝率与 uncertain 数量，出现重复写入立即关闭写功能。

## 需求与验收标准

| # | 当发生以下情况时，系统应满足的行为 | 拟验证方式 |
| --- | --- | --- |
| R1 | 用户问规则为何无流量时，返回带时间和来源的诊断，缺少证据时明确未知，诊断模式零写入 | TestMySQLAssistant/DiagnosisReplay 和 ZeroAndOffline 回放暂停、离线、无样本和零值 |
| R2 | 用户越权、切换角色、规则备注诱导调用或模型输出非法工具时，阻止访问和泄密 | TestToolBoundary，检查模型输入、事件及写调用计数 |
| R3 | 用户拒绝、取消、超时或配置已变时，旧提案无法执行，重复批准最多下发一次 | TestMySQLAssistant/ApprovalRace，MySQL 两个 worker 并发批准并交错普通编辑 |
| R4 | 下发后进程退出时，重启只复核，无法确定时明确提示，暂停落库不推断端口已关闭 | TestMySQLAssistant/DispatchRecovery 和 LostAcknowledgement，模拟节点收到请求后断连和落库失败 |
| R5 | 用户刷新页面时恢复时间线，模型超预算时终止，模型离线时保留可验证事实 | TestRunBudget 和浏览器断网重连 |
| R6 | 用户批准有效提案时，仅指定规则变化，审批、执行、复核三者可追溯 | 测试库建两条规则，真实测试节点暂停再恢复其中一条，核对另一条、监听状态和事件序号 |

## 任务

- [x] T1 建表、迁移、任务状态机与租约，验证 R3、R4 的并发与重启路径。
- [x] T2 实现只读工具、模型适配器、证据模板与离线回放，验证 R1、R2、R5。
- [x] T3 注册接口，规则页增加诊断抽屉和事件续读，先在测试环境只读试用，验证 R1、R5。
- [x] T4 接入共享互斥、审批卡片、执行与复核，故障注入覆盖 R2–R4，测试节点验证 R6 后按用户灰度开放写入。
- [x] 收尾：make gen + make check 全绿，更新本文状态与 specs/README.md 索引。

## 启用与回退

1. 新库使用 db_init.sql。存量库先执行 [0027_assistant.sql](../controller/scripts/0027_assistant.sql)，可重复执行。所有控制面副本使用同一 MySQL 主库、时区、策略与模型配置。规则写操作依赖 GET_LOCK 和 RELEASE_ALL_LOCKS，需要可保持会话的数据库连接。
2. 仅在控制面设置下表中的环境变量并重启。节点无需升级。先保留只读，使用测试规则验证，再按 UID 开放变更。控制台 /user/detail 可选字段 assistant 为 diagnose 或 propose，关闭时省略。登录后进入「转发规则 → AI 诊断」。
3. 回退写入时清空全部副本的写入名单并重启，保留只读 worker 复核在途任务。检查 uncertain 事件和实际端口状态后再关闭助手。关闭期间不执行定期清理。无需删除表。

| 环境变量 | 配置 |
| --- | --- |
| STANDER_ASSISTANT | 设为 1 启用，默认关闭 |
| STANDER_ASSISTANT_URL | 完整 Chat Completions 地址，要求 HTTPS，本机回环允许 HTTP。模型需支持 JSON 对象输出和 max_tokens |
| STANDER_ASSISTANT_MODEL | 模型名称 |
| STANDER_ASSISTANT_KEY | 由密钥管理系统注入的 Bearer 凭据，本机无鉴权服务可留空 |
| STANDER_ASSISTANT_WRITERS | 逗号分隔的数字用户 ID，无空格。留空只读，星号允许全员在既有权限内申请变更 |
| STANDER_ASSISTANT_QUESTION_DAYS / STANDER_ASSISTANT_AUDIT_DAYS | 默认 7 / 90，允许 1 至 3650，按小时清理终态任务 |

只向获准的模型服务发送问题与脱敏观测。文本过滤只能识别常见敏感格式，使用者仍应避免输入敏感信息。提案由发起人逐次确认，不提供双人审批。任务 URL 含任务 ID，重新打开同一链接可查看时间线，仍需通过登录和权限检查。

## 验收记录

- R1、R2、R5 通过。TestToolBoundary、TestAssistantToolBoundary、TestRunBudget 和 MySQL 助手用例覆盖非法动作、伪造引用、内部调用、跨用户、撤权、离线节点、无样本与零流量。模型不可用时保留证据，无写操作。
- R3、R4 通过。拒绝、取消、过期、关闭写入和普通编辑后旧提案不能执行。并发批准和两个 worker 只触发一次下发。模拟执行中断、节点已开启监听但断开响应后均进入 uncertain，未自动重发。清理测试验证了问题和审计的两阶段删除。
- R5、R6 通过。本机 Chrome 使用独立会话访问 Vite、Hertz 控制台、MySQL 和节点路由。恢复及暂停分别经历断网、重新读取和刷新后确认。恢复后通过监听端口取得上游 HTTP 响应，暂停后连接失败。集成测试核对另一条规则保持暂停。测试使用本机模拟 Chat Completions 服务，未调用外部商用模型，未改动生产。
- make dal、make gen、make check、前端 pnpm build 均通过。安装脚本 134 项断言通过，另用容器运行 ShellCheck 通过。
- 在 controller 下使用独立可清空的 stander 测试库，设置 STANDER_TEST_DSN_ADDR 后执行 go test -tags mysql -count=1 -run MySQL ./pkg/service。MySQL 8.0.23 全套通过。8.0.46 上 TestMySQLAssistant 全部通过，既有 TestMySQLExitNodeMigration 的 INSTANT_COLS 断言失败。未修改该迁移或测试。
