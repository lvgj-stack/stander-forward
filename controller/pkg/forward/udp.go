package forward

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

const (
	// UDP 会话空闲多久后回收
	udpIdleTimeout = 30 * time.Second
	// 每个会话等待写往上游的数据报队列长度，满了丢弃（UDP 语义）
	udpQueueSize = 128
	// 单个会话 / 隧道的收包缓冲区。大于它的数据报会被截断：实际网络上超过 16KB 的 UDP 包极少见
	// （gost 入口默认只有 4KB），换来大量会话时的内存占用降为 1/4。
	udpBufSize = 16 * 1024
	// 监听 socket 的收发缓冲区，突发流量时少丢包（实际值受内核 rmem_max / wmem_max 限制）
	udpSocketBuffer = 4 << 20
)

// pktPool 存放排队中的数据报，写出后归还。
var pktPool = sync.Pool{
	New: func() any {
		b := make([]byte, udpBufSize)
		return &b
	},
}

type packet struct {
	bp   *[]byte // 来自 pktPool，为 nil 时 data 是单独分配的大包
	data []byte
}

func (p packet) free() {
	if p.bp != nil {
		pktPool.Put(p.bp)
	}
}

// UDPService 是规则入口的 UDP 端口转发（参考 gost 的 udp listener）：
// 按客户端地址建立会话，每个会话经 Upstream（直连 / relay 隧道）连到目标，空闲超时后回收。
// 直连会话建好后，读循环直接把数据报写给上游，不经过队列和额外的协程切换。
type UDPService struct {
	pc       *net.UDPConn
	upstream Upstream
	target   string
	idle     time.Duration
	stats    *PortStats
	ctx      context.Context
	cancel   context.CancelFunc

	mu       sync.Mutex
	sessions map[netip.AddrPort]*udpSession
	closed   bool
}

// ListenUDP 在 addr 上启动 UDP 转发，监听失败时同步返回错误。
// stats 非空时统计上 / 下行字节、当前会话数与会话连接上游的结果和耗时。
func ListenUDP(addr string, upstream Upstream, target string, stats *PortStats) (*UDPService, error) {
	return listenUDP(addr, upstream, target, udpIdleTimeout, stats)
}

func listenUDP(addr string, upstream Upstream, target string, idle time.Duration, stats *PortStats) (*UDPService, error) {
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	pc, err := net.ListenUDP("udp", ua)
	if err != nil {
		return nil, err
	}
	_ = pc.SetReadBuffer(udpSocketBuffer)
	_ = pc.SetWriteBuffer(udpSocketBuffer)
	ctx, cancel := context.WithCancel(context.Background())
	s := &UDPService{
		pc:       pc,
		upstream: upstream,
		target:   target,
		idle:     idle,
		stats:    stats,
		ctx:      ctx,
		cancel:   cancel,
		sessions: map[netip.AddrPort]*udpSession{},
	}
	hlog.Infof("[forward] udp %s -> %s via %v", pc.LocalAddr(), target, upstreamName(upstream))
	go s.readLoop()
	go s.reapLoop()
	return s, nil
}

func (s *UDPService) Addr() net.Addr { return s.pc.LocalAddr() }

// Close 停止监听并关闭所有会话。
func (s *UDPService) Close() error {
	s.mu.Lock()
	s.closed = true
	all := make([]*udpSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		all = append(all, sess)
	}
	s.mu.Unlock()

	s.cancel()
	err := s.pc.Close()
	for _, sess := range all {
		sess.close()
	}
	return err
}

func (s *UDPService) sessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *UDPService) readLoop() {
	buf := make([]byte, maxDatagram)
	for {
		// AddrPort 是值类型：收包、查会话都不分配内存
		n, client, err := s.pc.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		sess := s.session(client)
		if sess == nil {
			return
		}
		sess.touch()
		if up := sess.fast.Load(); up != nil {
			if _, err := up.Write(buf[:n]); err == nil {
				s.stats.AddUDP(int64(n), 0)
			}
			continue
		}
		var p packet
		if n <= udpBufSize {
			p.bp = pktPool.Get().(*[]byte)
			p.data = (*p.bp)[:n]
		} else {
			p.data = make([]byte, n)
		}
		copy(p.data, buf[:n])
		select {
		case sess.in <- p:
		default:
			p.free()
		}
	}
}

// session 取出或新建客户端会话；服务已关闭时返回 nil。
func (s *UDPService) session(client netip.AddrPort) *udpSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if sess := s.sessions[client]; sess != nil {
		return sess
	}
	sess := &udpSession{
		svc:    s,
		client: client,
		in:     make(chan packet, udpQueueSize),
		done:   make(chan struct{}),
	}
	sess.touch()
	s.sessions[client] = sess
	s.stats.AddUDPSessions(1)
	go sess.run()
	return sess
}

func (s *UDPService) removeSession(sess *udpSession) {
	s.mu.Lock()
	if s.sessions[sess.client] == sess {
		delete(s.sessions, sess.client)
	}
	s.mu.Unlock()
}

func (s *UDPService) reapLoop() {
	interval := s.idle / 3
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			var expired []*udpSession
			s.mu.Lock()
			for _, sess := range s.sessions {
				if now.Sub(time.Unix(0, sess.lastActive.Load())) > s.idle {
					expired = append(expired, sess)
				}
			}
			s.mu.Unlock()
			for _, sess := range expired {
				sess.close()
			}
		}
	}
}

type udpSession struct {
	svc        *UDPService
	client     netip.AddrPort
	in         chan packet
	lastActive atomic.Int64 // unix nano
	// 直连上游：建好后读循环直接写，跳过队列
	fast atomic.Pointer[net.UDPConn]

	once sync.Once
	done chan struct{}
	mu   sync.Mutex
	up   net.Conn
}

func (sess *udpSession) touch() { sess.lastActive.Store(time.Now().UnixNano()) }

// run 拨号上游后把排队的数据报写过去；拨号期间到达的数据报在队列里等待。
func (sess *udpSession) run() {
	defer sess.close()
	defer sess.drop()
	s := sess.svc
	start := time.Now()
	up, err := s.upstream.Dial(s.ctx, "udp", s.target)
	s.stats.Dialed(time.Since(start), err)
	if err != nil {
		hlog.Warnf("[forward] udp %s: connect %s via %v for %s failed: %v", s.pc.LocalAddr(), s.target, upstreamName(s.upstream), sess.client, err)
		return
	}
	if !sess.setUp(up) {
		return
	}
	go sess.readUpstream(up)

	write := func(p packet) bool {
		n, err := up.Write(p.data)
		p.free()
		if err != nil {
			return false
		}
		s.stats.AddUDP(int64(n), 0)
		return true
	}
	if uc, ok := up.(*net.UDPConn); ok {
		// 先写完拨号期间排队的包，再切到读循环直写，尽量保持会话开头的包序
		for drained := false; !drained; {
			select {
			case p := <-sess.in:
				if !write(p) {
					return
				}
			default:
				drained = true
			}
		}
		sess.fast.Store(uc)
	}
	for {
		select {
		case <-sess.done:
			return
		case p := <-sess.in:
			if !write(p) {
				return
			}
		}
	}
}

// drop 归还会话结束时还在排队的数据报。
func (sess *udpSession) drop() {
	for {
		select {
		case p := <-sess.in:
			p.free()
		default:
			return
		}
	}
}

func (sess *udpSession) readUpstream(up net.Conn) {
	defer sess.close()
	buf := make([]byte, udpBufSize)
	for {
		n, err := up.Read(buf)
		if err != nil {
			return
		}
		sess.touch()
		if _, err := sess.svc.pc.WriteToUDPAddrPort(buf[:n], sess.client); err != nil {
			return
		}
		sess.svc.stats.AddUDP(0, int64(n))
	}
}

// setUp 记录上游连接；会话已关闭时直接关掉它并返回 false。
func (sess *udpSession) setUp(up net.Conn) bool {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	select {
	case <-sess.done:
		_ = up.Close()
		return false
	default:
	}
	sess.up = up
	return true
}

func (sess *udpSession) close() {
	sess.once.Do(func() {
		sess.mu.Lock()
		close(sess.done)
		up := sess.up
		sess.mu.Unlock()
		sess.svc.removeSession(sess)
		sess.svc.stats.AddUDPSessions(-1)
		if up != nil {
			_ = up.Close()
		}
	})
}
