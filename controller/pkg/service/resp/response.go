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

type GetUserPlanInfoResp struct {
	Username         string
	ExpirationTime   time.Time
	ResetTrafficTime time.Time
	PlanTraffic      int32 // GB（取整），保留兼容；新代码用 PlanBytes
	UsedTraffic      int32 // GB（取整），保留兼容；新代码用 UsedBytes
	PlanBytes        int64
	UsedBytes        int64
	PlanName         string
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

type UserTo struct {
	*entity.User
	UsedTraffic int64 // GB（取整），保留兼容；新代码用 UsedBytes
	UsedBytes   int64
}

type EmptyResp struct {
}

type ListNodeChainRelationShipsResp struct {
	Chains []*entity.Chain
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
}

type ListNodeStatusResp struct {
	Nodes []NodeStatusVO
}
