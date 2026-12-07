package gost

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/go-gost/core/observer"
	xstats "github.com/go-gost/x/observer/stats"
)

// PortStats 是规则端口的统计（由 agent 注入 forward.StatsOf），gost 服务的统计事件汇入这里，
// 与原生转发共用同一个上报器（spec 0011）。
type PortStats interface {
	AddTCP(up, down int64)
	AddUDP(up, down int64)
	AddConns(n int64)
	AddDialFails(n int64)
	SetActive(n int64)
	SetUDPSessions(n int64)
}

// StatsFunc 返回规则端口的统计。
type StatsFunc func(port int32) PortStats

// trafficObserver 直接在进程内接收 gost 服务的统计事件。
// 只统计规则的 TCP / UDP 服务（tcp-<port> / udp-<port>），中转链路服务不计。
// gost 的 Input / Output 是服务端连接的读 / 写，即上行 / 下行；服务开启了 resetTraffic，字节数是增量；
// TotalConns / TotalErrs 是累计值，这里按服务记住上次的值求差。
type trafficObserver struct {
	stats StatsFunc

	mu   sync.Mutex
	last map[string]totals
}

type totals struct{ conns, errs uint64 }

func newTrafficObserver(stats StatsFunc) *trafficObserver {
	return &trafficObserver{stats: stats, last: map[string]totals{}}
}

func (o *trafficObserver) Observe(_ context.Context, events []observer.Event, _ ...observer.Option) error {
	if o.stats == nil {
		return nil
	}
	for _, e := range events {
		ev, ok := e.(xstats.StatsEvent)
		if !ok {
			continue
		}
		o.observe(ev)
	}
	return nil
}

func (o *trafficObserver) observe(ev xstats.StatsEvent) {
	udp := false
	var portStr string
	switch {
	case strings.HasPrefix(ev.Service, "tcp-"):
		portStr = strings.TrimPrefix(ev.Service, "tcp-")
	case strings.HasPrefix(ev.Service, "udp-"):
		portStr, udp = strings.TrimPrefix(ev.Service, "udp-"), true
	default:
		return
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return
	}
	conns, errs := o.delta(ev.Service, ev.TotalConns, ev.TotalErrs)
	st := o.stats(int32(port))
	st.AddDialFails(int64(errs))
	if udp {
		st.AddUDP(int64(ev.InputBytes), int64(ev.OutputBytes))
		st.SetUDPSessions(int64(ev.CurrentConns))
		return
	}
	st.AddTCP(int64(ev.InputBytes), int64(ev.OutputBytes))
	st.AddConns(int64(conns))
	st.SetActive(int64(ev.CurrentConns))
}

// delta 返回累计值相对上次的增量；累计值变小说明服务被重建，按从 0 开始计。
func (o *trafficObserver) delta(service string, conns, errs uint64) (dConns, dErrs uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	prev := o.last[service]
	o.last[service] = totals{conns: conns, errs: errs}
	if conns >= prev.conns {
		dConns = conns - prev.conns
	} else {
		dConns = conns
	}
	if errs >= prev.errs {
		dErrs = errs - prev.errs
	} else {
		dErrs = errs
	}
	return
}

// forget 在服务删除时清掉累计值，避免同名服务重建后少算。
func (o *trafficObserver) forget(service string) {
	o.mu.Lock()
	delete(o.last, service)
	o.mu.Unlock()
}
