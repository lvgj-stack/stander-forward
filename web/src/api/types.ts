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
  /** agent 注册时上报的版本；v1.0.3 不上报，为空（spec 0008） */
  agentVersion?: string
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

export interface StanderUser {
  id: number
  username?: string
  enable?: number
  createTime?: string
  planId: number
  expirationTime?: string
  resetTrafficTime?: string
  traffic_plan?: TrafficPlan
  /** GB 取整（旧字段） */
  UsedTraffic: number
  /** 本期已用计费流量（字节） */
  UsedBytes?: number
}

export interface PlanInfo {
  Username: string
  ExpirationTime: string
  ResetTrafficTime: string
  /** GB 取整（旧字段），新代码用 PlanBytes / UsedBytes */
  PlanTraffic: number
  UsedTraffic: number
  PlanBytes?: number
  UsedBytes?: number
  PlanName: string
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
}

export interface TestRuleResult {
  inboundName?: string
  inboundTo?: string
  inboundPing?: number
  outboundName?: string
  outboundTo?: string
  outboundPing?: number
}
