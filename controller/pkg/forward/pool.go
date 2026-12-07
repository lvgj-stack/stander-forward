package forward

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/common/hlog"
)

// 到中转节点的预建连接池：relay 协议一条隧道只承载一个连接（与 gost 互通，不做多路复用），
// 新连接如果现场建隧道，要先付出 TCP 握手 + TLS 握手约 2 个 RTT。连接池在有流量时预先建好几条
// 已完成握手、尚未发请求头的连接，新连接拿来即用，建连只剩数据本身的 1 个 RTT。
//
// 预建连接必须在中转端的请求头超时前用掉：gost relay 服务端 15s、原生 RelayServer 30s，取 8s 轮换。
// 只在最近有使用时才保持预热，空闲的规则不会持续向中转节点建连。
const (
	poolSize    = 4
	poolMaxIdle = 8 * time.Second
	poolWarmFor = 60 * time.Second
	poolTick    = time.Second
	poolMaxWait = 30 * time.Second // 预建失败后的最大退避
)

type poolKey struct {
	addr string
	tls  *tls.Config
}

// 经同一中转节点的规则共用一个连接池，按引用计数释放。
var pools = struct {
	sync.Mutex
	m map[poolKey]*relayPool
}{m: map[poolKey]*relayPool{}}

// NewRelayDialer 返回带预建连接池的 RelayDialer（同一中转地址与 TLS 配置共用连接池），不再使用时调用 Close。
func NewRelayDialer(addr string, tlsCfg *tls.Config) *RelayDialer {
	k := poolKey{addr: addr, tls: tlsCfg}
	pools.Lock()
	p := pools.m[k]
	if p == nil {
		p = newRelayPool(k)
		pools.m[k] = p
	}
	p.refs++
	pools.Unlock()
	return &RelayDialer{Addr: addr, TLS: tlsCfg, pool: p}
}

// Close 释放连接池引用，最后一个引用释放时关闭池中的预建连接。
func (d *RelayDialer) Close() error {
	d.closeOnce.Do(func() {
		if d.pool == nil {
			return
		}
		pools.Lock()
		d.pool.refs--
		last := d.pool.refs == 0
		if last {
			delete(pools.m, d.pool.key)
		}
		pools.Unlock()
		if last {
			d.pool.close()
		}
	})
	return nil
}

type idleConn struct {
	conn net.Conn // 已完成 TLS 握手（如有）的连接
	raw  net.Conn // 底层 TCP 连接，用于探活
	born time.Time
}

type relayPool struct {
	key  poolKey
	refs int // 受 pools 锁保护

	mu        sync.Mutex
	idle      []idleConn
	dialing   int
	lastUse   time.Time
	failUntil time.Time
	backoff   time.Duration
	closed    bool
	done      chan struct{}
}

func newRelayPool(k poolKey) *relayPool {
	p := &relayPool{key: k, done: make(chan struct{})}
	go p.maintain()
	return p
}

// get 优先取一条存活的预建连接，没有则现场建连；同时触发补充。
func (p *relayPool) get(ctx context.Context) (net.Conn, error) {
	now := time.Now()
	var (
		conn  net.Conn
		stale []net.Conn
	)
	p.mu.Lock()
	p.lastUse = now
	for len(p.idle) > 0 && conn == nil {
		ic := p.idle[0]
		p.idle = p.idle[1:]
		if now.Sub(ic.born) < poolMaxIdle && alive(ic.raw) {
			conn = ic.conn
		} else {
			stale = append(stale, ic.conn)
		}
	}
	p.mu.Unlock()
	for _, c := range stale {
		_ = c.Close()
	}
	p.fill()
	if conn != nil {
		return conn, nil
	}
	c, _, err := dialTransport(ctx, p.key.addr, p.key.tls)
	return c, err
}

// fill 在预热期内把空闲连接补到 poolSize；最近一次预建失败后按退避等待。
func (p *relayPool) fill() {
	p.mu.Lock()
	now := time.Now()
	if p.closed || now.Sub(p.lastUse) > poolWarmFor || now.Before(p.failUntil) {
		p.mu.Unlock()
		return
	}
	need := poolSize - len(p.idle) - p.dialing
	if need <= 0 {
		p.mu.Unlock()
		return
	}
	p.dialing += need
	p.mu.Unlock()
	for i := 0; i < need; i++ {
		go p.dialOne()
	}
}

func (p *relayPool) dialOne() {
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	conn, raw, err := dialTransport(ctx, p.key.addr, p.key.tls)
	cancel()

	p.mu.Lock()
	p.dialing--
	if err != nil {
		if p.backoff == 0 {
			p.backoff = time.Second
		} else if p.backoff *= 2; p.backoff > poolMaxWait {
			p.backoff = poolMaxWait
		}
		p.failUntil = time.Now().Add(p.backoff)
		backoff := p.backoff
		p.mu.Unlock()
		hlog.Warnf("[forward] prewarm relay %s failed, retry in %v: %v", p.key.addr, backoff, err)
		return
	}
	p.backoff = 0
	if p.closed || time.Since(p.lastUse) > poolWarmFor {
		p.mu.Unlock()
		_ = conn.Close()
		return
	}
	p.idle = append(p.idle, idleConn{conn: conn, raw: raw, born: time.Now()})
	p.mu.Unlock()
}

// maintain 定期淘汰快到期 / 预热期已过的空闲连接，并补充新的。
func (p *relayPool) maintain() {
	t := time.NewTicker(poolTick)
	defer t.Stop()
	for {
		select {
		case <-p.done:
			return
		case now := <-t.C:
			var stale []net.Conn
			p.mu.Lock()
			keep := p.idle[:0]
			for _, ic := range p.idle {
				if now.Sub(ic.born) >= poolMaxIdle || now.Sub(p.lastUse) > poolWarmFor {
					stale = append(stale, ic.conn)
				} else {
					keep = append(keep, ic)
				}
			}
			p.idle = keep
			p.mu.Unlock()
			for _, c := range stale {
				_ = c.Close()
			}
			p.fill()
		}
	}
}

func (p *relayPool) idleCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.idle)
}

func (p *relayPool) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	close(p.done)
	for _, ic := range idle {
		_ = ic.conn.Close()
	}
}

// dialTransport 建立到中转节点的 TCP 连接并完成 TLS 握手（tlsCfg 非空时），返回可用连接与底层 TCP 连接。
func dialTransport(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	var nd net.Dialer
	raw, err := nd.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("dial relay %s: %w", addr, err)
	}
	if tlsCfg == nil {
		return raw, raw, nil
	}
	tc := tls.Client(raw, tlsCfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, nil, fmt.Errorf("tls handshake with relay %s: %w", addr, err)
	}
	return tc, raw, nil
}
