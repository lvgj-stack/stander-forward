package forward

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// PortStats 是一个规则端口的运行统计（spec 0011）。增量计数在每次快照时清零，当前值（gauge）不清零。
// 热路径只有原子加：不加锁、不分配。所有方法对 nil 接收者安全（未开启统计的服务传 nil）。
type PortStats struct {
	// 增量：上行 = 客户端 → 目标，下行 = 目标 → 客户端
	tcpUp, tcpDown, udpUp, udpDown atomic.Int64
	conns                          atomic.Int64 // 新建 TCP 连接
	dialOK, dialFails              atomic.Int64 // 连接上游成功 / 失败（TCP 连接 + UDP 会话）
	dialNanos                      atomic.Int64 // 成功建连耗时之和

	// 当前值
	active      atomic.Int64 // TCP 连接
	udpSessions atomic.Int64
}

// PortSnapshot 是一次快照：增量字段为上次快照以来的值，ActiveConns / UDPSessions 为快照时的当前值。
type PortSnapshot struct {
	Port                           int32
	TCPUp, TCPDown, UDPUp, UDPDown int64
	Conns, DialOK, DialFails       int64
	DialMillis                     int64
	ActiveConns, UDPSessions       int64
}

// Bytes 返回快照内 TCP + UDP 上下行合计。
func (p PortSnapshot) Bytes() int64 { return p.TCPUp + p.TCPDown + p.UDPUp + p.UDPDown }

// idle 表示该端口本周期没有任何流量、连接与建连事件，当前也没有活跃连接 / 会话，不需要上报。
func (p PortSnapshot) idle() bool {
	return p.Bytes() == 0 && p.Conns == 0 && p.DialOK == 0 && p.DialFails == 0 && p.DialMillis == 0 &&
		p.ActiveConns == 0 && p.UDPSessions == 0
}

// 按规则端口登记的统计。端口数量有限，统计不删除，规则在同一端口重建时继续使用。
var portStats sync.Map // int32 -> *PortStats

// StatsOf 返回规则端口的统计，交给 ListenTCP / ListenUDP（内置 gost 的 observer 也汇入这里）。
func StatsOf(port int32) *PortStats {
	v, _ := portStats.LoadOrStore(port, new(PortStats))
	return v.(*PortStats)
}

func (s *PortStats) AddTCP(up, down int64) {
	if s == nil {
		return
	}
	if up != 0 {
		s.tcpUp.Add(up)
	}
	if down != 0 {
		s.tcpDown.Add(down)
	}
}

func (s *PortStats) AddUDP(up, down int64) {
	if s == nil {
		return
	}
	if up != 0 {
		s.udpUp.Add(up)
	}
	if down != 0 {
		s.udpDown.Add(down)
	}
}

// AddConns 记录新建 TCP 连接数。
func (s *PortStats) AddConns(n int64) {
	if s != nil && n != 0 {
		s.conns.Add(n)
	}
}

// Dialed 记录一次连接上游的结果：成功时累加耗时。
func (s *PortStats) Dialed(d time.Duration, err error) {
	if s == nil {
		return
	}
	if err != nil {
		s.dialFails.Add(1)
		return
	}
	s.dialOK.Add(1)
	s.dialNanos.Add(int64(d))
}

// AddDialFails 记录连接上游失败次数（gost 的 TotalErrs 增量）。
func (s *PortStats) AddDialFails(n int64) {
	if s != nil && n != 0 {
		s.dialFails.Add(n)
	}
}

// AddActive / AddUDPSessions 调整当前值。
func (s *PortStats) AddActive(n int64) {
	if s != nil {
		s.active.Add(n)
	}
}

func (s *PortStats) AddUDPSessions(n int64) {
	if s != nil {
		s.udpSessions.Add(n)
	}
}

// SetActive 直接设置当前 TCP 连接数（gost 的 CurrentConns 是服务级当前值）。
func (s *PortStats) SetActive(n int64) {
	if s != nil {
		s.active.Store(n)
	}
}

// SetUDPSessions 直接设置当前 UDP 会话数。
func (s *PortStats) SetUDPSessions(n int64) {
	if s != nil {
		s.udpSessions.Store(n)
	}
}

// tcpCounters 返回给 pipe 用的上 / 下行计数函数；s 为 nil 时返回 nil（不计数）。
func (s *PortStats) tcpCounters() (up, down func(int64)) {
	if s == nil {
		return nil, nil
	}
	return func(n int64) { s.tcpUp.Add(n) }, func(n int64) { s.tcpDown.Add(n) }
}

func (s *PortStats) snapshot(port int32) PortSnapshot {
	return PortSnapshot{
		Port:        port,
		TCPUp:       s.tcpUp.Swap(0),
		TCPDown:     s.tcpDown.Swap(0),
		UDPUp:       s.udpUp.Swap(0),
		UDPDown:     s.udpDown.Swap(0),
		Conns:       s.conns.Swap(0),
		DialOK:      s.dialOK.Swap(0),
		DialFails:   s.dialFails.Swap(0),
		DialMillis:  s.dialNanos.Swap(0) / int64(time.Millisecond),
		ActiveConns: s.active.Load(),
		UDPSessions: s.udpSessions.Load(),
	}
}

// restore 把快照中的增量加回计数器（上报失败、留到下个周期）。
func (s *PortStats) restore(p PortSnapshot) {
	s.AddTCP(p.TCPUp, p.TCPDown)
	s.AddUDP(p.UDPUp, p.UDPDown)
	s.AddConns(p.Conns)
	s.dialOK.Add(p.DialOK)
	s.dialFails.Add(p.DialFails)
	s.dialNanos.Add(p.DialMillis * int64(time.Millisecond))
}

// snapshotAll 对所有端口做快照，跳过空闲端口，按端口排序。
func snapshotAll() []PortSnapshot {
	var out []PortSnapshot
	portStats.Range(func(k, v any) bool {
		if p := v.(*PortStats).snapshot(k.(int32)); !p.idle() {
			out = append(out, p)
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

// PortGauges 汇总所有规则端口当前的活跃 TCP 连接与 UDP 会话，供实时状态使用（spec 0016），不影响上报的增量计数。
func PortGauges() (active, udpSessions int64) {
	portStats.Range(func(_, v any) bool {
		s := v.(*PortStats)
		active += s.active.Load()
		udpSessions += s.udpSessions.Load()
		return true
	})
	return active, udpSessions
}

// StatsBatch 是一次上报的内容。同一批次重试时 ID 不变，控制面据此去重。
type StatsBatch struct {
	ID    string
	At    time.Time // 快照时间
	Ports []PortSnapshot
}

// ErrStatsUnsupported 由上报函数返回，表示控制面不支持批量上报（旧版本），此时退回按端口上报。
var ErrStatsUnsupported = errors.New("controller does not support ReportStats")

// StatsReportFunc 上报一个批次，age 是快照到本次发送经过的时间（重试时 > 0）。
type StatsReportFunc func(b *StatsBatch, age time.Duration) error

// LegacyReportFunc 按端口上报流量合计（旧接口 ReportNetworkTraffic）。
type LegacyReportFunc func(port int32, traffic int64) error

type statsReporter struct {
	prefix  string
	seq     uint64
	pending *StatsBatch
	report  StatsReportFunc
	legacy  LegacyReportFunc
	now     func() time.Time
}

func newStatsReporter(report StatsReportFunc, legacy LegacyReportFunc) *statsReporter {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return &statsReporter{prefix: hex.EncodeToString(b), report: report, legacy: legacy, now: time.Now}
}

// StartStatsReporter 启动唯一的统计上报协程，每个周期上报一次。返回的函数用于停止上报。
// 即使没有任何端口有数据也会发送（携带节点指标，控制面据此判断节点在线）。
func StartStatsReporter(period time.Duration, report StatsReportFunc, legacy LegacyReportFunc) (stop func()) {
	r := newStatsReporter(report, legacy)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(period)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				r.tick()
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

// tick 先重试未成功的批次（同一 ID，不与新数据合并，保证控制面能去重）；
// 重试仍失败时本周期不再快照，新数据留在计数器里累积到下个批次。
func (r *statsReporter) tick() {
	if r.pending != nil {
		if !r.send(r.pending) {
			return
		}
		r.pending = nil
	}
	r.seq++
	b := &StatsBatch{ID: fmt.Sprintf("%s-%d", r.prefix, r.seq), At: r.now(), Ports: snapshotAll()}
	if !r.send(b) {
		r.pending = b
	}
}

// send 返回批次是否已处理完（成功，或已退回旧接口上报）。
func (r *statsReporter) send(b *StatsBatch) bool {
	err := r.report(b, r.now().Sub(b.At))
	if err == nil {
		return true
	}
	if errors.Is(err, ErrStatsUnsupported) {
		r.sendLegacy(b)
		return true
	}
	hlog.Errorf("[forward] report stats failed, batch: %s, ports: %d, err: %v", b.ID, len(b.Ports), err)
	return false
}

// sendLegacy 按端口调用旧接口；失败的端口把增量加回计数器，留到下个周期（与旧版行为一致）。
func (r *statsReporter) sendLegacy(b *StatsBatch) {
	for _, p := range b.Ports {
		n := p.Bytes()
		if n == 0 {
			continue
		}
		if r.legacy == nil {
			StatsOf(p.Port).restore(p)
			continue
		}
		if err := r.legacy(p.Port, n); err != nil {
			StatsOf(p.Port).restore(p)
			hlog.Errorf("[forward] report traffic failed, port: %d, traffic: %d, err: %v", p.Port, n, err)
		}
	}
}
