// Package agentlink 是 agent 与控制面之间的常驻 WebSocket（spec 0016）。
//
// agent 启动后主动连接控制面 Path，用节点 key（X-Key）鉴权并一直保持；平时只有心跳，
// 有控制台订阅某个节点时，控制面发 watch 让该 agent 定时推送实时状态，没人看时停止。
//
// 消息都是 JSON 文本帧 {"Type": ...}，未知 Type 双方都忽略：以后新增消息不会破坏已部署的另一端。
package agentlink

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Path 是控制面上的 WebSocket 地址（不在 /api/v1 的 action 分组内，用 X-Key 鉴权）。
const Path = "/api/v1/agent/ws"

const (
	// TypeWatch 控制面 → agent：每 Interval 秒推送一次状态（收到后立即先推一次），0 = 停止。
	TypeWatch = "watch"
	// TypeStatus agent → 控制面：一次实时状态。
	TypeStatus = "status"
)

const (
	// DefaultInterval 是有人订阅时 agent 推送状态的间隔（秒）。
	DefaultInterval = 5
	maxInterval     = 60

	// PingPeriod 控制面发送 ping 的周期；ReadTimeout 内收不到对端任何帧即断开。
	PingPeriod  = 25 * time.Second
	ReadTimeout = 75 * time.Second

	writeTimeout = 10 * time.Second
	maxMessage   = 64 << 10
)

// Message 是双方交换的消息。
type Message struct {
	Type     string
	Interval int     `json:",omitempty"` // watch
	Status   *Status `json:",omitempty"` // status
}

// Status 是 agent 推送的实时状态。
type Status struct {
	AgentVersion string
	Uptime       int64 // agent 进程运行秒数
	CPUs         int
	CPUPercent   float64 // 最近采样窗口（≥1 秒）的平均
	Load1        float64
	MemTotal     int64
	MemUsed      int64
	RxRate       int64 // 网卡收发速率（B/s），不含回环 / 虚拟网卡
	TxRate       int64
	ActiveConns  int64 // 全部规则端口合计
	UDPSessions  int64
	Goroutines   int
}

// clampInterval 把 watch 的 Interval 规范到 [0, maxInterval]，负数视为 0。
func clampInterval(n int) int {
	switch {
	case n <= 0:
		return 0
	case n > maxInterval:
		return maxInterval
	default:
		return n
	}
}

// URL 由 agent 的控制端地址（-a，已经过 client.NormalizeControllerAddr）推导 WebSocket 地址：
// host:port → ws://host:port/api/v1/agent/ws；http://x → ws://x/...；https://x → wss://x/...（保留路径前缀）。
func URL(controllerAddr string) (string, error) {
	if controllerAddr == "" {
		return "", errors.New("empty controller addr")
	}
	if !strings.Contains(controllerAddr, "://") {
		return "ws://" + controllerAddr + Path, nil
	}
	u, err := url.Parse(controllerAddr)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("unsupported controller addr scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + Path
	return u.String(), nil
}
