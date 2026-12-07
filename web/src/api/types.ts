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
  UsedTraffic: number
}

export interface PlanInfo {
  Username: string
  ExpirationTime: string
  ResetTrafficTime: string
  PlanTraffic: number
  UsedTraffic: number
  PlanName: string
  DailyTraffics: { Date: string; Traffic: number }[]
}

export interface TestRuleResult {
  inboundName?: string
  inboundTo?: string
  inboundPing?: number
  outboundName?: string
  outboundTo?: string
  outboundPing?: number
}
