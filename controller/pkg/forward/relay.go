package forward

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
	"github.com/go-gost/relay"
)

// relay 隧道与 gost 的 relay 协议（github.com/go-gost/relay）在线上完全一致，
// 因此原生实现的入口 / 中转节点可以和内置 gost（--enable-gost）的节点互相连通：
//
//	请求：VER(1)=0x01 | CMD(1)=CONNECT[|FUDP] | FEALEN(2) | FEATURES（AddrFeature 目标地址 [+ NetworkFeature UDP]）
//	响应：VER(1)=0x01 | STATUS(1)           | FEALEN(2) | FEATURES
//	UDP ：隧道内每个数据报为 LEN(2，大端) | DATA，双向相同。
//
// 中转服务端另外兼容旧版原生实现的明文协议：首行 "<host:port>\n"，之后是原始数据，无响应。

const (
	// 拨号目标 / 中转节点（含 TLS 握手）的超时
	dialTimeout = 10 * time.Second
	// 中转服务端读完请求头（含 TLS 握手）的超时
	handshakeTimeout = 30 * time.Second
	// 旧协议地址行的最大长度
	maxLegacyLine = 4096
	// UDP 数据报最大长度（隧道内长度字段 2 字节）
	maxDatagram = math.MaxUint16
)

// Upstream 建立到目标的连接：直连，或经 relay 隧道。
type Upstream interface {
	Dial(ctx context.Context, network, target string) (net.Conn, error)
}

// Direct 直连目标。
type Direct struct{}

func (Direct) Dial(ctx context.Context, network, target string) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	return d.DialContext(ctx, network, target)
}

// RelayDialer 经 relay 隧道连接目标，对端是 RelayServer 或 gost 的 relay 服务。TLS 为 nil 时隧道走明文 TCP。
// 用 NewRelayDialer 创建时带预建连接池；直接构造的零值池不预建，每次现场建连。
type RelayDialer struct {
	Addr string
	TLS  *tls.Config

	pool      *relayPool
	closeOnce sync.Once
}

func (d *RelayDialer) String() string {
	if d.TLS != nil {
		return "relay+tls://" + d.Addr
	}
	return "relay+tcp://" + d.Addr
}

func (d *RelayDialer) Dial(ctx context.Context, network, target string) (net.Conn, error) {
	udp := false
	switch network {
	case "tcp", "tcp4", "tcp6":
	case "udp", "udp4", "udp6":
		udp = true
	default:
		return nil, fmt.Errorf("relay: unsupported network %s", network)
	}
	hdr, err := relayRequest(udp, target)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	var conn net.Conn
	if d.pool != nil {
		conn, err = d.pool.get(ctx)
	} else {
		conn, _, err = dialTransport(ctx, d.Addr, d.TLS)
	}
	if err != nil {
		return nil, err
	}

	// 请求头立即发出、不等响应：客户端先说话的协议不多一个 RTT；服务端先说话的协议（MySQL / SMTP 等）
	// 也不会像 gost 默认的 nodelay=false 那样因为请求头等着和第一包数据一起发而卡住。响应在第一次 Read 时读取。
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetWriteDeadline(deadline)
	}
	if _, err := conn.Write(hdr); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("write relay request to %s: %w", d.Addr, err)
	}
	_ = conn.SetWriteDeadline(time.Time{})

	rc := &relayConn{Conn: conn}
	if udp {
		return &relayPacketConn{relayConn: rc}, nil
	}
	return rc, nil
}

func relayRequest(udp bool, target string) ([]byte, error) {
	req := relay.Request{Version: relay.Version1, Cmd: relay.CmdConnect}
	if udp {
		// FUDP 标志与 NetworkFeature 同时带上，与 gost 客户端一致，新旧 gost 服务端都能识别
		req.Cmd |= relay.FUDP
		req.Features = append(req.Features, &relay.NetworkFeature{Network: relay.NetworkUDP})
	}
	af := &relay.AddrFeature{}
	if err := af.ParseFrom(target); err != nil {
		return nil, err
	}
	if af.Port == 0 {
		return nil, fmt.Errorf("relay: invalid target address %q", target)
	}
	req.Features = append(req.Features, af)
	var buf bytes.Buffer
	if _, err := req.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// relayConn 是隧道内的 TCP 连接，第一次 Read 前先读取并校验服务端响应。
type relayConn struct {
	net.Conn
	once sync.Once
	err  error
}

func (c *relayConn) readResponse() error {
	c.once.Do(func() {
		var resp relay.Response
		if _, err := resp.ReadFrom(c.Conn); err != nil {
			c.err = fmt.Errorf("read relay response: %w", err)
			return
		}
		if resp.Status != relay.StatusOK {
			c.err = fmt.Errorf("relay refused, status %d", resp.Status)
		}
	})
	return c.err
}

func (c *relayConn) Read(b []byte) (int, error) {
	if err := c.readResponse(); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

func (c *relayConn) CloseWrite() error { return closeWrite(c.Conn) }

// relayPacketConn 是隧道内的 UDP「连接」：每次 Read / Write 对应一个数据报。
type relayPacketConn struct {
	*relayConn
	wmu sync.Mutex
}

func (c *relayPacketConn) Read(b []byte) (int, error) {
	if err := c.readResponse(); err != nil {
		return 0, err
	}
	return readFrame(c.Conn, b)
}

func (c *relayPacketConn) Write(b []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := writeFrame(c.Conn, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// readFrame 读取一个 LEN(2) | DATA 数据报；b 放不下时截断（与 UDP 语义一致）。
func readFrame(r io.Reader, b []byte) (int, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, err
	}
	n := int(binary.BigEndian.Uint16(h[:]))
	if n <= len(b) {
		return io.ReadFull(r, b[:n])
	}
	if _, err := io.ReadFull(r, b); err != nil {
		return 0, err
	}
	if _, err := io.CopyN(io.Discard, r, int64(n-len(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

var framePool = sync.Pool{
	New: func() any {
		b := make([]byte, 2+udpBufSize)
		return &b
	},
}

// writeFrame 用一次 Write 发出 LEN(2) | DATA，避免 TLS 下拆成两个记录。
func writeFrame(w io.Writer, b []byte) error {
	if len(b) > maxDatagram {
		return fmt.Errorf("datagram too large: %d bytes", len(b))
	}
	var buf []byte
	if len(b) <= udpBufSize {
		bp := framePool.Get().(*[]byte)
		defer framePool.Put(bp)
		buf = (*bp)[:2+len(b)]
	} else {
		buf = make([]byte, 2+len(b))
	}
	binary.BigEndian.PutUint16(buf, uint16(len(b)))
	copy(buf[2:], b)
	_, err := w.Write(buf)
	return err
}

// RelayServer 是中转节点上的 relay 服务端（TLS 配置为 nil 时为明文 TCP）。
type RelayServer struct {
	ln    net.Listener
	conns connSet
}

// ListenRelay 在 addr 上启动 relay 服务端，监听失败时同步返回错误。
func ListenRelay(addr string, tlsCfg *tls.Config) (*RelayServer, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if tlsCfg != nil {
		ln = tls.NewListener(ln, tlsCfg)
	}
	s := &RelayServer{ln: ln}
	hlog.Infof("[forward] relay server listening on %s, tls: %v", ln.Addr(), tlsCfg != nil)
	go serve(ln, &s.conns, s.handle)
	return s, nil
}

func (s *RelayServer) Addr() net.Addr { return s.ln.Addr() }

// Close 停止监听并断开所有隧道。
func (s *RelayServer) Close() error {
	err := s.ln.Close()
	s.conns.closeAll()
	return err
}

func (s *RelayServer) handle(conn net.Conn) {
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	br := bufio.NewReaderSize(conn, maxLegacyLine)
	first, err := br.Peek(1) // TLS 监听时这里完成握手
	if err != nil {
		if !errors.Is(err, io.EOF) {
			hlog.Warnf("[forward] relay %s: read request from %s failed: %v", s.ln.Addr(), conn.RemoteAddr(), err)
		}
		return
	}
	// 请求头之后已经读进缓冲区的数据随 bufConn 一起转发给目标
	cc := &bufConn{Conn: conn, r: br}
	if first[0] == relay.Version1 {
		s.handleRelay(cc)
	} else {
		s.handleLegacy(cc, br)
	}
}

func (s *RelayServer) handleRelay(conn *bufConn) {
	var req relay.Request
	if _, err := req.ReadFrom(conn); err != nil {
		hlog.Warnf("[forward] relay %s: bad request from %s: %v", s.ln.Addr(), conn.RemoteAddr(), err)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	resp := relay.Response{Version: relay.Version1, Status: relay.StatusOK}
	network, address := "tcp", ""
	for _, f := range req.Features {
		switch f := f.(type) {
		case *relay.AddrFeature:
			address = net.JoinHostPort(f.Host, strconv.Itoa(int(f.Port)))
		case *relay.NetworkFeature:
			switch f.Network {
			case relay.NetworkTCP:
			case relay.NetworkUDP:
				network = "udp"
			default:
				network = f.Network.String()
			}
		}
	}
	if req.Cmd&relay.FUDP == relay.FUDP {
		network = "udp"
	}
	cmd := req.Cmd & relay.CmdMask
	if (cmd != 0 && cmd != relay.CmdConnect) || address == "" || (network != "tcp" && network != "udp") {
		resp.Status = relay.StatusBadRequest
		_, _ = resp.WriteTo(conn)
		hlog.Warnf("[forward] relay %s: unsupported request from %s, cmd %d, network %s, address %q",
			s.ln.Addr(), conn.RemoteAddr(), req.Cmd, network, address)
		return
	}

	target, err := net.DialTimeout(network, address, dialTimeout)
	if err != nil {
		resp.Status = relay.StatusNetworkUnreachable
		_, _ = resp.WriteTo(conn)
		hlog.Warnf("[forward] relay %s: dial %s/%s failed: %v", s.ln.Addr(), address, network, err)
		return
	}
	defer target.Close()
	if _, err := resp.WriteTo(conn); err != nil {
		return
	}
	hlog.Debugf("[forward] relay %s: %s <-> %s/%s", s.ln.Addr(), conn.RemoteAddr(), address, network)
	if network == "udp" {
		relayUDP(conn, target)
		return
	}
	pipe(conn, target, nil, nil)
}

// handleLegacy 处理旧版原生实现的明文中转协议：首行目标地址，之后是原始数据。
func (s *RelayServer) handleLegacy(conn *bufConn, br *bufio.Reader) {
	line, err := br.ReadSlice('\n')
	if err != nil {
		hlog.Warnf("[forward] relay %s: bad legacy request from %s: %v", s.ln.Addr(), conn.RemoteAddr(), err)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	address := strings.TrimSpace(string(line))
	target, err := net.DialTimeout("tcp", address, dialTimeout)
	if err != nil {
		hlog.Warnf("[forward] relay %s: dial %s failed: %v", s.ln.Addr(), address, err)
		return
	}
	hlog.Debugf("[forward] relay %s (legacy): %s <-> %s", s.ln.Addr(), conn.RemoteAddr(), address)
	pipe(conn, target, nil, nil)
}

// relayUDP 在隧道（分帧）与目标 UDP 之间转发数据报，任一方向结束即关闭两端。
func relayUDP(tunnel net.Conn, target net.Conn) {
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = tunnel.Close()
			_ = target.Close()
		})
	}
	go func() {
		defer stop()
		buf := make([]byte, udpBufSize)
		for {
			n, err := readFrame(tunnel, buf)
			if err != nil {
				return
			}
			if _, err := target.Write(buf[:n]); err != nil {
				return
			}
		}
	}()
	defer stop()
	buf := make([]byte, udpBufSize)
	for {
		n, err := target.Read(buf)
		if err != nil {
			return
		}
		if err := writeFrame(tunnel, buf[:n]); err != nil {
			return
		}
	}
}

// bufConn 从 bufio.Reader 读取，保证请求头之后已缓冲的数据不丢失。
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func (c *bufConn) CloseWrite() error { return closeWrite(c.Conn) }
