package forward

import (
	"context"
	"net"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// TCPService 是规则入口的 TCP 端口转发：每个连接经 Upstream（直连 / relay 隧道）连到目标后双向转发。
type TCPService struct {
	ln       net.Listener
	upstream Upstream
	target   string
	stats    *PortStats
	up, down func(int64)
	ctx      context.Context
	cancel   context.CancelFunc
	conns    connSet
}

// ListenTCP 在 addr 上启动 TCP 转发，监听失败时同步返回错误。
// stats 非空时统计上 / 下行字节、新建 / 活跃连接与连接上游的结果和耗时。
func ListenTCP(addr string, upstream Upstream, target string, stats *PortStats) (*TCPService, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &TCPService{ln: ln, upstream: upstream, target: target, stats: stats, ctx: ctx, cancel: cancel}
	s.up, s.down = stats.tcpCounters()
	hlog.Infof("[forward] tcp %s -> %s via %v", ln.Addr(), target, upstreamName(upstream))
	go serve(ln, &s.conns, s.handle)
	return s, nil
}

func (s *TCPService) Addr() net.Addr { return s.ln.Addr() }

// Close 停止监听并断开该端口上的所有连接。
func (s *TCPService) Close() error {
	s.cancel()
	err := s.ln.Close()
	s.conns.closeAll()
	return err
}

func (s *TCPService) handle(conn net.Conn) {
	defer conn.Close()
	s.stats.AddConns(1)
	s.stats.AddActive(1)
	defer s.stats.AddActive(-1)
	start := time.Now()
	up, err := s.upstream.Dial(s.ctx, "tcp", s.target)
	s.stats.Dialed(time.Since(start), err)
	if err != nil {
		hlog.Warnf("[forward] tcp %s: connect %s via %v failed: %v", s.ln.Addr(), s.target, upstreamName(s.upstream), err)
		return
	}
	if !s.conns.add(up) {
		_ = up.Close()
		return
	}
	defer s.conns.remove(up)
	pipe(conn, up, s.up, s.down)
}

func upstreamName(u Upstream) any {
	if _, ok := u.(Direct); ok {
		return "direct"
	}
	return u
}
