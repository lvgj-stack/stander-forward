package service

// 节点页实时状态流（spec 0016）：GET /stream/node-status?ids=…
// agent 经常驻 WebSocket 推送的状态优先（Source=live），取不到时用上报数据（Source=report）。

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/agentlink"
	"github.com/Mr-LvGJ/stander/pkg/console"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/Mr-LvGJ/stander/pkg/sse"
)

const (
	sourceLive   = "live"
	sourceReport = "report"

	liveNotConnected = "not-connected" // agent 没有建立实时连接（旧版本、离线、网关未放行）
	liveNoData       = "no-data"       // agent 已连接，但没有按要求推送

	streamMaxIDs  = 100
	streamRefresh = 15 * time.Second // 刷新上报数据 / 保活
	liveWait      = 3 * time.Second  // agent 在线但还没推送时，最多等这么久再退回上报数据
	liveFresh     = 15 * time.Second // 订阅开始时可直接使用的最近推送
	liveStale     = 20 * time.Second // 实时状态超过该时长没有更新则退回上报数据

	eventStatus = "status"
)

// ConsoleStreams 是控制台的 SSE 流（console.Options.Streams）。
func ConsoleStreams() map[string]console.StreamFunc {
	return map[string]console.StreamFunc{"node-status": nodeStatusStream, "assistant": assistantStream}
}

func nodeStatusStream(ctx context.Context, c *app.RequestContext, w *sse.Writer) error {
	visible, err := visibleNodeIDs(ctx, callerOf(c))
	if err != nil {
		return err
	}
	ids := streamIDs(parseStreamIDs(c.Query("ids")), visible)
	s := nodeStream{live: hubSource{agentHub}, reported: reportedNodeStatus}
	return s.run(ctx, ids, w)
}

// parseStreamIDs 解析逗号分隔的节点 ID：忽略非法值，去重，保持顺序，最多 streamMaxIDs 个。
func parseStreamIDs(s string) []int64 {
	var out []int64
	seen := map[int64]bool{}
	for _, f := range strings.Split(s, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64)
		if err != nil || id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == streamMaxIDs {
			break
		}
	}
	return out
}

// streamIDs 返回要推送的节点：want 中调用者可见的节点；want 为空时为全部可见节点（按 ID 排序，最多 streamMaxIDs 个）。
func streamIDs(want, visible []int64) []int64 {
	if len(want) == 0 {
		out := append([]int64(nil), visible...)
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		if len(out) > streamMaxIDs {
			out = out[:streamMaxIDs]
		}
		return out
	}
	ok := make(map[int64]bool, len(visible))
	for _, id := range visible {
		ok[id] = true
	}
	var out []int64
	for _, id := range want {
		if ok[id] {
			out = append(out, id)
		}
	}
	return out
}

// liveSource 是实时状态来源（agentlink.Hub），测试时替换。
type liveSource interface {
	subscribe(ids []int64) (<-chan agentlink.Event, func())
	latest(id int64) (st *agentlink.Status, at time.Time, connected bool)
}

type hubSource struct{ h *agentlink.Hub }

func (s hubSource) subscribe(ids []int64) (<-chan agentlink.Event, func()) {
	sub := s.h.Subscribe(ids)
	return sub.C, sub.Close
}

func (s hubSource) latest(id int64) (*agentlink.Status, time.Time, bool) { return s.h.Latest(id) }

type eventSink interface {
	Event(name string, data any) error
	Comment(text string) error
}

// nodeStream 是一条节点状态流的主循环。时间相关的依赖可注入，便于单测。
type nodeStream struct {
	live     liveSource
	reported func(ctx context.Context, ids []int64) (map[int64]resp.NodeStatusVO, error)
	now      func() time.Time
	after    func(time.Duration) <-chan time.Time
	ticker   func(time.Duration) (<-chan time.Time, func())
}

func (s *nodeStream) defaults() {
	if s.now == nil {
		s.now = time.Now
	}
	if s.after == nil {
		s.after = time.After
	}
	if s.ticker == nil {
		s.ticker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
}

// run 推送 ids 中各节点的状态，直到 ctx 结束（返回 nil）或写失败（客户端断开）。
//  1. 订阅后：有新鲜推送的节点立即推 live；agent 在线但没有推送的等待 liveWait；不在线的推 report。
//  2. agent 每推一次转发一次；断开时改推 report。
//  3. 每 streamRefresh 刷新上报数据，对非 live（含 liveStale 未更新）的节点推 report；本轮没有事件时发注释保活。
func (s nodeStream) run(ctx context.Context, ids []int64, w eventSink) error {
	s.defaults()
	events, cancel := s.live.subscribe(ids)
	defer cancel()

	rep, err := s.reported(ctx, ids)
	if err != nil {
		return err
	}
	liveAt := map[int64]time.Time{} // 当前按 live 展示的节点 → 最近推送时间
	pending := map[int64]bool{}     // agent 在线、等待首次推送的节点
	sendLive := func(id int64, st *agentlink.Status, at time.Time) error {
		liveAt[id] = at
		delete(pending, id)
		return w.Event(eventStatus, liveVO(id, st, rep[id]))
	}
	sendReport := func(id int64, reason string) error {
		delete(liveAt, id)
		delete(pending, id)
		return w.Event(eventStatus, reportVO(id, rep[id], reason))
	}

	now := s.now()
	for _, id := range ids {
		st, at, connected := s.live.latest(id)
		switch {
		case st != nil && now.Sub(at) < liveFresh:
			err = sendLive(id, st, at)
		case connected:
			pending[id] = true
		default:
			err = sendReport(id, liveNotConnected)
		}
		if err != nil {
			return err
		}
	}
	var waitC <-chan time.Time
	if len(pending) > 0 {
		waitC = s.after(liveWait)
	}
	tick, stopTick := s.ticker(streamRefresh)
	defer stopTick()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev := <-events:
			if ev.Status != nil {
				err = sendLive(ev.NodeID, ev.Status, ev.At)
			} else {
				err = sendReport(ev.NodeID, liveNotConnected)
			}
		case <-waitC:
			waitC = nil
			for _, id := range ids {
				if pending[id] {
					if err = sendReport(id, liveNoData); err != nil {
						break
					}
				}
			}
		case <-tick:
			if r, rerr := s.reported(ctx, ids); rerr == nil {
				rep = r
			} else {
				hlog.Warnf("[stream] refresh node status: %v", rerr)
			}
			now, sent := s.now(), false
			for _, id := range ids {
				if at, ok := liveAt[id]; pending[id] || (ok && now.Sub(at) <= liveStale) {
					continue
				}
				reason := liveNotConnected
				if _, _, connected := s.live.latest(id); connected {
					reason = liveNoData
				}
				if err = sendReport(id, reason); err != nil {
					break
				}
				sent = true
			}
			if err == nil && !sent {
				err = w.Comment("ping")
			}
		}
		if err != nil {
			return err
		}
	}
}

func liveVO(id int64, st *agentlink.Status, rep resp.NodeStatusVO) resp.NodeStatusVO {
	return resp.NodeStatusVO{
		NodeId: id, Status: "online", Source: sourceLive, LastReportAt: rep.LastReportAt, AgentVersion: st.AgentVersion,
		AgentUptime: st.Uptime, CPUs: st.CPUs, CPUPercent: st.CPUPercent, Load1: st.Load1,
		MemTotal: st.MemTotal, MemUsed: st.MemUsed, RxRate: st.RxRate, TxRate: st.TxRate,
		ActiveConns: st.ActiveConns, UDPSessions: st.UDPSessions, Goroutines: st.Goroutines,
	}
}

func reportVO(id int64, rep resp.NodeStatusVO, reason string) resp.NodeStatusVO {
	if rep.NodeId == 0 { // 没有查到（不应发生）：按从未上报处理
		rep = resp.NodeStatusVO{NodeId: id, Status: nodeStatusOf(nil, time.Now())}
	}
	rep.Source, rep.LiveError = sourceReport, reason
	return rep
}
