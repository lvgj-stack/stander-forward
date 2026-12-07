package forward

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

const (
	// halfCloseTimeout 是一个方向结束（半关闭）后，等待另一个方向收尾的时间，与 gost 的 tcpWaitTimeout 一致。
	halfCloseTimeout = 10 * time.Second
	// copyBufSize 是非零拷贝路径（TLS 等）的转发缓冲区大小。每个连接在入口与中转两侧共 4 个方向，各自在阻塞读时
	// 占用一块，空闲长连接的内存主要花在这里；从 tls.Conn 每次最多读出一个 16KB 记录，更大的缓冲区几乎不提升吞吐。
	// 实测（spec 0009 验收记录）16KB 比 64KB 每连接内存 322KB -> 125KB，TLS 单连接吞吐只降约 10%。
	copyBufSize = 16 * 1024
	// spliceChunk 是零拷贝路径每次 ReadFrom 的上限：splice 收到多少转发多少，不影响延迟；
	// 分块只是为了长连接上的流量能及时计数（每个方向最多 spliceChunk 字节待计）。
	spliceChunk = 256 * 1024
)

var copyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, copyBufSize)
		return &b
	},
}

// pipe 在两个连接之间双向转发（参考 gost internal/net.Pipe）：
// 一个方向读到 EOF 后对目标做半关闭（CloseWrite），另一个方向继续转发，最多再等 halfCloseTimeout；
// 两个方向都结束后关闭两端。aToB / bToA 非空时分别统计 a→b、b→a 方向的字节数。
func pipe(a, b net.Conn, aToB, bToA func(int64)) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		copyHalf(a, b, bToA)
	}()
	go func() {
		defer wg.Done()
		copyHalf(b, a, aToB)
	}()
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

func copyHalf(dst, src net.Conn, count func(int64)) {
	_ = transfer(dst, src, count)
	if closeWrite(dst) == nil {
		_ = dst.SetReadDeadline(time.Now().Add(halfCloseTimeout))
	} else {
		_ = dst.Close()
	}
}

// transfer 把 src 的数据写到 dst 直到 EOF。先剥掉本包的包装层（relay 响应、已缓冲的数据先处理掉），
// 两端都是 *net.TCPConn 时用 TCPConn.ReadFrom，在 Linux 上走 splice 零拷贝（直连、明文 TCP 中转）。
func transfer(dst, src net.Conn, count func(int64)) error {
	if count == nil {
		count = func(int64) {}
	}
	w := rawWriter(dst)
	r, err := rawReader(src, w, count)
	if err != nil {
		return err
	}
	if wt, ok := w.(*net.TCPConn); ok {
		if _, ok := r.(*net.TCPConn); ok {
			for {
				n, err := wt.ReadFrom(&io.LimitedReader{R: r, N: spliceChunk})
				if n > 0 {
					count(n)
				}
				if err != nil {
					return err
				}
				if n < spliceChunk { // 未读满说明 src 已 EOF
					return nil
				}
			}
		}
	}

	bp := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(bp)
	buf := *bp
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			count(int64(n))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			return rerr
		}
	}
}

// rawWriter 返回写方向最底层的连接：relay 请求头已在建连时发出，写入不需要再经过包装。
func rawWriter(c net.Conn) io.Writer {
	switch c := c.(type) {
	case *relayConn:
		return c.Conn
	case *bufConn:
		return c.Conn
	}
	return c
}

// rawReader 返回读方向最底层的连接：relayConn 先读掉并校验服务端响应；
// bufConn 先把 bufio 中已缓冲的数据写给 w，之后直接读底层连接。调用方必须是 src 唯一的读者。
func rawReader(c net.Conn, w io.Writer, count func(int64)) (io.Reader, error) {
	switch c := c.(type) {
	case *relayConn:
		if err := c.readResponse(); err != nil {
			return nil, err
		}
		return c.Conn, nil
	case *bufConn:
		if n := c.r.Buffered(); n > 0 {
			b, _ := c.r.Peek(n)
			if _, err := w.Write(b); err != nil {
				return nil, err
			}
			count(int64(n))
			_, _ = c.r.Discard(n)
		}
		return c.Conn, nil
	}
	return c, nil
}

type closeWriter interface {
	CloseWrite() error
}

// closeWrite 对支持半关闭的连接（*net.TCPConn、*tls.Conn 及本包的包装类型）关闭写方向。
func closeWrite(c net.Conn) error {
	if cw, ok := c.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return errors.ErrUnsupported
}

// connSet 记录一个服务上的活跃连接，服务关闭时一并断开。
type connSet struct {
	mu     sync.Mutex
	m      map[io.Closer]struct{}
	closed bool
}

// add 登记连接；服务已关闭时返回 false。
func (s *connSet) add(c io.Closer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.m == nil {
		s.m = map[io.Closer]struct{}{}
	}
	s.m[c] = struct{}{}
	return true
}

func (s *connSet) remove(c io.Closer) {
	s.mu.Lock()
	delete(s.m, c)
	s.mu.Unlock()
}

func (s *connSet) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func (s *connSet) closeAll() {
	s.mu.Lock()
	s.closed = true
	all := make([]io.Closer, 0, len(s.m))
	for c := range s.m {
		all = append(all, c)
	}
	s.m = nil
	s.mu.Unlock()
	for _, c := range all {
		_ = c.Close()
	}
}

// serve 是通用的 Accept 循环：监听关闭时退出，其它错误退避重试；每个连接登记到 conns 后交给 handle。
func serve(ln net.Listener, conns *connSet, handle func(net.Conn)) {
	var delay time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if delay == 0 {
				delay = 5 * time.Millisecond
			} else if delay *= 2; delay > time.Second {
				delay = time.Second
			}
			hlog.Warnf("[forward] accept on %s failed: %v, retrying in %v", ln.Addr(), err, delay)
			time.Sleep(delay)
			continue
		}
		delay = 0
		if !conns.add(conn) {
			_ = conn.Close()
			continue
		}
		go func() {
			defer conns.remove(conn)
			handle(conn)
		}()
	}
}
