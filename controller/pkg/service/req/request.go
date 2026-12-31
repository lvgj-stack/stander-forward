package req

import (
	"time"
)

type AddChainGroupReq struct {
	Name   string
	Chains []ChainEntityForChainGroup
}

type ChainEntityForChainGroup struct {
	ID       int64 `json:"ID"`
	Backup   bool  `json:"Backup"`
	MaxFails int32 `json:"MaxFails" default:"2"`
	Timeout  int32 `json:"Timeout" default:"10"`
	Weight   int32 `json:"Weight" default:"1"`
}

type DelChainGroupReq struct {
	ChainGroupID string `json:"ChainGroupID,required"`
}

type AddChainReq struct {
	Port       int32  `json:"Port,required"`
	Name       string `json:"Name,required"`
	PreferIpv6 bool   `json:"PreferIpv6"`

	ChainType string `json:"ChainType" vd:"$=='TLS'||$=='TCP'||$==''"`
	NodeId    int64  `json:"NodeId,required"`
}

type DelChainReq struct {
	ID int64 `json:"ID,required"`

	Port int32
}
type AddRuleReq struct {
	ListenPort int32  `json:"ListenPort,required"`
	RemoteAddr string `json:"RemoteAddr,required"`
	ChainAddr  string `json:"ChainAddr"`
	RuleName   string `json:"RuleName,Required"`

	ChainType string `json:"ChainType" vd:"$=='TLS'||$=='TCP'||$==''"`
	NodeId    int64  `json:"NodeId,required"`
	ChainId   int64
}

type TestRuleReq struct {
	ID int64 `json:"ID,required"`

	// for agent
	Destination string
}

type AddNodeReq struct {
	NodeName string  `json:"NodeName,required"`
	NodeType string  `json:"NodeType,required" vd:"$=='inbound'||$=='outbound'"`
	Rate     float32 `json:"Rate"`

	DefaultIPv6 bool `json:"DefaultIPv6"`
}

type DelNodeReq struct {
	ID int64 `json:"ID,required"`
}

type RegisterNodeReq struct {
	Port int32  `json:"Port"`
	IP   string `json:"IP"`

	Ipv4       string `json:"Ipv4"`
	Ipv6       string `json:"Ipv6"`
	PreferIpv6 bool   `json:"PreferIpv6"`
	ManagerIp  string `json:"ManagerIp"`

	// WantRelayTLS 已不再判断，控制面总是下发 RelayTLS（spec 0012）；
	// agent 继续置 true，兼容尚未升级、仍按该字段决定是否下发的控制面。
	WantRelayTLS bool `json:"WantRelayTLS,omitempty"`

	// AgentVersion agent 上报自身构建版本（spec 0008）；v1.1.0 不带，控制面记为空。
	AgentVersion string `json:"AgentVersion,omitempty"`
}

type DelRuleReq struct {
	ID int64 `json:"ID,required"`

	Port int32
}

type ListRuleReq struct {
	PageSize int32 `json:"PageSize,omitempty"`
	PageNo   int32 `json:"PageNo,omitempty"`
	RuleName string
	OrderBy  string
	Asc      bool

	// 筛选（spec 0014），零值表示不筛。
	RuleId     int64  `json:"RuleId,omitempty"`     // 域名绑定跳转，精确匹配
	NodeId     int64  `json:"NodeId,omitempty"`     // 入口节点
	ChainId    int64  `json:"ChainId,omitempty"`    // 隧道；-1 表示只看直连（不经隧道）
	ListenPort int32  `json:"ListenPort,omitempty"` // 监听端口，精确匹配
	RemoteAddr string `json:"RemoteAddr,omitempty"` // 目标地址，包含匹配
	UserId     int32  `json:"UserId,omitempty"`     // 所属用户，仅超级管理员生效
	// 运行状态（spec 0021）：ListRuleRunning / ListRulePaused，空为不筛。
	Status string `json:"Status,omitempty" vd:"$==''||$=='running'||$=='paused'"`

	// 按时间段流量排序（spec 0018）：仅 OrderBy 为 ListRuleOrderRangeTraffic 时生效，规则同 GetTrafficSeriesReq。
	From int64 `json:"From,omitempty"` // 起点（Unix 秒，含），向下取整到整点；From、To 都为 0 时为最近 24 小时
	To   int64 `json:"To,omitempty"`   // 终点（Unix 秒，不含），向上取整到整点；0 或晚于当前小时末尾时取当前小时末尾
}

// ListRuleDirect 是 ListRuleReq.ChainId 的特殊值：只看直连规则。
const ListRuleDirect int64 = -1

// ListRuleReq.Status 的取值（spec 0021）。
const (
	ListRuleRunning = "running" // 只看运行中（未暂停）的规则
	ListRulePaused  = "paused"  // 只看已暂停的规则
)

// PauseRuleReq 暂停规则（spec 0021）。
type PauseRuleReq struct {
	ID int64 `json:"ID,required"`
}

// ResumeRuleReq 启动已暂停的规则（spec 0021）。
type ResumeRuleReq struct {
	ID int64 `json:"ID,required"`
}

// ListRuleOrderRangeTraffic 是 ListRuleReq.OrderBy 的特殊值：按 [From, To) 时间段内的计费流量排序（spec 0018）。
const ListRuleOrderRangeTraffic = "range_traffic"

type ModifyRuleReq struct {
	ID int64 `json:"ID,required"`

	RuleName   string `json:"RuleName"`
	ListenPort int32  `json:"ListenPort"`
	RemoteAddr string `json:"RemoteAddr"`
	ChainId    int64  `json:"ChainId"`
	ChainType  string `json:"ChainType" vd:"$=='TLS'||$=='TCP'||$==''"`
	// for agent
	OldListenPort int32  `json:"OldListenPort"`
	ChainAddr     string `json:"ChainAddr"`
}

type ModifyRulesReq struct {
	RuleIDs []int64 `json:"RuleIDs"`

	RemoteIp string `json:"RemoteIp"`
}

type ListChainReq struct {
	PageSize  int32  `json:"PageSize,omitempty"`
	PageNo    int32  `json:"PageNo,omitempty"`
	ChainName string `json:"ChainName,omitempty"`
	Protocol  string `json:"Protocol,omitempty"`
}

type ListChainGroupReq struct {
}

type ListNodeReq struct {
	PageSize int32  `json:"PageSize,omitempty"`
	PageNo   int32  `json:"PageNo,omitempty"`
	NodeName string `json:"NodeName,omitempty"`
	NodeType string `json:"nodeType,omitempty"`

	Scene ListNodeScene `json:"Scene"`
}

type ListNodeScene string

const (
	DefaultListNodeScene ListNodeScene = ""
	AddChainScene        ListNodeScene = "AddChainScene"
)

type ReportNetworkTrafficReq struct {
	Port    int32 `json:"Port,required"`
	Traffic int64 `json:"Traffic"`
}

type GetUserPlanInfoReq struct {
	UserId int32 `vd:"$!=0"`
}

type EditChainReq struct {
	ID        int64  `json:"ID,required"`
	ChainName string `json:"ChainName"`
}

type EditNodeReq struct {
	ID       int64   `json:"ID,omitempty"`
	NodeName string  `json:"NodeName,omitempty"`
	Rate     float32 `json:"Rate,omitempty"`
}

type ListUsersReq struct {
	PageSize int `default:"10"`
	PageNo   int `default:"1"`
	Username string
	OrderBy  string
	Asc      bool
}

// EditUserReq 修改用户套餐（spec 0013），除 ID 外都可选，只改给出的部分。
type EditUserReq struct {
	ID             int32      `json:"ID,required"`
	ExpirationTime *time.Time `json:"ExpirationTime"` // 设置到期时间
	NeverExpire    bool       `json:"NeverExpire"`    // 清空到期时间（永不过期），不能与 ExpirationTime 同时给出
	PlanId         *int64     `json:"PlanId"`         // 更换套餐：0 解绑；原来没有进行中的周期时从现在开始新周期，否则保留当前周期与已用
	ResetTraffic   bool       `json:"ResetTraffic"`   // 从现在开始新的流量周期（已用清零）
}

type EmptyReq struct {
}

type ListNodeChainRelationShipsReq struct {
	NodeId int64
}

// SetNodeExitsReq 整体替换节点（规则所在的入口）的可选出口（spec 0020）；ExitNodeIds 为空表示不限制。
type SetNodeExitsReq struct {
	NodeId      int64   `json:"NodeId,required"`
	ExitNodeIds []int64 `json:"ExitNodeIds"`
}

// SetGrantsReq 整体替换节点 / 隧道授权给哪些角色（spec 0022）；RoleCodes 为空表示清除角色授权。
type SetGrantsReq struct {
	ID        int64    `json:"ID,required"`
	RoleCodes []string `json:"RoleCodes"`
}

type ListPlansReq struct {
}

// AddPlanReq 新建流量套餐（spec 0019）。
type AddPlanReq struct {
	PlanName     string `json:"PlanName"`     // 去首尾空格后 1–64 字符，不与未删除的套餐重名
	TotalTraffic int64  `json:"TotalTraffic"` // 每周期计费流量（字节），> 0
	Period       int32  `json:"Period"`       // 0 月 / 1 季 / 2 半年 / 3 年
}

// EditPlanReq 整体替换套餐的名称 / 每周期流量 / 周期（spec 0019），校验同 AddPlanReq。
type EditPlanReq struct {
	ID           int64  `json:"ID,required"`
	PlanName     string `json:"PlanName"`
	TotalTraffic int64  `json:"TotalTraffic"`
	Period       int32  `json:"Period"`
}

type DeletePlanReq struct {
	ID int64 `json:"ID,required"`
}

type AssociatePlanReq struct {
	UserId int32 `json:"userId"`
	PlanId int64 `json:"planId"` // 0 表示不绑定
}

// ReportStatsReq 是 agent 一个统计周期的批量上报（spec 0011）。
type ReportStatsReq struct {
	BatchID string          `json:"BatchID,required"` // 重试时不变，控制面据此去重
	Age     int64           `json:"Age"`              // 批次快照到本次发送经过的秒数（重试时 > 0）
	Period  int64           `json:"Period"`           // 统计周期（秒）
	Rules   []RulePortStats `json:"Rules"`
	Node    *NodeSysStats   `json:"Node"`
}

// RulePortStats 是一个规则端口在本周期的统计：字节 / 连接 / 建连为增量，ActiveConns / UDPSessions 为当前值。
// 上行 = 客户端 → 目标，下行 = 目标 → 客户端。
type RulePortStats struct {
	Port        int32 `json:"Port"`
	TCPUp       int64 `json:"TCPUp"`
	TCPDown     int64 `json:"TCPDown"`
	UDPUp       int64 `json:"UDPUp"`
	UDPDown     int64 `json:"UDPDown"`
	Conns       int64 `json:"Conns"`      // 新建 TCP 连接
	DialOK      int64 `json:"DialOK"`     // 连接上游成功（TCP 连接 + UDP 会话）
	DialFails   int64 `json:"DialFails"`  // 连接上游失败
	DialMillis  int64 `json:"DialMillis"` // 成功建连耗时之和（毫秒）
	ActiveConns int64 `json:"ActiveConns"`
	UDPSessions int64 `json:"UDPSessions"`
}

// NodeSysStats 是 agent 所在节点的运行指标，不支持的项为 0。
type NodeSysStats struct {
	Uptime     int64   `json:"Uptime"` // agent 进程运行秒数
	CPUs       int     `json:"CPUs"`
	CPUPercent float64 `json:"CPUPercent"`
	Load1      float64 `json:"Load1"`
	MemTotal   int64   `json:"MemTotal"`
	MemUsed    int64   `json:"MemUsed"`
	NetRx      int64   `json:"NetRx"` // 网卡累计接收字节
	NetTx      int64   `json:"NetTx"`
	Goroutines int     `json:"Goroutines"`
}

type GetTrafficSeriesReq struct {
	RuleId int64 `json:"RuleId"` // 非 0 时只看该规则
	NodeId int64 `json:"NodeId"` // 非 0 时只看该入口节点上的规则
	Hours  int   `json:"Hours"`  // 最近几小时，默认 24，最多 744（31 天）；From > 0 时忽略
	From   int64 `json:"From"`   // 时间段起点（Unix 秒，含），向下取整到整点；0 表示按 Hours
	To     int64 `json:"To"`     // 时间段终点（Unix 秒，不含），向上取整到整点；0 或晚于当前小时末尾时取当前小时末尾
}

type ListRuleStatsReq struct {
	Hours  int   `json:"Hours"`  // 汇总最近几小时，默认 24，最多 744；From > 0 时忽略
	NodeId int64 `json:"NodeId"` // 非 0 时只返回入口为该节点的规则
	From   int64 `json:"From"`   // 同 GetTrafficSeriesReq
	To     int64 `json:"To"`
}

type ListNodeTrafficReq struct {
	Hours int `json:"Hours"` // 汇总最近几小时，默认 24，最多 744
}

type GetNodeTrafficReq struct {
	NodeId int64 `json:"NodeId,required"`
	Hours  int   `json:"Hours"` // 最近几小时，默认 24，最多 744
}
