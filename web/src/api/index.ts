import { http, instance } from './http'
import type {
  AssistantRun, AdminUser, Chain, ChainGroup, ChainGroupMember, NodeRuleTraffic, NodeStatus, NodeTraffic, PageData, PlanInfo, Role, Rule, RuleStats,
  StanderNode, StanderUser, TestRuleResult, TrafficPlan, TrafficPoint, UserDetail, NodeType, NodeExits, Grant,
  Domain, DomainMode, DNSLookup, DNSRecord, DNSRecordInput, EdgeSummary, NginxChange, NginxSnapshot, PresetInfo,
  RuleDomain, RuleDomainInput, RuleDomainPlan, LoginProof,
} from './types'

export const authApi = {
  /** 登录页用哪种人机验证：turnstileSiteKey 为空表示图片验证码（spec 0032） */
  options: () => http.get<{ turnstileSiteKey: string }>('/auth/options'),
  /** 获取验证码：图片转为 blob URL，验证码 id 来自响应头 X-Captcha-Id（无需 cookie） */
  captcha: async () => {
    const res = await instance.get<Blob>('/auth/captcha', { params: { _t: Date.now() }, responseType: 'blob' })
    return { id: String(res.headers['x-captcha-id'] || ''), url: URL.createObjectURL(res.data) }
  },
  login: (body: { username: string; password: string } & LoginProof) =>
    http.post<{ accessToken: string }>('/auth/login', body),
  logout: () => http.post<boolean>('/auth/logout'),
  switchRole: (code: string) => http.post<{ accessToken: string }>(`/auth/current-role/switch/${code}`),
}

export const userApi = {
  detail: () => http.get<UserDetail>('/user/detail'),
  list: (params: { pageNo: number; pageSize: number; username?: string; enable?: string }) =>
    http.get<PageData<AdminUser>>('/user', params),
  add: (body: { username: string; password: string; enable: boolean; roleIds: number[]; planId?: number }) =>
    http.post<string>('/user', body),
  update: (id: number, body: Record<string, unknown>) => http.patch(`/user/${id}`, { id, ...body }),
  resetPassword: (id: number, password: string) => http.patch(`/user/password/reset/${id}`, { id, password }),
  changePassword: (id: number, oldPassword: string, newPassword: string) =>
    http.patch(`/user/${id}`, { id, oldPassword, newPassword }),
  updateProfile: (id: number, body: { nickName?: string; email?: string; address?: string; gender?: number; avatar?: string }) =>
    http.patch(`/user/profile/${id}`, { id, ...body }),
  remove: (id: number) => http.delete(`/user/${id}`),
}

export const systemApi = {
  /** 控制面构建版本（spec 0008） */
  version: () => http.action<{ Version: string }>('system', 'GetVersion'),
}

export const roleApi = {
  all: () => http.get<Role[]>('/role'),
}

export const nodeApi = {
  list: (body: { PageNo?: number; PageSize?: number; NodeName?: string; nodeType?: NodeType | ''; Scene?: string } = {}) =>
    http.action<PageData<StanderNode>>('node', 'ListNodes', body),
  add: (body: { NodeName: string; NodeType: NodeType; Rate: number; DefaultIPv6?: boolean }) =>
    http.action<string>('node', 'AddNode', body),
  edit: (body: { ID: number; NodeName?: string; Rate?: number }) => http.action('node', 'EditNode', body),
  remove: (ID: number) => http.action('node', 'DeleteNode', { ID }),
  chains: (NodeId: number) => http.action<Chain[] | null>('node', 'ListNodeChainRelationShips', { NodeId }),
  /** 入口可选出口（spec 0020，仅超级管理员）：只返回已配置的节点 */
  exits: () => http.action<NodeExits[] | null>('node', 'ListNodeExits'),
  /** 整体替换节点的可选出口；ExitNodeIds 为空表示不限制 */
  setExits: (NodeId: number, ExitNodeIds: number[]) => http.action('node', 'SetNodeExits', { NodeId, ExitNodeIds }),
  /** 节点授权给哪些角色（spec 0022，仅超级管理员）：只返回有角色授权的节点 */
  grants: () => http.action<Grant[] | null>('node', 'ListNodeGrants'),
  /** 整体替换节点的角色授权；RoleCodes 为空表示清除 */
  setGrants: (ID: number, RoleCodes: string[]) => http.action('node', 'SetNodeGrants', { ID, RoleCodes }),
}

export const domainApi = {
  bindings: () => http.action<{ Bindings: RuleDomain[]; EdgeIP: string; Domains: string[] | null; Edges?: EdgeSummary[] | null; Presets?: PresetInfo[] | null }>('domain', 'ListRuleDomains'),
  preview: (body: RuleDomainInput) => http.action<RuleDomainPlan>('domain', 'PreviewRuleDomain', body, 60000),
  bind: (body: RuleDomainInput & { Revision: string }) => http.action<RuleDomain>('domain', 'BindRuleDomain', body, 90000),
  unbind: (ID: number) => http.action('domain', 'UnbindRuleDomain', { ID }, 60000),
  nginx: (EdgeId = '') => http.action<NginxSnapshot>('domain', 'ListNginxConfigs', EdgeId ? { EdgeId } : {}),
  checkNginx: (body: NginxChange) => http.action('domain', 'CheckNginxConfig', body),
  publishNginx: (body: NginxChange) => http.action<NginxSnapshot>('domain', 'PublishNginxConfig', body, 90000),
  list: () => http.action<{ Domains: Domain[]; CloudflareConfigured: boolean }>('domain', 'ListDomains'),
  add: (body: { Name: string; Remark: string; Mode: DomainMode }) => http.action<number>('domain', 'AddDomain', body),
  edit: (body: { ID: number; Remark: string; Mode: DomainMode }) => http.action('domain', 'EditDomain', body),
  remove: (ID: number) => http.action('domain', 'DeleteDomain', { ID }),
  resolve: (DomainId: number, Host: string) => http.action<DNSLookup>('domain', 'ResolveDomain', { DomainId, Host }),
  records: (body: { DomainId: number; Name: string; PageNo: number; PageSize: number }) =>
    http.action<PageData<DNSRecord>>('domain', 'ListDNSRecords', body),
  addRecord: (body: DNSRecordInput) => http.action('domain', 'AddDNSRecord', body),
  editRecord: (body: DNSRecordInput & { RecordId: string }) => http.action('domain', 'EditDNSRecord', body),
  removeRecord: (DomainId: number, RecordId: string) => http.action('domain', 'DeleteDNSRecord', { DomainId, RecordId }),
}

export const chainApi = {
  list: (body: { PageNo?: number; PageSize?: number; ChainName?: string; Protocol?: string } = {}) =>
    http.action<PageData<Chain>>('chain', 'ListChains', body),
  add: (body: { Name: string; Port: number; NodeId: number; ChainType: string; PreferIpv6: boolean }) =>
    http.action('chain', 'AddChain', body),
  edit: (body: { ID: number; ChainName: string }) => http.action('chain', 'EditChain', body),
  remove: (ID: number) => http.action('chain', 'DeleteChain', { ID }),
  /** 隧道授权给哪些角色（spec 0022，仅超级管理员）：只返回有角色授权的隧道 */
  grants: () => http.action<Grant[] | null>('chain', 'ListChainGrants'),
  /** 整体替换隧道的角色授权；RoleCodes 为空表示清除 */
  setGrants: (ID: number, RoleCodes: string[]) => http.action('chain', 'SetChainGrants', { ID, RoleCodes }),
}

export const chainGroupApi = {
  list: () => http.action<PageData<ChainGroup>>('chain-group', 'ListChainGroups', {}),
  add: (body: { Name: string; Chains: ChainGroupMember[] }) => http.action('chain-group', 'AddChainGroup', body),
  remove: (ChainGroupID: string) => http.action('chain-group', 'DeleteChainGroup', { ChainGroupID }),
}

/** ListRules 的 ChainId 特殊值：只看直连（不经隧道）的规则 */
export const RULE_DIRECT = -1
/** ListRules 的 OrderBy 特殊值：按 [From, To) 时间段内的计费流量排序（spec 0018） */
export const RULE_ORDER_RANGE_TRAFFIC = 'range_traffic'
/** ListRules 的 Status 筛选：运行中 / 已暂停（spec 0021） */
export type RuleStatus = 'running' | 'paused'

export const ruleApi = {
  /**
   * 筛选字段零值不筛；ChainId 为 RULE_DIRECT（-1）时只看直连；UserId 仅超级管理员生效（spec 0014）。
   * OrderBy 为 RULE_ORDER_RANGE_TRAFFIC 时按 [From, To)（Unix 秒，规则同 statsApi.series）的计费流量排序（spec 0018）
   */
  list: (
    body: {
      PageNo?: number
      PageSize?: number
      RuleId?: number
      RuleName?: string
      OrderBy?: string
      Asc?: boolean
      NodeId?: number
      ChainId?: number
      ListenPort?: number
      RemoteAddr?: string
      UserId?: number
      Status?: RuleStatus
      From?: number
      To?: number
    } = {},
  ) => http.action<PageData<Rule>>('rule', 'ListRules', body),
  add: (body: { RuleName: string; ListenPort: number; RemoteAddr: string; NodeId: number; ChainId?: number; ChainType?: string }) =>
    http.action<{ RuleId: number }>('rule', 'AddRule', body),
  modify: (body: { ID: number; RuleName?: string; ListenPort?: number; RemoteAddr?: string; ChainId?: number; ChainType?: string }) =>
    http.action('rule', 'ModifyRule', body),
  remove: (ID: number) => http.action('rule', 'DeleteRule', { ID }),
  test: (ID: number) => http.action<TestRuleResult>('rule', 'TestRule', { ID }),
  /** 暂停：入口节点停止监听，配置与流量统计保留（spec 0021） */
  pause: (ID: number) => http.action('rule', 'PauseRule', { ID }),
  /** 启动已暂停的规则：按当前配置重新下发（spec 0021） */
  resume: (ID: number) => http.action('rule', 'ResumeRule', { ID }),
}

export const standerUserApi = {
  planInfo: (UserId: number) => http.action<PlanInfo>('user', 'GetUserPlanInfo', { UserId }),
  list: (body: { PageNo?: number; PageSize?: number; Username?: string } = {}) =>
    http.action<PageData<StanderUser>>('user', 'ListUsers', body),
  /** 修改套餐（spec 0013）：只传要改的字段；PlanId 为 0 解绑，ResetTraffic 从现在开始新周期 */
  edit: (body: { ID: number; ExpirationTime?: string; NeverExpire?: boolean; PlanId?: number; ResetTraffic?: boolean }) =>
    http.action('user', 'EditUser', body),
}

export const planApi = {
  list: () =>
    http.action<{ Plans: { id: number; planName?: string; totalTraffic: number; period?: number }[] | null; TotalCount: number }>(
      'plan', 'ListPlans', {},
    ).then((r) => (r?.Plans ?? []) as TrafficPlan[]),
  /** 套餐管理（spec 0019，仅超级管理员）：TotalTraffic 为每周期字节数，Period 0 月 / 1 季 / 2 半年 / 3 年 */
  add: (body: { PlanName: string; TotalTraffic: number; Period: number }) => http.action<number>('plan', 'AddPlan', body),
  edit: (body: { ID: number; PlanName: string; TotalTraffic: number; Period: number }) => http.action('plan', 'EditPlan', body),
  remove: (ID: number) => http.action('plan', 'DeletePlan', { ID }),
}

/** 流量统计与运行指标（spec 0011） */
export const statsApi = {
  /**
   * 逐小时序列（缺失补 0），可按规则或入口节点过滤：默认最近 Hours 小时；
   * 传 From / To（Unix 秒）时为 [From, To) 时间段，最长 90 天（spec 0015）
   */
  series: (body: { RuleId?: number; NodeId?: number; Hours?: number; From?: number; To?: number } = {}) =>
    http.action<TrafficPoint[] | null>('stats', 'GetTrafficSeries', body).then((r) => r ?? []),
  /** 可见规则最近 Hours 小时或 [From, To) 时间段的汇总与实时状态，可按入口节点过滤 */
  rules: (body: { Hours?: number; NodeId?: number; From?: number; To?: number } = {}) =>
    http.action<RuleStats[] | null>('stats', 'ListRuleStats', body).then((r) => r ?? []),
  /** 可见节点的在线状态与运行指标 */
  nodes: () => http.action<NodeStatus[] | null>('stats', 'ListNodeStatus', {}).then((r) => r ?? []),
  /** 可见节点最近 Hours 小时的转发流量（作为入口 + 作为出口，spec 0017） */
  nodeTraffic: (Hours = 24) => http.action<NodeTraffic[] | null>('stats', 'ListNodeTraffic', { Hours }).then((r) => r ?? []),
  /** 某个节点最近 Hours 小时的逐小时流量与规则拆分 */
  node: (NodeId: number, Hours = 24) =>
    http.action<{ Points: TrafficPoint[] | null; Rules: NodeRuleTraffic[] | null } | null>('stats', 'GetNodeTraffic', { NodeId, Hours })
      .then((r) => ({ Points: r?.Points ?? [], Rules: r?.Rules ?? [] })),
}

export const assistantApi = {
  skills: () => http.action<{ Rules: string[]; Fleet: string[] }>('assistant', 'ListAssistantSkills'),
  start: (RuleID: number, Question: string, Mode: string, RequestID: string, Skill?: string) =>
    http.action<AssistantRun>('assistant', 'StartRun', { RuleID, Question, Mode, RequestID, Skill }),
  get: (RunID: string, After: number) => http.action<AssistantRun>('assistant', 'GetRun', { RunID, After }),
  decide: (run: AssistantRun, Decision: 'approve' | 'reject') =>
    http.action<AssistantRun>('assistant', 'DecideRun', {
      RunID: run.RunID, ProposalID: run.Proposal?.ProposalID, Version: run.Version, Decision,
    }),
  cancel: (RunID: string) => http.action<AssistantRun>('assistant', 'CancelRun', { RunID }),
}
