package forward

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// TrafficReporter 上报某个规则端口在一个周期内的流量（字节）。
type TrafficReporter func(port int32, traffic int64) error

// 按规则端口累加的流量。端口数量有限，计数器不删除，规则在同一端口重建时继续使用。
var traffic sync.Map // int32 -> *atomic.Int64

// TrafficCounter 返回规则端口的流量计数函数，交给 ListenTCP 统计入口连接的双向字节数。
func TrafficCounter(port int32) func(int64) {
	v, _ := traffic.LoadOrStore(port, new(atomic.Int64))
	c := v.(*atomic.Int64)
	return func(n int64) { c.Add(n) }
}

// StartTrafficReporter 启动唯一的流量上报协程：每个周期把各端口的增量上报一次，
// 上报失败的流量加回计数器，留到下个周期。返回的函数用于停止上报。
func StartTrafficReporter(period time.Duration, report TrafficReporter) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(period)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				flushTraffic(report)
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

func flushTraffic(report TrafficReporter) {
	traffic.Range(func(k, v any) bool {
		port, c := k.(int32), v.(*atomic.Int64)
		n := c.Swap(0)
		if n == 0 {
			return true
		}
		if err := report(port, n); err != nil {
			c.Add(n)
			hlog.Errorf("[forward] report traffic failed, port: %d, traffic: %d, err: %v", port, n, err)
		}
		return true
	})
}
