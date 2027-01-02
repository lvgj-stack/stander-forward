export interface ApiResp<T = unknown> {
  code: number
  message: string
  data: T
  error?: string
  originUrl?: string
}

export interface PageData<T> {
  pageData: T[]
  total: number
}

export interface Role {
  id: number
  code: string
  name: string
  enable: boolean
}

export interface Profile {
  id: number
  gender: number
  avatar: string
  address: string
  email: string
  nickName?: string
  NickName?: string
}

export interface UserDetail {
  assistant?: 'diagnose' | 'propose'
  id: number
  username: string
  enable: boolean
  createTime: string
  updateTime: string
  profile?: Profile
  roles: Role[]
  currentRole?: Role
}

export interface AdminUser {
  id: number
  username: string
  enable: boolean
  createTime: string
  updateTime: string
  gender: number
  avatar: string
  email: string
  roles: Role[]
}

export type DomainMode = 'lookup' | 'cloudflare'
export type ProxyPreset = 'standard' | 'stream' | 'ai-gateway'
export type EdgeTLSMode = 'wildcard' | 'acme'

export interface EdgeSummary {
  id: string
  name: string
  ip: string
  driver: 'k8s' | 'remote' | string
  tlsMode: EdgeTLSMode
  domains: string[] | null
  originCerts: string[] | null
  writable: boolean
  default: boolean
}

export interface PresetInfo {
  id: ProxyPreset
  label: string
  description: string
}

export interface NginxFile {
  name: string
  content: string
  editable: boolean
  hosts: string[]
}

export interface NginxSnapshot {
  EdgeId?: string
  TLSMode?: EdgeTLSMode
  Version: string
  Files: NginxFile[] | null
  Domains: string[] | null
  Targets: string[] | null
  OriginCerts?: string[] | null
  Edges?: EdgeSummary[] | null
  Writable: boolean
  Previous: { name: string; content: string; existed: boolean; userId: number; time: string } | null
}

export interface NginxChange {
  EdgeId?: string
  Version: string
  Name: string
  Content: string
  Delete: boolean
}

export interface Domain {
  id: number
  name: string
  remark: string
  mode: DomainMode
  createdAt: string
}

export interface RuleDomainInput {
  RuleId: number
  DomainId: number
  Host: string
  Mode: 'http' | 'https' | 'dns'
  EdgeId?: string
  Preset?: ProxyPreset | ''
  OriginCert?: string
}

export interface RuleDomain extends Omit<RuleDomainInput, 'Host'> {
  ID: number
  Name: string
  EdgeName?: string
  Address: string
  Target: string
  File: string
  State: 'pending' | 'active' | 'removing'
  Reused: boolean
  Stale: boolean
}

export interface RuleDomainPlan {
  Binding: RuleDomain
  EdgeName?: string
  TLSMode?: EdgeTLSMode
  Config: string
  Revision: string
  RemoteAddr: string
  ChainName: string
  CreateSite: boolean
  CreateRecord: boolean
}

export interface DNSLookup {
  Name: string
  Results: { type: string; values: string[]; error?: string }[]
}

export interface DNSRecord {
  id: string
  name: string
  type: string
  content: string
  ttl: number
  priority?: number
  proxied: boolean
}

export interface DNSRecordInput {
  DomainId: number
  Host: string
  Type: string
  Content: string
  TTL: number
  Priority?: number
  Proxied: boolean
}

export type NodeType = 'inbound' | 'outbound'

export interface StanderNode {
  id: number
  createdAt?: string
  updatedAt?: string
  nodeName?: string
  ip?: string
  managerIp?: string
  port?: number
  key?: string
  status?: string
  nodeType?: NodeType
  ipv4?: string
  ipv6?: string
  rate: number
  protocol: number
  iepl: number
  /** agent 注册时上报的版本；v1.1.0 不上报，为空（spec 0008） */
  agentVersion?: string
}

/** 已配置可选出口的节点（规则所在的入口）及其可选出口节点 ID；未列出的节点不限制（spec 0020） */
export interface NodeExits {
  NodeId: number
  ExitNodeIds: number[]
}

/** 节点 / 隧道的角色授权（spec 0022）；不含 SUPER_ADMIN */
export interface Grant {
  ID: number
  RoleCodes: string[]
}

export interface Chain {
  id: number
  createdAt?: string
  updatedAt?: string
  chainName?: string
  ip?: string
  port?: number
  protocol?: string
  key?: string
  nodeId: number
  node?: StanderNode
}

export interface Rule {
  id: number
  createdAt?: string
  updatedAt?: string
  ruleName?: string
  nodeId?: number
  chainId?: number
  listenPort?: number
  remoteAddr?: string
  protocol?: string
  traffic: number
  userId?: number
  /** 已暂停：入口节点上不监听，agent 重新注册也不会恢复（spec 0021） */
  paused?: boolean
  node?: StanderNode
  chain?: Chain
}

export interface ChainGroupMember {
  ID: number
  Backup: boolean
  MaxFails: number
  Timeout: number
  Weight: number
  ChainName?: string
}

export interface ChainGroup {
  ChainGroupID: string
  ChainGroupName: string
  Chains: ChainGroupMember[]
}

export interface TrafficPlan {
  id: number
  planName?: string
  totalTraffic: number
  period?: number
}

/** 套餐状态（spec 0013）：未绑定 / 正常 / 本期流量用尽 / 已过期 */
export type PlanStatus = 'none' | 'active' | 'exceeded' | 'expired'

export interface StanderUser {
  id: number
  username?: string
  enable?: number
  createTime?: string
  /** 0 表示未绑定套餐 */
  planId: number
  /** 为空表示永不过期 */
  expirationTime?: string | null
  /** 当前流量周期结束 = 下次重置 */
  resetTrafficTime?: string | null
  traffic_plan?: TrafficPlan
  /** 套餐状态；旧控制面没有该字段 */
  Status?: PlanStatus
  /** GB 取整（旧字段） */
  UsedTraffic: number
  /** 本期已用计费流量（字节） */
  UsedBytes?: number
}

export interface PlanInfo {
  Username: string
  /** 0 表示未绑定套餐；旧控制面没有该字段 */
  PlanId?: number
  PlanName: string
  PlanPeriod?: number
  Status?: PlanStatus
  /** null 表示永不过期 */
  ExpirationTime: string | null
  /** 当前流量周期结束 = 下次重置 */
  ResetTrafficTime: string | null
  /** GB 取整（旧字段），新代码用 PlanBytes / UsedBytes */
  PlanTraffic: number
  UsedTraffic: number
  PlanBytes?: number
  UsedBytes?: number
  /** Traffic 为 GB 取整（旧字段），Bytes 为字节 */
  DailyTraffics: { Date: string; Traffic: number; Bytes?: number }[]
}

/** 一个小时的流量 / 连接汇总（spec 0011）。Raw 为上下行合计，旧版 agent 的数据只有 Raw */
export interface TrafficPoint {
  Time: string
  Up: number
  Down: number
  Raw: number
  Billed: number
  Conns: number
  DialFails: number
  AvgDialMs: number
}

/** 规则最近 N 小时汇总与实时状态 */
export interface RuleStats {
  RuleId: number
  Up: number
  Down: number
  Raw: number
  Billed: number
  Conns: number
  DialFails: number
  AvgDialMs: number
  PeakConns: number
  ActiveConns: number
  UDPSessions: number
  UpRate: number
  DownRate: number
  UpdatedAt?: string | null
}

export type NodeOnline = 'online' | 'offline' | 'unknown'

/** 节点在线状态与运行指标 */
export interface NodeStatus {
  NodeId: number
  Status: NodeOnline
  LastReportAt?: string | null
  AgentUptime: number
  CPUs: number
  CPUPercent: number
  Load1: number
  MemTotal: number
  MemUsed: number
  RxRate: number
  TxRate: number
  ActiveConns: number
  UDPSessions: number
  Goroutines: number
  /** live：agent 经常驻连接推送的实时状态；report：来自上报（spec 0016） */
  Source?: 'live' | 'report'
  /** Source = report 时实时状态不可用的原因 */
  LiveError?: 'not-connected' | 'no-data' | string
  AgentVersion?: string
}

/** 机器最近 N 小时的转发流量（spec 0017）：原始字节，合计 = 作为入口 + 作为出口 */
export interface NodeTraffic {
  NodeId: number
  Up: number
  Down: number
  Raw: number
  EntryRaw: number
  ExitRaw: number
}

/** 机器上一条规则的流量；Role 为该机器在规则中的位置 */
export interface NodeRuleTraffic {
  RuleId: number
  RuleName: string
  Deleted: boolean
  UserId: number
  Username: string
  Role: 'entry' | 'exit'
  Up: number
  Down: number
  Raw: number
}

/** 机器流量详情：逐小时序列（Billed 恒为 0）+ 规则拆分（按流量降序） */
export interface NodeTrafficDetail {
  Points: TrafficPoint[]
  Rules: NodeRuleTraffic[]
}

export interface TestRuleResult {
  inboundName?: string
  inboundTo?: string
  inboundPing?: number
  outboundName?: string
  outboundTo?: string
  outboundPing?: number
}

export interface AssistantEvent {
  Seq: number
  AtUnix: number
  Kind: string
  Text: string
  Evidence: number[] | null
}
export interface AssistantRun {
  RunID: string
  RuleID: number
  State: string
  Version: number
  Events: AssistantEvent[]
  HasMore: boolean
  Proposal: {
    ProposalID: string
    Action: string
    Before: string
    After: string
    Impact: string
    OwnerID: number
    Port: number
    RuleID: number
    ExpiresUnix: number
  } | null
}

/** 登录时随账号密码提交的人机验证结果（spec 0032） */
export type LoginProof = { captcha: string; captchaId: string } | { turnstileToken: string }
