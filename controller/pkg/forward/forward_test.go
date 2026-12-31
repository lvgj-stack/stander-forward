package forward

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/gost"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
)

var testTLS *RelayTLS

// TestMain 用与控制面自动生成相同形态的证书（自签兼作 CA，开启 mTLS）初始化原生与内置 gost 两套实现。
func TestMain(m *testing.M) {
	b, err := relaytls.Generate(relaytls.DefaultServerName)
	if err != nil {
		panic(err)
	}
	testTLS, err = NewRelayTLS([]byte(b.Cert), []byte(b.Key), []byte(b.CA), b.ServerName)
	if err != nil {
		panic(err)
	}
	SetRelayTLS(testTLS)

	files, err := gost.WriteTLS(b.Cert, b.Key, b.CA, b.ServerName)
	if err != nil {
		panic(err)
	}
	gost.SetTLS(files)
	if err := gost.Init(gost.Options{LogLevel: "error"}); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(filepath.Dir(files.CertFile))
	os.Exit(code)
}

func TestRuleDirect(t *testing.T) {
	echo := startEcho(t)
	src := startRule(t, Direct{}, echo, nil)
	assertTCPEcho(t, src)
	assertUDPEcho(t, src)
}

func TestRuleViaNativeRelayTLS(t *testing.T) {
	echo := startEcho(t)
	relay := startRelay(t, testTLS.Server)
	src := startRule(t, &RelayDialer{Addr: relay, TLS: testTLS.Client}, echo, nil)
	assertTCPEcho(t, src)
	assertUDPEcho(t, src)
}

func TestRuleViaNativeRelayTCP(t *testing.T) {
	echo := startEcho(t)
	relay := startRelay(t, nil)
	src := startRule(t, &RelayDialer{Addr: relay}, echo, nil)
	assertTCPEcho(t, src)
	assertUDPEcho(t, src)
}

// 原生入口 -> 内置 gost 的 relay+tls 服务端
func TestInteropNativeToGost(t *testing.T) {
	echo := startEcho(t)
	relayPort := freePort(t)
	if err := gost.AddRelayTLSServer(int32(relayPort)); err != nil {
		t.Fatalf("add gost relay server: %v", err)
	}
	t.Cleanup(func() { _ = gost.DeleteRelayTLSServer(int32(relayPort)) })

	up := &RelayDialer{Addr: "127.0.0.1:" + strconv.Itoa(relayPort), TLS: testTLS.Client}
	src := startRule(t, up, echo, nil)
	assertTCPEcho(t, src)
	assertUDPEcho(t, src)

	// gost 服务端默认把响应缓存到目标第一次回包时才发，服务端先说话的协议同样不能卡住
	banner := startBanner(t)
	assertBanner(t, startRule(t, up, banner, nil))
}

// 内置 gost 入口 -> 原生 relay+tls 服务端
func TestInteropGostToNative(t *testing.T) {
	echo := startEcho(t)
	relay := startRelay(t, testTLS.Server)
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)
	if err := gost.AddForwardRule(src, relay, echo); err != nil {
		t.Fatalf("add gost rule: %v", err)
	}
	t.Cleanup(func() { _ = gost.DeleteForwardRule(int32(port)) })
	assertTCPEcho(t, src)
	// gost 入口的 UDP 监听配置了 readBufferSize=4096，更大的数据报在入口就被截断，与中转端无关
	assertUDPEchoSizes(t, src, 11, 4000)
}

// 旧版原生入口用明文 "<addr>\n" 协议连新的 TCP 中转端口；地址行与数据在同一个包里，数据不能丢。
func TestRelayServerLegacyProtocol(t *testing.T) {
	echo := startEcho(t)
	relay := startRelay(t, nil)

	c, err := net.DialTimeout("tcp", relay, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	msg := bytes.Repeat([]byte("legacy"), 100)
	if _, err := c.Write(append([]byte(echo+"\n"), msg...)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch")
	}
}

// 目标先发数据（MySQL / SMTP 一类），客户端不发任何数据也应收到。
func TestRelayServerFirstProtocol(t *testing.T) {
	banner := startBanner(t)
	for name, up := range map[string]Upstream{
		"direct":    Direct{},
		"relay+tcp": &RelayDialer{Addr: startRelay(t, nil)},
		"relay+tls": &RelayDialer{Addr: startRelay(t, testTLS.Server), TLS: testTLS.Client},
	} {
		t.Run(name, func(t *testing.T) {
			assertBanner(t, startRule(t, up, banner, nil))
		})
	}
}

// 客户端发完数据后半关闭，目标读到 EOF 后才回复：回复必须完整送达。
func TestHalfClose(t *testing.T) {
	target := startHalfCloseServer(t)
	for name, up := range map[string]Upstream{
		"direct":    Direct{},
		"relay+tcp": &RelayDialer{Addr: startRelay(t, nil)},
		"relay+tls": &RelayDialer{Addr: startRelay(t, testTLS.Server), TLS: testTLS.Client},
	} {
		t.Run(name, func(t *testing.T) {
			src := startRule(t, up, target, nil)
			c, err := net.DialTimeout("tcp", src, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			msg := bytes.Repeat([]byte("x"), 100000)
			if _, err := c.Write(msg); err != nil {
				t.Fatal(err)
			}
			if err := c.(*net.TCPConn).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(c)
			if err != nil {
				t.Fatalf("read reply: %v", err)
			}
			if want := fmt.Sprintf("got %d bytes", len(msg)); string(got) != want {
				t.Fatalf("reply = %q, want %q", got, want)
			}
		})
	}
}

func TestRelayTLSRequiresClientCert(t *testing.T) {
	relay := startRelay(t, testTLS.Server)
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", relay, &tls.Config{InsecureSkipVerify: true})
	if err == nil {
		// TLS 1.3 下服务端在握手后才校验客户端证书，读一次才能拿到拒绝结果
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		_, err = c.Read(make([]byte, 1))
		c.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("expected client certificate error, got %v", err)
	}
}

// 目标不可达时入口连接应很快被关闭，而不是挂住。
func TestRelayTargetUnreachable(t *testing.T) {
	dead := "127.0.0.1:" + strconv.Itoa(freePort(t))
	relay := startRelay(t, nil)
	src := startRule(t, &RelayDialer{Addr: relay}, dead, nil)
	c, err := net.DialTimeout("tcp", src, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = c.Write([]byte("hello"))
	if _, err := c.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("expected connection closed, got %v", err)
	}
}

func TestListenErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := ListenTCP(ln.Addr().String(), Direct{}, "127.0.0.1:1", nil); err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("ListenTCP: expected address already in use, got %v", err)
	}
	if _, err := ListenRelay(ln.Addr().String(), nil); err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("ListenRelay: expected address already in use, got %v", err)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := ListenUDP(pc.LocalAddr().String(), Direct{}, "127.0.0.1:1", nil); err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("ListenUDP: expected address already in use, got %v", err)
	}
}

// 关闭服务应释放端口并断开已有连接 / 会话。
func TestCloseReleasesPortAndConns(t *testing.T) {
	echo := startEcho(t)
	relay := startRelay(t, nil)
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)
	up := &RelayDialer{Addr: relay}

	tcp, err := ListenTCP(src, up, echo, nil)
	if err != nil {
		t.Fatal(err)
	}
	udp, err := ListenUDP(src, up, echo, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", src, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	assertUDPEcho(t, src)
	if udp.sessionCount() != 1 {
		t.Fatalf("expected 1 udp session, got %d", udp.sessionCount())
	}

	if err := tcp.Close(); err != nil {
		t.Fatal(err)
	}
	if err := udp.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("expected existing connection closed, got %v", err)
	}
	if udp.sessionCount() != 0 {
		t.Fatalf("expected udp sessions closed, got %d", udp.sessionCount())
	}
	waitFor(t, func() bool { return tcp.conns.len() == 0 })

	// 端口可以立即重新监听
	src2 := startRuleOn(t, src, Direct{}, echo, nil)
	assertTCPEcho(t, src2)
	assertUDPEcho(t, src2)
}

func TestUDPSessionIdle(t *testing.T) {
	echo := startEcho(t)
	src := "127.0.0.1:" + strconv.Itoa(freePort(t))
	udp, err := listenUDP(src, Direct{}, echo, 200*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	assertUDPEcho(t, src)
	if udp.sessionCount() != 1 {
		t.Fatalf("expected 1 udp session, got %d", udp.sessionCount())
	}
	waitFor(t, func() bool { return udp.sessionCount() == 0 })
}

// TCP：上行 = 客户端发出的字节，下行 = 回显；新建 / 活跃连接与建连结果都应被统计（spec 0011 R6）。
func TestRuleStatsTCP(t *testing.T) {
	echo := startEcho(t)
	port := freePort(t)
	st := new(PortStats) // 不用全局登记：端口号可能被同进程其他测试用过，残留计数会混进来
	src := startRuleOn(t, "127.0.0.1:"+strconv.Itoa(port), Direct{}, echo, st)

	c, err := net.DialTimeout("tcp", src, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(echoMsg); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, make([]byte, len(echoMsg))); err != nil {
		t.Fatal(err)
	}
	p := st.snapshot(int32(port))
	if p.Conns != 1 || p.DialOK != 1 || p.DialFails != 0 || p.ActiveConns != 1 {
		t.Fatalf("conns %d dialOK %d dialFails %d active %d", p.Conns, p.DialOK, p.DialFails, p.ActiveConns)
	}
	// 快照清零增量，保留当前值
	q := st.snapshot(int32(port))
	if q.Conns != 0 || q.ActiveConns != 1 {
		t.Fatalf("second snapshot %+v", q)
	}
	// 零拷贝路径按块计数，连接结束时一定计完
	_ = c.Close()
	waitFor(t, func() bool { return st.active.Load() == 0 })
	up, down := p.TCPUp+q.TCPUp+st.tcpUp.Load(), p.TCPDown+q.TCPDown+st.tcpDown.Load()
	if up != int64(len(echoMsg)) || down != int64(len(echoMsg)) {
		t.Fatalf("up/down = %d/%d, want %d each", up, down, len(echoMsg))
	}

	// 目标不可达：记一次建连失败
	bad := freePort(t)
	badSt := new(PortStats)
	badSrc := startRuleOn(t, "127.0.0.1:"+strconv.Itoa(bad), Direct{}, "127.0.0.1:1", badSt)
	c2, err := net.DialTimeout("tcp", badSrc, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	waitFor(t, func() bool { return badSt.dialFails.Load() == 1 })
}

// UDP：上下行与会话数应被统计（spec 0011 R5）。
func TestRuleStatsUDP(t *testing.T) {
	echo := startEcho(t)
	port := freePort(t)
	st := new(PortStats)
	src := startRuleOn(t, "127.0.0.1:"+strconv.Itoa(port), &RelayDialer{Addr: startRelay(t, nil)}, echo, st)
	const small, large = 11, 8000
	assertUDPEchoSizes(t, src, small, large)
	// 两个方向均在写入后异步计数，收到回包时上行计数可能仍未更新。
	waitFor(t, func() bool {
		return st.udpUp.Load() >= small+large && st.udpDown.Load() >= small+large
	})
	p := st.snapshot(int32(port))
	// assertUDPEcho 收不到回包会重发，上行可能多于下行
	if p.UDPUp == 0 || p.UDPDown == 0 || p.UDPDown > p.UDPUp {
		t.Fatalf("udp up/down = %d/%d", p.UDPUp, p.UDPDown)
	}
	if p.UDPSessions != 1 || p.DialOK != 1 {
		t.Fatalf("udp sessions %d dialOK %d", p.UDPSessions, p.DialOK)
	}
}

// 上报失败时同一批次原样重试，新数据不并入该批次；成功后再快照新批次（spec 0011 R3）。
func TestStatsReporterRetrySameBatch(t *testing.T) {
	port := fakePort()
	st := StatsOf(port)
	st.AddTCP(100, 200)

	var (
		sent []StatsBatch
		ages []time.Duration
		fail = true
	)
	r := newStatsReporter(func(b *StatsBatch, age time.Duration) error {
		sent = append(sent, *b)
		ages = append(ages, age)
		if fail {
			return errors.New("controller unavailable")
		}
		return nil
	}, nil)
	now := time.Unix(1000, 0)
	r.now = func() time.Time { return now }

	r.tick() // 失败，保留 pending
	st.AddTCP(1, 0)
	now = now.Add(time.Minute)
	r.tick() // 重试仍失败，不快照新数据
	if len(sent) != 2 || sent[0].ID != sent[1].ID || ages[1] != time.Minute {
		t.Fatalf("expected same batch retried, got %+v ages %v", sent, ages)
	}
	if got := portOf(sent[1], port); got.TCPUp != 100 || got.TCPDown != 200 {
		t.Fatalf("retried batch changed: %+v", got)
	}
	fail = false
	now = now.Add(time.Minute)
	r.tick() // 重试成功，紧接着发送新批次
	if len(sent) != 4 || sent[2].ID != sent[0].ID || sent[3].ID == sent[0].ID {
		t.Fatalf("unexpected batches %+v", sent)
	}
	if got := portOf(sent[3], port); got.TCPUp != 1 || got.TCPDown != 0 {
		t.Fatalf("new batch: %+v", got)
	}
	if r.pending != nil {
		t.Fatal("pending should be cleared")
	}
}

// 控制面不支持批量上报时退回旧接口；旧接口失败的端口把流量加回计数器（spec 0011 R7）。
func TestStatsReporterLegacyFallback(t *testing.T) {
	ok, bad := fakePort(), fakePort()
	StatsOf(ok).AddTCP(10, 20)
	StatsOf(ok).AddUDP(3, 4)
	StatsOf(bad).AddTCP(5, 0)

	legacy := map[int32]int64{}
	r := newStatsReporter(func(*StatsBatch, time.Duration) error {
		return fmt.Errorf("wrapped: %w", ErrStatsUnsupported)
	}, func(port int32, n int64) error {
		if port == bad {
			return errors.New("boom")
		}
		legacy[port] += n
		return nil
	})
	r.tick()
	if legacy[ok] != 37 {
		t.Fatalf("legacy traffic = %d, want 37", legacy[ok])
	}
	if r.pending != nil {
		t.Fatal("unsupported batch must not stay pending")
	}
	if got := StatsOf(bad).snapshot(bad); got.TCPUp != 5 {
		t.Fatalf("failed legacy port must keep traffic, got %+v", got)
	}
	if got := StatsOf(ok).snapshot(ok); got.Bytes() != 0 {
		t.Fatalf("reported port must be cleared, got %+v", got)
	}
}

// fakePort 返回不会被真实监听使用的统计键（> 65535），上报器测试用全局登记时互不干扰。
var fakePortSeq atomic.Int32

func fakePort() int32 { return 100000 + fakePortSeq.Add(1) }

func portOf(b StatsBatch, port int32) PortSnapshot {
	for _, p := range b.Ports {
		if p.Port == port {
			return p
		}
	}
	return PortSnapshot{}
}

// ---- helpers ----

var echoMsg = bytes.Repeat([]byte("stander-tcp"), 1000)

func startRule(t testing.TB, up Upstream, target string, st *PortStats) string {
	t.Helper()
	return startRuleOn(t, "127.0.0.1:"+strconv.Itoa(freePort(t)), up, target, st)
}

func startRuleOn(t testing.TB, src string, up Upstream, target string, st *PortStats) string {
	t.Helper()
	tcp, err := ListenTCP(src, up, target, st)
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	t.Cleanup(func() { _ = tcp.Close() })
	udp, err := ListenUDP(src, up, target, st)
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	return src
}

func startRelay(t testing.TB, cfg *tls.Config) string {
	t.Helper()
	s, err := ListenRelay("127.0.0.1:0", cfg)
	if err != nil {
		t.Fatalf("listen relay: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s.Addr().String()
}

// startEcho 在同一个端口上启动 TCP 和 UDP 回显服务。
func startEcho(t testing.TB) string {
	t.Helper()
	for i := 0; i < 10; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		pc, err := net.ListenPacket("udp", ln.Addr().String())
		if err != nil {
			ln.Close()
			continue
		}
		t.Cleanup(func() { ln.Close(); pc.Close() })
		go acceptLoop(ln, func(c net.Conn) { _, _ = io.Copy(c, c) })
		go func() {
			buf := make([]byte, 65535)
			for {
				n, addr, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = pc.WriteTo(buf[:n], addr)
			}
		}()
		return ln.Addr().String()
	}
	t.Fatal("no free port for echo server")
	return ""
}

const bannerText = "220 stander ready\r\n"

// startBanner 启动一个连上就先发 banner 的 TCP 服务。
func startBanner(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go acceptLoop(ln, func(c net.Conn) {
		_, _ = c.Write([]byte(bannerText))
		_, _ = io.Copy(io.Discard, c)
	})
	return ln.Addr().String()
}

func assertBanner(t *testing.T, src string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", src, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != bannerText {
		t.Fatalf("banner = %q, err %v", line, err)
	}
}

// startHalfCloseServer 读到 EOF 后回复收到的字节数。
func startHalfCloseServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go acceptLoop(ln, func(c net.Conn) {
		n, _ := io.Copy(io.Discard, c)
		_, _ = fmt.Fprintf(c, "got %d bytes", n)
	})
	return ln.Addr().String()
}

func acceptLoop(ln net.Listener, handle func(net.Conn)) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			handle(c)
		}()
	}
}

// freePort 返回一个 TCP / UDP 都空闲的端口。
func freePort(t testing.TB) int {
	t.Helper()
	for i := 0; i < 10; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		pc, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			continue
		}
		pc.Close()
		return port
	}
	t.Fatal("no free port")
	return 0
}

func assertTCPEcho(t *testing.T, addr string) {
	t.Helper()
	var lastErr error
	for i := 0; i < 20; i++ { // gost 服务异步启动，稍等监听就绪
		if lastErr = tryTCPEcho(addr); lastErr == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("tcp echo via %s failed: %v", addr, lastErr)
}

func tryTCPEcho(addr string) error {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(echoMsg); err != nil {
		return err
	}
	got := make([]byte, len(echoMsg))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if !bytes.Equal(got, echoMsg) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// assertUDPEcho 校验一个小包和一个超过 MTU 的大包（macOS 回环口默认上限 9216 字节）都能原样往返。
func assertUDPEcho(t *testing.T, addr string) {
	t.Helper()
	assertUDPEchoSizes(t, addr, 11, 8000)
}

func assertUDPEchoSizes(t *testing.T, addr string, sizes ...int) {
	t.Helper()
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]byte, 65535)
	for _, size := range sizes {
		msg := bytes.Repeat([]byte("u"), size)
		ok := false
		for i := 0; i < 20 && !ok; i++ {
			_ = c.SetDeadline(time.Now().Add(300 * time.Millisecond))
			if _, err := c.Write(msg); err != nil {
				continue
			}
			n, err := c.Read(buf)
			ok = err == nil && bytes.Equal(buf[:n], msg)
		}
		if !ok {
			t.Fatalf("udp echo (%d bytes) via %s failed", len(msg), addr)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met within 5s")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// 实时状态的连接合计：汇总全部端口的当前值，且不清零上报用的增量（spec 0016 R4）。
func TestPortGauges(t *testing.T) {
	a0, u0 := PortGauges()
	s1, s2 := StatsOf(64991), StatsOf(64992)
	s1.SetActive(3)
	s1.SetUDPSessions(1)
	s2.AddActive(2)
	s2.AddTCP(100, 200)
	t.Cleanup(func() {
		s1.SetActive(0)
		s1.SetUDPSessions(0)
		s2.SetActive(0)
		s2.snapshot(64992)
	})
	a, u := PortGauges()
	if a-a0 != 5 || u-u0 != 1 {
		t.Fatalf("gauges delta = %d/%d, want 5/1", a-a0, u-u0)
	}
	if p := s2.snapshot(64992); p.TCPUp != 100 || p.TCPDown != 200 {
		t.Fatalf("increments consumed by PortGauges: %+v", p)
	}
}
