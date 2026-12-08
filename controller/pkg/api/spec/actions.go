package spec

import (
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// Actions 是全部接口清单。按 Group 分段，同一 Group 内先列控制面、再列 agent。
//
// 兼容性约束：From == Agent / Controller 的 action 是控制面与已部署 agent（最低 release v1.1.0）
// 之间的线上协议，不要修改它们的名字、字段名与语义；需要新能力时新增 action。
var Actions = []Action{
	// ---- node ----
	{Group: "node", Name: "ListNodes", From: Web, Req: req.ListNodeReq{}, Resp: resp.ListNodeResp{},
		View: Page("Nodes", "TotalCount"),
		Doc:  "分页查询当前用户可见的节点；Scene=AddChainScene 时只返回自己创建的节点，PageNo=-1 返回全部。"},
	{Group: "node", Name: "AddNode", From: Web, Req: req.AddNodeReq{}, Resp: resp.AddNodeResp{},
		View: Field("Key"),
		Doc:  "新建节点，返回 agent 注册用的节点 key；超级管理员按角色授权，其余用户按本人授权。"},
	{Group: "node", Name: "EditNode", From: Web, Req: req.EditNodeReq{}, Resp: resp.EditNodeResp{},
		View: Empty(),
		Doc:  "修改节点名称与流量倍率（需要节点权限）。"},
	{Group: "node", Name: "DeleteNode", From: Web, Req: req.DelNodeReq{}, Resp: resp.DelNodeResp{},
		View: Field("ID"),
		Doc:  "删除节点及其授权关系与可选出口配置（作为入口和作为出口，需要节点权限）。"},
	{Group: "node", Name: "ListNodeChainRelationShips", From: Web, Req: req.ListNodeChainRelationShipsReq{}, Resp: resp.ListNodeChainRelationShipsResp{},
		View: Field("Chains"),
		Doc:  "列出某个入口节点可用的中转链；IEPL 节点返回空；节点配置了可选出口（SetNodeExits）时只返回落在这些出口上的中转链。"},
	{Group: "node", Name: "ListNodeExits", From: Web, Req: req.EmptyReq{}, Resp: resp.ListNodeExitsResp{},
		View: Field("Nodes"),
		Doc:  "列出已配置可选出口的节点及其可选出口节点 ID（仅超级管理员）；未列出的节点不限制，可选全部出口。已删除的节点 / 出口不返回。"},
	{Group: "node", Name: "SetNodeExits", From: Web, Req: req.SetNodeExitsReq{}, Resp: resp.EmptyResp{},
		View: Empty(),
		Doc:  "设置节点上的规则可以使用哪些出口节点的中转链（仅超级管理员）：ExitNodeIds 整体替换，为空表示不限制；出口须为其它出口节点（nodeType=outbound）。只影响之后的新建规则 / 改中转链，已有规则不变。"},
	{Group: "node", Name: "GetNodePermissions", From: Web, Req: req.EmptyReq{}, Resp: []int64{},
		Doc: "返回当前用户有权限的节点 ID 列表。"},
	{Group: "node", Name: "RegisterNode", From: Agent, Req: req.RegisterNodeReq{}, Resp: resp.RegisterNodeResp{},
		Doc: "agent 启动时注册：按 X-Key 找到节点，回写节点地址，返回该节点上应运行的中转链与规则，以及 relay+tls 隧道证书 RelayTLS（控制面有证书时总是返回；请求里的 WantRelayTLS 不再判断，agent 继续置 true 以兼容旧控制面）；agent 还会带 AgentVersion（可选，v1.1.0 不带），记到节点的 agentVersion。"},

	// ---- chain ----
	{Group: "chain", Name: "ListChains", From: Web, Req: req.ListChainReq{}, Resp: resp.ListChainResp{},
		View: Page("Chains", "TotalCount"),
		Doc:  "分页查询当前用户可见的中转链。"},
	{Group: "chain", Name: "AddChain", From: Web, Req: req.AddChainReq{}, Resp: resp.AddChainResp{},
		Doc: "在节点上新建中转链（同节点同端口首次创建时通知 agent 监听）。"},
	{Group: "chain", Name: "EditChain", From: Web, Req: req.EditChainReq{}, Resp: resp.EditChainResp{},
		View: Empty(),
		Doc:  "修改中转链名称（需要中转链权限）。"},
	{Group: "chain", Name: "DeleteChain", From: Web, Req: req.DelChainReq{}, Resp: resp.DelChainResp{},
		Doc: "删除中转链；该端口上没有其它中转链时通知 agent 关闭端口。"},
	{Group: "chain", Name: "GetChainPermissions", From: Web, Req: req.EmptyReq{}, Resp: []int64{},
		Doc: "返回当前用户有权限的中转链 ID 列表。"},
	{Group: "chain", Name: "AddChain", From: Controller, Req: req.AddChainReq{}, Resp: resp.AddChainResp{},
		Doc: "agent：在 Port 上启动中转监听（ChainType 默认 TCP）。"},
	{Group: "chain", Name: "DeleteChain", From: Controller, Req: req.DelChainReq{}, Resp: resp.DelChainResp{},
		Doc: "agent：关闭 Port 上的中转监听。"},

	// ---- chain-group ----
	{Group: "chain-group", Name: "ListChainGroups", From: Web, Req: req.ListChainGroupReq{}, Resp: resp.ListChainGroupsResp{},
		View: Page("ChainGroups", ""),
		Doc:  "列出中转链组（仅超级管理员可见）。"},
	{Group: "chain-group", Name: "AddChainGroup", From: Web, Req: req.AddChainGroupReq{}, Resp: resp.AddChainGroupResp{},
		Doc: "用若干中转链创建一个中转链组。"},
	{Group: "chain-group", Name: "DeleteChainGroup", From: Web, Req: req.DelChainGroupReq{}, Resp: resp.EmptyResp{},
		Doc: "删除中转链组。"},

	// ---- rule ----
	{Group: "rule", Name: "ListRules", From: Web, Req: req.ListRuleReq{}, Resp: resp.ListRuleResp{},
		View: Page("Rules", "TotalCount"),
		Doc:  "分页查询转发规则；非超级管理员只能看到自己的规则。可按 RuleName / RemoteAddr（包含匹配）、NodeId（入口节点）、ChainId（隧道，-1 为只看直连）、ListenPort、UserId（仅超级管理员生效）、Status（running 运行中 / paused 已暂停）组合筛选，零值不筛。OrderBy 为 range_traffic 时按 [From, To) 时间段内的计费流量排序（时间段规则同 stats/GetTrafficSeries，都为 0 时为最近 24 小时）。"},
	{Group: "rule", Name: "AddRule", From: Web, Req: req.AddRuleReq{}, Resp: resp.AddRuleResp{},
		Doc: "新建转发规则：先下发到入口节点 agent，成功后落库；中转链所在出口不在入口的可选出口内（SetNodeExits）时拒绝；端口已被同节点其他规则（含已暂停的）占用时拒绝。"},
	{Group: "rule", Name: "ModifyRule", From: Web, Req: req.ModifyRuleReq{}, Resp: resp.ModifyRuleResp{},
		Doc: "修改转发规则；端口 / 目标 / 中转链变化时重新下发到 agent（已暂停的规则只改记录，启动时按新配置生效）；改中转链时，新中转链所在出口须在入口的可选出口内（SetNodeExits）；新端口已被同节点其他规则（含已暂停的）占用时拒绝。非超级管理员只能修改自己的规则。"},
	{Group: "rule", Name: "DeleteRule", From: Web, Req: req.DelRuleReq{}, Resp: resp.DelRuleResp{},
		Doc: "删除转发规则；agent 不可达（connection refused）时仍删除记录；已暂停的规则只删记录、不下发 agent。"},
	{Group: "rule", Name: "TestRule", From: Web, Req: req.TestRuleReq{}, Resp: resp.TestRuleResp{},
		Doc: "测试规则连通性：入口 → 中转链、出口 → 目标地址的 TCP 延迟（毫秒）。"},
	{Group: "rule", Name: "PauseRule", From: Web, Req: req.PauseRuleReq{}, Resp: resp.EmptyResp{}, View: Empty(),
		Doc: "暂停转发规则（spec 0021）：下发 agent 关闭监听端口后标记为已暂停，记录与流量统计保留，agent 重新注册时不再下发；agent 不可达（connection refused）或其上已没有该服务时同样标记。已暂停时直接成功。非超级管理员只能操作自己的规则。"},
	{Group: "rule", Name: "ResumeRule", From: Web, Req: req.ResumeRuleReq{}, Resp: resp.EmptyResp{}, View: Empty(),
		Doc: "启动已暂停的转发规则（spec 0021）：按当前配置下发 agent AddRule，成功后清除暂停标记；下发失败（端口被占用、agent 不可达等）时保持暂停并返回错误。未暂停时直接成功。非超级管理员只能操作自己的规则。"},
	{Group: "rule", Name: "ModifyRules", From: Internal, Req: req.ModifyRulesReq{}, Resp: resp.EmptyResp{},
		Doc: "批量把规则的目标 IP 改为 RemoteIp（运维用，不校验归属）。"},
	{Group: "rule", Name: "AddRule", From: Controller, Req: req.AddRuleReq{}, Resp: resp.AddRuleResp{},
		Doc: "agent：在 ListenPort 上启动转发，经 ChainAddr（可空）到 RemoteAddr。"},
	{Group: "rule", Name: "ModifyRule", From: Controller, Req: req.ModifyRuleReq{}, Resp: resp.ModifyRuleResp{},
		Doc: "agent：关闭 OldListenPort 后按新参数重新启动转发。"},
	{Group: "rule", Name: "DeleteRule", From: Controller, Req: req.DelRuleReq{}, Resp: resp.DelRuleResp{},
		Doc: "agent：关闭 Port 上的转发。"},
	{Group: "rule", Name: "TestRule", From: Controller, Req: req.TestRuleReq{}, Resp: resp.TestRuleResp{},
		Doc: "agent：对 Destination 做一次 TCP ping，返回 ping（毫秒）。"},

	// ---- user ----
	{Group: "user", Name: "GetUserPlanInfo", From: Web, Req: req.GetUserPlanInfoReq{}, Resp: resp.GetUserPlanInfoResp{},
		Doc: "用户套餐信息（状态、本期已用、到期 / 重置时间）与最近 30 天每日流量。普通用户只能查自己。"},
	{Group: "user", Name: "ListUsers", From: Web, Req: req.ListUsersReq{}, Resp: resp.ListUsersResp{},
		View: Page("Users", "TotalCount"),
		Doc:  "分页查询用户及套餐状态、本期已用流量（仅超级管理员）。"},
	{Group: "user", Name: "EditUser", From: Web, Req: req.EditUserReq{}, Resp: resp.EmptyResp{},
		View: Empty(),
		Doc:  "修改用户套餐：到期时间 / 永不过期、更换或解绑套餐、从现在开始新的流量周期（仅超级管理员）。"},

	// ---- plan ----
	{Group: "plan", Name: "ListPlans", From: Web, Req: req.ListPlansReq{}, Resp: resp.ListPlansResp{},
		Doc: "列出全部流量套餐。"},
	{Group: "plan", Name: "AddPlan", From: Web, Req: req.AddPlanReq{}, Resp: resp.AddPlanResp{},
		View: Field("ID"),
		Doc:  "新建流量套餐：名称 1–64 字符且不重名、每周期流量（字节）> 0、周期 0 月 / 1 季 / 2 半年 / 3 年（仅超级管理员）。"},
	{Group: "plan", Name: "EditPlan", From: Web, Req: req.EditPlanReq{}, Resp: resp.EmptyResp{},
		View: Empty(),
		Doc:  "修改套餐名称 / 每周期流量 / 周期，校验同 AddPlan（仅超级管理员）。绑定该套餐的用户：名称与流量立即生效，周期从下一次重置起生效。"},
	{Group: "plan", Name: "DeletePlan", From: Web, Req: req.DeletePlanReq{}, Resp: resp.EmptyResp{},
		View: Empty(),
		Doc:  "删除套餐（软删除，仅超级管理员）；仍有用户绑定时拒绝。"},
	{Group: "plan", Name: "AssociatePlan", From: Internal, Req: req.AssociatePlanReq{}, Resp: resp.EmptyResp{},
		Doc: "新建用户时绑定套餐：PlanId 为 0 时不绑定；否则到期时间与流量重置时间设为一个周期之后、已用清零（控制台在进程内调用）。"},

	// ---- data ----
	{Group: "data", Name: "ReportNetworkTraffic", From: Agent, Req: req.ReportNetworkTrafficReq{}, Resp: resp.ReportNetworkTrafficResp{},
		Doc: "agent 上报某个监听端口的流量（字节），按入口与中转节点倍率计入规则与用户每日流量。旧版 agent 使用；新版 agent 用 ReportStats，控制面不支持时退回本接口。"},
	{Group: "data", Name: "ReportStats", From: Agent, Req: req.ReportStatsReq{}, Resp: resp.EmptyResp{},
		Doc: "agent 每个周期批量上报本节点各规则端口的流量（分 TCP / UDP 上下行）、连接与建连统计和节点运行指标；按 BatchID 去重。"},

	// ---- stats ----
	{Group: "stats", Name: "GetTrafficSeries", From: Web, Req: req.GetTrafficSeriesReq{}, Resp: resp.GetTrafficSeriesResp{},
		View: Field("Points"),
		Doc:  "逐小时的上下行 / 计费流量与连接统计，缺失的小时补 0：默认最近 N 小时（默认 24，最多 744）；传 From（Unix 秒）时为 [From, To) 时间段（按整点取整，To 默认 / 最晚到当前小时，最长 90 天）。可按规则或入口节点过滤，普通用户只含本人规则。"},
	{Group: "stats", Name: "ListRuleStats", From: Web, Req: req.ListRuleStatsReq{}, Resp: resp.ListRuleStatsResp{},
		View: Field("Rules"),
		Doc:  "可见规则在最近 N 小时（默认 24）或 [From, To) 时间段内的流量 / 连接汇总，以及活跃连接、UDP 会话与实时速率；可按入口节点过滤。"},
	{Group: "stats", Name: "ListNodeStatus", From: Web, Req: req.EmptyReq{}, Resp: resp.ListNodeStatusResp{},
		View: Field("Nodes"),
		Doc:  "可见节点的在线状态（最近一次完整上报在 180 秒内为 online）与 CPU / 负载 / 内存 / 网卡速率 / 连接数。"},
	{Group: "stats", Name: "ListNodeTraffic", From: Web, Req: req.ListNodeTrafficReq{}, Resp: resp.ListNodeTrafficResp{},
		View: Field("Nodes"),
		Doc:  "可见节点最近 N 小时（默认 24）的转发流量：作为入口 + 作为出口（隧道所在节点），原始字节不乘倍率；普通用户只含本人规则。"},
	{Group: "stats", Name: "GetNodeTraffic", From: Web, Req: req.GetNodeTrafficReq{}, Resp: resp.GetNodeTrafficResp{},
		Doc: "某个可见节点最近 N 小时（默认 24）的逐小时流量（入口 + 出口合计，缺失补 0）与按规则的拆分；普通用户只含本人规则，节点不可见时无权限。"},

	// ---- system ----
	{Group: "system", Name: "GetVersion", From: Web, Req: req.EmptyReq{}, Resp: resp.GetVersionResp{},
		Doc: "返回控制面构建版本（release 为 tag，镜像为 sha-xxx，本地构建为 dev）。"},
}
