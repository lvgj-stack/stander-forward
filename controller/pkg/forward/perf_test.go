package forward

import (
	"io"
	"net"
	"sort"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/gost"
)

// 用注入延迟的代理模拟入口到中转之间的长链路：预建连接池应省掉 TCP + TLS 握手，
// 新连接的首个请求 / 响应从约 2 个 RTT 降到约 1 个 RTT。
func TestPoolSavesHandshakeRTT(t *testing.T) {
	const oneWay = 30 * time.Millisecond // RTT 60ms
	echo := startEcho(t)
	relay := startRelay(t, testTLS.Server)
	far := startDelayProxy(t, relay, oneWay)

	cold := startRule(t, &RelayDialer{Addr: far, TLS: testTLS.Client}, echo, nil)
	d := NewRelayDialer(far, testTLS.Client)
	t.Cleanup(func() { _ = d.Close() })
	warm := startRule(t, d, echo, nil)

	// 第一次使用触发预热，等连接池补满
	roundTrip(t, warm)
	waitFor(t, func() bool { return d.pool.idleCount() == poolSize })

	coldRTT := median(t, 3, func() time.Duration { return roundTrip(t, cold) })
	warmRTT := median(t, 3, func() time.Duration { return roundTrip(t, warm) })
	t.Logf("one-way %v: without pool %v, with pool %v", oneWay, coldRTT, warmRTT)
	if warmRTT >= 3*oneWay {
		t.Fatalf("pooled round trip %v should be about 1 RTT (%v)", warmRTT, 2*oneWay)
	}
	if coldRTT-warmRTT < oneWay {
		t.Fatalf("pool should save the handshake RTT: without %v, with %v", coldRTT, warmRTT)
	}
}

// 中转节点重启后，池里的旧连接已被对端关闭，必须探测出来改为现场建连，而不是把请求发进死连接。
func TestPoolDiscardsDeadConns(t *testing.T) {
	echo := startEcho(t)
	s, err := ListenRelay("127.0.0.1:0", nil)
	if err != nil {
		t.Fatal(err)
	}
	addr := s.Addr().String()
	d := NewRelayDialer(addr, nil)
	t.Cleanup(func() { _ = d.Close() })
	src := startRule(t, d, echo, nil)

	assertTCPEcho(t, src)
	waitFor(t, func() bool { return d.pool.idleCount() == poolSize })

	_ = s.Close() // 断开池里所有预建连接
	s2, err := ListenRelay(addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	time.Sleep(50 * time.Millisecond) // 等 FIN 到达

	if err := tryTCPEcho(src); err != nil {
		t.Fatalf("request after relay restart failed: %v", err)
	}
}

// 经同一中转节点的规则共用连接池，最后一个引用释放时关闭池中连接。
func TestPoolShared(t *testing.T) {
	relay := startRelay(t, nil)
	d1 := NewRelayDialer(relay, nil)
	d2 := NewRelayDialer(relay, nil)
	if d1.pool != d2.pool {
		t.Fatal("dialers to the same relay should share a pool")
	}
	echo := startEcho(t)
	assertTCPEcho(t, startRule(t, d1, echo, nil))
	waitFor(t, func() bool { return d1.pool.idleCount() == poolSize })

	_ = d1.Close()
	_ = d1.Close() // 重复关闭不重复释放
	if d2.pool.closed {
		t.Fatal("pool closed while still referenced")
	}
	_ = d2.Close()
	if !d2.pool.closed || d2.pool.idleCount() != 0 {
		t.Fatal("pool should be closed after the last reference")
	}
	pools.Lock()
	_, ok := pools.m[poolKey{addr: relay}]
	pools.Unlock()
	if ok {
		t.Fatal("pool should be removed from registry")
	}
}

// 预建连接在 gost 的 relay 服务端（请求头超时 15s）同样可用。
func TestPoolWithGostRelay(t *testing.T) {
	echo := startEcho(t)
	relayPort := freePort(t)
	if err := gost.AddRelayTLSServer(int32(relayPort)); err != nil {
		t.Fatalf("add gost relay server: %v", err)
	}
	t.Cleanup(func() { _ = gost.DeleteRelayTLSServer(int32(relayPort)) })

	d := NewRelayDialer("127.0.0.1:"+strconv.Itoa(relayPort), testTLS.Client)
	t.Cleanup(func() { _ = d.Close() })
	src := startRule(t, d, echo, nil)
	assertTCPEcho(t, src)
	waitFor(t, func() bool { return d.pool.idleCount() == poolSize })
	time.Sleep(time.Second) // 让预建连接在 gost 端空闲一会儿
	for i := 0; i < poolSize+1; i++ {
		if err := tryTCPEcho(src); err != nil {
			t.Fatalf("pooled request %d via gost relay: %v", i, err)
		}
	}
	assertUDPEcho(t, src)
}

// ---- benchmarks ----

// BenchmarkThroughput 测单连接吞吐：direct / relay+tcp 在 Linux 上走 splice 零拷贝，relay+tls 走 16KB 池化缓冲。
func BenchmarkThroughput(b *testing.B) {
	sink, received := startSink(b)
	for _, tc := range []struct {
		name string
		up   func() Upstream
	}{
		{"direct", func() Upstream { return Direct{} }},
		{"relay+tcp", func() Upstream { return &RelayDialer{Addr: startRelay(b, nil)} }},
		{"relay+tls", func() Upstream { return &RelayDialer{Addr: startRelay(b, testTLS.Server), TLS: testTLS.Client} }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			src := startRule(b, tc.up(), sink, nil)
			c, err := net.Dial("tcp", src)
			if err != nil {
				b.Fatal(err)
			}
			chunk := make([]byte, 1<<20)
			start := received.Load()
			b.SetBytes(int64(len(chunk)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := c.Write(chunk); err != nil {
					b.Fatal(err)
				}
			}
			_ = c.(*net.TCPConn).CloseWrite()
			_, _ = io.Copy(io.Discard, c) // sink 读到 EOF 后关闭，说明数据已全部送达
			b.StopTimer()
			_ = c.Close()
			if got := received.Load() - start; got != int64(b.N)*int64(len(chunk)) {
				b.Fatalf("sink received %d bytes, want %d", got, int64(b.N)*int64(len(chunk)))
			}
		})
	}
}

// BenchmarkConnect 测本机上新连接 + 一次往返的开销（主要是 TLS 握手 CPU），对比有无预建连接池。
func BenchmarkConnect(b *testing.B) {
	echo := startEcho(b)
	relay := startRelay(b, testTLS.Server)
	pooled := NewRelayDialer(relay, testTLS.Client)
	b.Cleanup(func() { _ = pooled.Close() })
	for name, up := range map[string]Upstream{
		"relay+tls":        &RelayDialer{Addr: relay, TLS: testTLS.Client},
		"relay+tls/pooled": pooled,
	} {
		b.Run(name, func(b *testing.B) {
			src := startRule(b, up, echo, nil)
			roundTrip(b, src)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				roundTrip(b, src)
			}
		})
	}
}

// ---- helpers ----

// roundTrip 新建一个连接，发一个小请求并等到回显，返回耗时。
func roundTrip(t testing.TB, addr string) time.Duration {
	t.Helper()
	start := time.Now()
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, make([]byte, 4)); err != nil {
		t.Fatalf("round trip via %s: %v", addr, err)
	}
	return time.Since(start)
}

func median(t *testing.T, n int, f func() time.Duration) time.Duration {
	t.Helper()
	ds := make([]time.Duration, n)
	for i := range ds {
		ds[i] = f()
		time.Sleep(20 * time.Millisecond)
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[n/2]
}

// startDelayProxy 启动一个 TCP 代理，两个方向的每段数据都延迟 oneWay 后再转发（保持顺序），模拟长链路。
func startDelayProxy(t testing.TB, target string, oneWay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	delay := func(dst, src net.Conn) {
		type seg struct {
			at   time.Time
			data []byte
		}
		ch := make(chan seg, 1024)
		go func() {
			defer close(ch)
			buf := make([]byte, 64*1024)
			for {
				n, err := src.Read(buf)
				if n > 0 {
					ch <- seg{time.Now().Add(oneWay), append([]byte(nil), buf[:n]...)}
				}
				if err != nil {
					return
				}
			}
		}()
		for s := range ch {
			time.Sleep(time.Until(s.at))
			if _, err := dst.Write(s.data); err != nil {
				break
			}
		}
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}
	go acceptLoop(ln, func(c net.Conn) {
		u, err := net.Dial("tcp", target)
		if err != nil {
			return
		}
		defer u.Close()
		done := make(chan struct{})
		go func() { delay(u, c); close(done) }()
		delay(c, u)
		<-done
	})
	return ln.Addr().String()
}

// startSink 启动一个只收不回的 TCP 服务，统计收到的字节数，读到 EOF 后关闭连接。
func startSink(t testing.TB) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var received atomic.Int64
	go acceptLoop(ln, func(c net.Conn) {
		n, _ := io.Copy(io.Discard, c)
		received.Add(n)
	})
	return ln.Addr().String(), &received
}

// BenchmarkUDP 测单会话 UDP 往返（小包）：直连会话由读循环直写上游，每包不分配内存。
func BenchmarkUDP(b *testing.B) {
	echo := startEcho(b)
	for name, up := range map[string]func() Upstream{
		"direct":    func() Upstream { return Direct{} },
		"relay+tls": func() Upstream { return &RelayDialer{Addr: startRelay(b, testTLS.Server), TLS: testTLS.Client} },
	} {
		b.Run(name, func(b *testing.B) {
			src := "127.0.0.1:" + strconv.Itoa(freePort(b))
			u, err := ListenUDP(src, up(), echo, nil)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = u.Close() })
			c, err := net.Dial("udp", src)
			if err != nil {
				b.Fatal(err)
			}
			defer c.Close()
			msg, buf := make([]byte, 512), make([]byte, 2048)
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			for { // 等会话建好
				_, _ = c.Write(msg)
				_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				if _, err := c.Read(buf); err == nil {
					break
				}
			}
			_ = c.SetDeadline(time.Time{})
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := c.Write(msg); err != nil {
					b.Fatal(err)
				}
				if _, err := c.Read(buf); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
