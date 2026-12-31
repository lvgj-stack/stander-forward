package resp

import (
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

type AddChainResp struct {
}

type DelChainResp struct {
	ChainId int64
}

type AddRuleResp struct {
	ListenPort string
	RemoteAddr string

	ChainId string
}

// CreatedRuleResp is web-only. The agent's AddRuleResp stays unchanged.
type CreatedRuleResp struct {
	RuleId     int64
	ListenPort string
	RemoteAddr string
	ChainId    string
}

type TestRuleResp struct {
	InboundName string `json:"inboundName,omitempty"`
	InboundTo   string `json:"inboundTo,omitempty"`
	InboundPing int    `json:"inboundPing,omitempty"`

	OutboundName string `json:"outboundName,omitempty"`
	OutboundTo   string `json:"outboundTo,omitempty"`
	OutboundPing int    `json:"outboundPing,omitempty"`

	// for agent
	Ping int `json:"ping,omitempty"`
}

type AddNodeResp struct {
	Key string
}

type DelNodeResp struct {
	ID int64
}

type GetVersionResp struct {
	Version string `json:"Version"`
}

type RegisterNodeResp struct {
	Chains []*ChainVO
	Rules  []*RuleVO
	// relay+tls 隧道证书，旧版控制面没有该字段
	RelayTLS *RelayTLSVO `json:",omitempty"`
}

// RelayTLSVO 节点间 relay+tls 隧道证书（PEM）。CA 为空时用系统根证书校验对端，不开启 mTLS。
type RelayTLSVO struct {
	CA         string `json:",omitempty"`
	Cert       string
	Key        string
	ServerName string
}

type ChainVO struct {
	ChainType string
	Port      int32
}

type RuleVO struct {
	ListenPort int32
	ChainAddr  string
	RemoteAddr string
	ChainType  string
}

type DelRuleResp struct {
	RuleId int64 `json:"RuleId"`
}

type ListRuleResp struct {
	Rules      []*entity.Rule
	TotalCount int64
}

type ModifyRuleResp struct {
}

type ListChainResp struct {
	Chains     []*entity.Chain
	TotalCount int64
}

type ListNodeResp struct {
	Nodes      []*entity.Node
	TotalCount int64
}

type ReportNetworkTrafficResp struct {
}

// GetUserPlanInfoResp 是用户的套餐信息（spec 0013）。未绑定套餐时 PlanId 为 0、Status 为 none、到期 / 重置时间为 null。
type GetUserPlanInfoResp struct {
	Username         string
	PlanId           int64
	PlanName         string
	PlanPeriod       int32      // 0 月 / 1 季 / 2 半年 / 3 年
	Status           string     // none 未绑定 / active 正常 / exceeded 本期流量用尽 / expired 已过期
	ExpirationTime   *time.Time // null = 永不过期
	ResetTrafficTime *time.Time // 本周期结束 = 下次重置流量
	PlanTraffic      int32      // GB（取整），保留兼容；新代码用 PlanBytes
	UsedTraffic      int32      // GB（取整），保留兼容；新代码用 UsedBytes
	PlanBytes        int64      // 每周期总量（字节）
	UsedBytes        int64      // 本期已用计费流量（字节）
	DailyTraffics    []DailyTraffic
}

type DailyTraffic struct {
	Date    time.Time
	Traffic int32 // GB（取整），保留兼容；新代码用 Bytes
	Bytes   int64 // 当天计费流量（字节）
}

type EditChainResp struct {
}
type EditNodeResp struct {
}

type ListUsersResp struct {
	PageSize   int
	PageNumber int
	TotalCount int64
	Users      []*UserTo
}

type ListPlansResp struct {
	PageSize   int
	PageNumber int
	TotalCount int64
	Plans      []*PlanTo
}

type PlanTo struct {
	*entity.TrafficPlan
}

type AddPlanResp struct {
	ID int64
}

type UserTo struct {
	*entity.User
	Status      string // 套餐状态：none / active / exceeded / expired（spec 0013）
	UsedTraffic int64  // GB（取整），保留兼容；新代码用 UsedBytes
	UsedBytes   int64  // 本期已用计费流量（字节），未绑定套餐时为 0
}

type EmptyResp struct {
}

type ListNodeChainRelationShipsResp struct {
	Chains []*entity.Chain
}

// NodeExitsVO 是一个节点（规则所在的入口）的可选出口节点 ID（spec 0020）。
type NodeExitsVO struct {
	NodeId      int64
	ExitNodeIds []int64
}

// ListNodeExitsResp 只包含已配置可选出口的节点；未列出的节点不限制。
type ListNodeExitsResp struct {
	Nodes []*NodeExitsVO
}

// GrantVO 是一个节点 / 隧道授权给的角色（spec 0022），不含 SUPER_ADMIN。
type GrantVO struct {
	ID        int64
	RoleCodes []string
}

// ListGrantsResp 只包含有角色授权的节点 / 隧道。
type ListGrantsResp struct {
	Items []*GrantVO
}

type AddChainGroupResp struct {
}

type ListChainGroupsResp struct {
	ChainGroups []*ChainGroupVO `json:"ChainGroups"`
}

type ChainEntityForChainGroup struct {
	ID       int64 `json:"ID"`
	Backup   bool  `json:"Backup"`
	MaxFails int32 `json:"MaxFails" default:"2"`
	Timeout  int32 `json:"Timeout" default:"10"`
	Weight   int32 `json:"Weight" default:"1"`

	ChainName string `json:"ChainName"`
}

type ChainGroupVO struct {
	ChainGroupID   string
	ChainGroupName string
	Chains         []*ChainEntityForChainGroup
}

// TrafficPoint 是一个小时的流量 / 连接汇总（spec 0011）。Raw 为上下行合计；旧 agent 上报的数据只有 Raw 没有 Up / Down。
type TrafficPoint struct {
	Time      time.Time
	Up        int64
	Down      int64
	Raw       int64
	Billed    int64
	Conns     int64
	DialFails int64
	AvgDialMs float64
}

type GetTrafficSeriesResp struct {
	Points []TrafficPoint
}

// RuleStatsVO 是规则最近 N 小时的汇总与实时状态。
type RuleStatsVO struct {
	RuleId      int64
	Up          int64
	Down        int64
	Raw         int64
	Billed      int64
	Conns       int64
	DialFails   int64
	AvgDialMs   float64
	PeakConns   int64
	ActiveConns int64
	UDPSessions int64
	UpRate      int64 // 最近一个周期的上行速率（B/s）
	DownRate    int64
	UpdatedAt   *time.Time // 实时状态的更新时间，从未上报为 null
}

type ListRuleStatsResp struct {
	Rules []RuleStatsVO
}

// NodeStatusVO 是节点的在线状态与运行指标。
type NodeStatusVO struct {
	NodeId       int64
	Status       string // online / offline / unknown（旧版 agent 未上报运行指标）
	LastReportAt *time.Time
	AgentUptime  int64
	CPUs         int
	CPUPercent   float64
	Load1        float64
	MemTotal     int64
	MemUsed      int64
	RxRate       int64 // 网卡接收速率（B/s）
	TxRate       int64
	ActiveConns  int64
	UDPSessions  int64
	Goroutines   int
	Source       string // live：agent 经常驻 WebSocket 推送的实时状态；report：来自上报（ListNodeStatus 恒为 report）。spec 0016
	LiveError    string `json:",omitempty"` // Source = report 时的原因：not-connected（agent 未建立实时连接）/ no-data（已连接但没有推送）
	AgentVersion string `json:",omitempty"` // 仅 live
}

type ListNodeStatusResp struct {
	Nodes []NodeStatusVO
}

// NodeTrafficVO 是一台机器最近 N 小时的转发流量（spec 0017），原始字节、不乘倍率。
// 合计 = 作为入口 + 作为出口：经隧道的规则同时计入入口与出口机器。
type NodeTrafficVO struct {
	NodeId   int64
	Up       int64
	Down     int64
	Raw      int64 // 合计（上下行之和；旧 agent 上报的数据只有 Raw）
	EntryRaw int64 // 作为入口节点的流量
	ExitRaw  int64 // 作为出口节点（隧道所在节点）的流量
}

type ListNodeTrafficResp struct {
	Nodes []NodeTrafficVO
}

// NodeRuleTrafficVO 是某台机器上一条规则最近 N 小时的流量（spec 0017）。
type NodeRuleTrafficVO struct {
	RuleId   int64
	RuleName string
	Deleted  bool // 规则已删除（窗口内仍有流量）
	UserId   int32
	Username string
	Role     string // entry：该机器是规则的入口；exit：该机器是规则隧道的出口
	Up       int64
	Down     int64
	Raw      int64
}

type GetNodeTrafficResp struct {
	Points []TrafficPoint      // 逐小时，入口 + 出口合计，缺失补 0；Billed 恒为 0（机器视图不用计费值）
	Rules  []NodeRuleTrafficVO // 按 Raw 降序
}
