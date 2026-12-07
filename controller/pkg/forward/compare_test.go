package forward

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/gost"
)

// 原生转发 vs 内置 gost 的对比测试：同一进程、同样的目标服务，分别搭「原生入口 + 原生中转」和
// 「gost 入口 + gost 中转」（都是 relay+tls，用同一张证书），比较吞吐、CPU、建连延迟、短连接、UDP、资源占用。
//
//	STANDER_COMPARE=1 go test -run TestCompareNativeVsGost -v ./pkg/forward/
//
// 需要较多文件描述符（资源占用一项会建立上千连接），建议在 Linux 上运行。
func TestCompareNativeVsGost(t *testing.T) {
	if os.Getenv("STANDER_COMPARE") == "" {
		t.Skip("set STANDER_COMPARE=1 to run the native vs gost comparison")
	}
	stacks := []stack{
		{"native", buildNative(true)},
		{"native(no pool)", buildNative(false)},
		{"gost", buildGost},
	}
	report := &compareReport{}

	t.Run("throughput", func(t *testing.T) {
		sink, _ := startSink(t)
		for _, mode := range []string{"direct", "relay+tls"} {
			for _, s := range stacks {
				if s.name == "native(no pool)" {
					continue // 连接池只影响建连，不影响吞吐
				}
				src := s.build(t, mode, sink, 0)
				for _, conns := range []int{1, 32} {
					total := int64(2 << 30) // 每轮共 2GB
					mbps, cpu := measureThroughput(t, src, conns, total/int64(conns))
					report.add("吞吐", fmt.Sprintf("%s %d 连接", mode, conns), s.name,
						fmt.Sprintf("%.0f MB/s，%.2f CPU 秒/GB", mbps, cpu))
				}
			}
		}
	})

	t.Run("connect-latency", func(t *testing.T) {
		const oneWay = 30 * time.Millisecond
		echo := startEcho(t)
		banner := startBanner(t)
		for _, s := range stacks {
			src := s.build(t, "relay+tls", echo, oneWay)
			roundTrip(t, src) // 预热（连接池 / TLS 会话缓存）
			time.Sleep(300 * time.Millisecond)
			d := medianOf(7, func() time.Duration { return roundTrip(t, src) })
			report.add("建连延迟（RTT 60ms）", "客户端先发：新连接到收到回显", s.name, d.Round(time.Millisecond).String())

			bsrc := s.build(t, "relay+tls", banner, oneWay)
			_, _ = bannerTime(bsrc, 3*time.Second)
			time.Sleep(300 * time.Millisecond)
			bd, err := bannerTime(bsrc, 3*time.Second)
			v := bd.Round(time.Millisecond).String()
			if err != nil {
				v = "3s 内没收到（" + shortErr(err) + "）"
			}
			report.add("建连延迟（RTT 60ms）", "服务端先发：新连接到收到 banner", s.name, v)
		}
	})

	t.Run("short-connections", func(t *testing.T) {
		echo := startEcho(t)
		for _, s := range stacks {
			src := s.build(t, "relay+tls", echo, 0)
			roundTrip(t, src)
			time.Sleep(300 * time.Millisecond)
			rate, p50, p99, errs := measureShortConns(src, 32, 3*time.Second)
			report.add("短连接（本机，32 并发）", "relay+tls 新建连接 + 一次往返", s.name,
				fmt.Sprintf("%.0f 次/秒，p50 %v，p99 %v，失败 %d", rate, p50.Round(10*time.Microsecond), p99.Round(10*time.Microsecond), errs))
		}
	})

	t.Run("udp", func(t *testing.T) {
		echo := startEcho(t)
		for _, mode := range []string{"direct", "relay+tls"} {
			for _, s := range stacks {
				if s.name == "native(no pool)" {
					continue
				}
				src := s.build(t, mode, echo, 0)
				p50, p99, err := measureUDPRTT(src, 512, 3000)
				v := fmt.Sprintf("p50 %v，p99 %v", p50.Round(time.Microsecond), p99.Round(time.Microsecond))
				if err != nil {
					v = "失败：" + shortErr(err)
				}
				report.add("UDP 往返（512B）", mode, s.name, v)
				var ok []string
				for _, size := range []int{1400, 4000, 8000, 16000, 32000} {
					if udpEchoOK(src, size) {
						ok = append(ok, strconv.Itoa(size))
					}
				}
				report.add("UDP 最大包", mode+"（可原样往返的大小）", s.name, strings.Join(ok, " / "))
			}
		}
	})

	t.Run("idle-connections", func(t *testing.T) {
		echo := startEcho(t)
		for _, s := range stacks {
			if s.name == "native(no pool)" {
				continue
			}
			src := s.build(t, "relay+tls", echo, 0)
			mem, gor, err := measureIdleConns(src, 1000)
			v := fmt.Sprintf("%.1f KB/连接，%.1f 协程/连接", mem/1024, gor)
			if err != nil {
				v = "失败：" + shortErr(err)
			}
			report.add("资源占用（1000 个空闲长连接，入口 + 中转合计）", "relay+tls", s.name, v)
		}
	})

	t.Log("\n" + report.String())
}

// ---- 搭建 ----

type stack struct {
	name  string
	build func(t *testing.T, mode, target string, oneWay time.Duration) string
}

// buildNative 搭原生入口（+ 原生 relay+tls 中转），oneWay > 0 时在入口与中转之间插入延迟代理。
func buildNative(pool bool) func(t *testing.T, mode, target string, oneWay time.Duration) string {
	return func(t *testing.T, mode, target string, oneWay time.Duration) string {
		port := freePort(t)
		src := "127.0.0.1:" + strconv.Itoa(port)
		var up Upstream = Direct{}
		if mode == "relay+tls" {
			relay := startRelay(t, testTLS.Server)
			if oneWay > 0 {
				relay = startDelayProxy(t, relay, oneWay)
			}
			if pool {
				d := NewRelayDialer(relay, testTLS.Client)
				t.Cleanup(func() { _ = d.Close() })
				up = d
			} else {
				up = &RelayDialer{Addr: relay, TLS: testTLS.Client}
			}
		}
		return startRuleOn(t, src, up, target, TrafficCounter(int32(port)))
	}
}

// buildGost 搭 gost 入口（+ gost relay+tls 中转），与生产中 --enable-gost 的配置完全相同（pkg/gost）。
func buildGost(t *testing.T, mode, target string, oneWay time.Duration) string {
	relay := ""
	if mode == "relay+tls" {
		rp := freePort(t)
		if err := gost.AddRelayTLSServer(int32(rp)); err != nil {
			t.Fatalf("gost relay: %v", err)
		}
		t.Cleanup(func() { _ = gost.DeleteRelayTLSServer(int32(rp)) })
		relay = "127.0.0.1:" + strconv.Itoa(rp)
		waitDial(t, relay)
		if oneWay > 0 {
			relay = startDelayProxy(t, relay, oneWay)
		}
	}
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)
	if err := gost.AddForwardRule(src, relay, target); err != nil {
		t.Fatalf("gost rule: %v", err)
	}
	t.Cleanup(func() { _ = gost.DeleteForwardRule(int32(port)) })
	waitDial(t, src)
	return src
}

// waitDial 等 gost 异步启动的监听就绪。
func waitDial(t *testing.T, addr string) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond); err == nil {
			c.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s not listening", addr)
}

// ---- 测量 ----

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// measureThroughput 用 conns 个并发连接各发送 perConn 字节到 sink，返回总吞吐与每 GB 的进程 CPU 时间
// （CPU 含发送端与 sink，两种实现相同，差值来自转发本身）。
func measureThroughput(t *testing.T, src string, conns int, perConn int64) (mbps, cpuPerGB float64) {
	t.Helper()
	runtime.GC()
	chunk := make([]byte, 256*1024)
	var wg sync.WaitGroup
	errs := make(chan error, conns)
	c0, start := cpuTime(), time.Now()
	for i := 0; i < conns; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := net.Dial("tcp", src)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(2 * time.Minute))
			for sent := int64(0); sent < perConn; sent += int64(len(chunk)) {
				if _, err := c.Write(chunk); err != nil {
					errs <- err
					return
				}
			}
			_ = c.(*net.TCPConn).CloseWrite()
			if _, err := io.Copy(io.Discard, c); err != nil { // sink 读到 EOF 后关闭：数据已全部送达
				errs <- err
			}
		}()
	}
	wg.Wait()
	elapsed, cpu := time.Since(start), cpuTime()-c0
	close(errs)
	for err := range errs {
		t.Fatalf("throughput via %s: %v", src, err)
	}
	total := float64(perConn) * float64(conns)
	return total / elapsed.Seconds() / 1e6, cpu.Seconds() / (total / 1e9)
}

func bannerTime(src string, timeout time.Duration) (time.Duration, error) {
	start := time.Now()
	c, err := net.DialTimeout("tcp", src, time.Second)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	_ = c.SetDeadline(start.Add(timeout))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return 0, err
	}
	if line != bannerText {
		return 0, fmt.Errorf("unexpected banner %q", line)
	}
	return time.Since(start), nil
}

// measureShortConns 用 workers 个协程持续新建连接、发一个小请求等回显，返回每秒完成次数与延迟分位。
func measureShortConns(src string, workers int, dur time.Duration) (rate float64, p50, p99 time.Duration, errs int64) {
	var (
		mu    sync.Mutex
		lats  []time.Duration
		nerr  atomic.Int64
		wg    sync.WaitGroup
		until = time.Now().Add(dur)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local []time.Duration
			buf := make([]byte, 4)
			for time.Now().Before(until) {
				start := time.Now()
				c, err := net.DialTimeout("tcp", src, time.Second)
				if err != nil {
					nerr.Add(1)
					continue
				}
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				_, err = c.Write([]byte("ping"))
				if err == nil {
					_, err = io.ReadFull(c, buf)
				}
				c.Close()
				if err != nil {
					nerr.Add(1)
					continue
				}
				local = append(local, time.Since(start))
			}
			mu.Lock()
			lats = append(lats, local...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(lats) == 0 {
		return 0, 0, 0, nerr.Load()
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	return float64(len(lats)) / dur.Seconds(), lats[len(lats)/2], lats[len(lats)*99/100], nerr.Load()
}

func measureUDPRTT(src string, size, n int) (p50, p99 time.Duration, err error) {
	c, err := net.Dial("udp", src)
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	msg, buf := bytes.Repeat([]byte("u"), size), make([]byte, 65535)
	ok := false
	for i := 0; i < 50 && !ok; i++ { // 等会话 / 隧道建好
		_ = c.SetDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := c.Write(msg); err == nil {
			_, err = c.Read(buf)
			ok = err == nil
		}
	}
	if !ok {
		return 0, 0, fmt.Errorf("udp session not ready")
	}
	lats := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		_ = c.SetDeadline(time.Now().Add(time.Second))
		start := time.Now()
		if _, err := c.Write(msg); err != nil {
			return 0, 0, err
		}
		if _, err := c.Read(buf); err != nil {
			return 0, 0, err
		}
		lats = append(lats, time.Since(start))
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	return lats[n/2], lats[n*99/100], nil
}

func udpEchoOK(src string, size int) bool {
	c, err := net.Dial("udp", src)
	if err != nil {
		return false
	}
	defer c.Close()
	msg, buf := bytes.Repeat([]byte("x"), size), make([]byte, 65535)
	for i := 0; i < 10; i++ {
		_ = c.SetDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := c.Write(msg); err != nil {
			return false
		}
		if n, err := c.Read(buf); err == nil {
			return bytes.Equal(buf[:n], msg)
		}
	}
	return false
}

// measureIdleConns 建立 n 个经转发的长连接（各完成一次往返后保持空闲），返回平均每个连接增加的堆 + 栈内存与协程数。
// 数字包含入口与中转两侧、以及测试进程里回显服务端的开销（两种实现相同）。
func measureIdleConns(src string, n int) (bytesPerConn, goroutinesPerConn float64, err error) {
	settle := func() (uint64, int) {
		var ms runtime.MemStats
		for i := 0; i < 3; i++ {
			runtime.GC()
			time.Sleep(50 * time.Millisecond)
		}
		runtime.ReadMemStats(&ms)
		return ms.HeapInuse + ms.StackInuse, runtime.NumGoroutine()
	}
	m0, g0 := settle()
	conns := make([]net.Conn, 0, n)
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	buf := make([]byte, 1)
	for i := 0; i < n; i++ {
		c, err := net.DialTimeout("tcp", src, 2*time.Second)
		if err != nil {
			return 0, 0, err
		}
		conns = append(conns, c)
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Write([]byte{'x'}); err != nil {
			return 0, 0, err
		}
		if _, err := io.ReadFull(c, buf); err != nil {
			return 0, 0, err
		}
		_ = c.SetDeadline(time.Time{})
	}
	m1, g1 := settle()
	return float64(int64(m1)-int64(m0)) / float64(n), float64(g1-g0) / float64(n), nil
}

func medianOf(n int, f func() time.Duration) time.Duration {
	ds := make([]time.Duration, n)
	for i := range ds {
		ds[i] = f()
		time.Sleep(20 * time.Millisecond)
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[n/2]
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}

// ---- 报告 ----

type compareReport struct {
	mu   sync.Mutex
	rows []compareRow
}

type compareRow struct{ group, item, impl, value string }

func (r *compareReport) add(group, item, impl, value string) {
	r.mu.Lock()
	r.rows = append(r.rows, compareRow{group, item, impl, value})
	r.mu.Unlock()
}

func (r *compareReport) String() string {
	var b strings.Builder
	group := ""
	for _, row := range r.rows {
		if row.group != group {
			group = row.group
			fmt.Fprintf(&b, "\n## %s\n", group)
		}
		fmt.Fprintf(&b, "%-34s %-16s %s\n", row.item, row.impl, row.value)
	}
	return b.String()
}
