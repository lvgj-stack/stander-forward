package gost

import (
	"context"
	"strconv"
	"strings"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/go-gost/core/observer"
	xstats "github.com/go-gost/x/observer/stats"
)

// TrafficReporter 上报某个规则端口在一个统计周期内的流量（字节）。
type TrafficReporter func(port int32, traffic int64) error

// trafficObserver 直接在进程内接收 gost 服务的统计事件，
// 取代原来 gost 通过 HTTP observer 插件回调 agent 的 /api/v1/data?Action=ObserverNetworkTraffic。
type trafficObserver struct {
	reporter TrafficReporter
}

func (o *trafficObserver) Observe(_ context.Context, events []observer.Event, _ ...observer.Option) error {
	if o.reporter == nil {
		return nil
	}
	for _, e := range events {
		ev, ok := e.(xstats.StatsEvent)
		if !ok {
			continue
		}
		// 与原来的计费口径一致：只按规则的 TCP 服务（tcp-<port>）计流量，UDP 服务与中转链路服务不计
		if !strings.HasPrefix(ev.Service, "tcp-") {
			continue
		}
		traffic := int64(ev.InputBytes + ev.OutputBytes)
		if traffic == 0 {
			continue
		}
		port, err := strconv.Atoi(strings.TrimPrefix(ev.Service, "tcp-"))
		if err != nil {
			continue
		}
		if err := o.reporter(int32(port), traffic); err != nil {
			hlog.Errorf("[gost] report traffic failed, service: %s, traffic: %d, err: %v", ev.Service, traffic, err)
			// 返回错误后 gost 会保留这批事件，下个周期重试
			return err
		}
	}
	return nil
}
