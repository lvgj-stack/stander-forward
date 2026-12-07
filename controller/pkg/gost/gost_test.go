package gost

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testServerName = "stander-relay"

var (
	statsMu   sync.Mutex
	portStats = map[int32]*testStats{}
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "stander-gost-test")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writeSelfSignedCert(certFile, keyFile)

	observerPeriod = time.Second
	// 自签证书本身作为 CA，与控制面自动生成的证书形态一致
	SetTLS(TLSFiles{CertFile: certFile, KeyFile: keyFile, CAFile: certFile, ServerName: testServerName})
	if err := Init(Options{
		LogLevel: "error",
		Stats:    func(port int32) PortStats { return statsOf(port) },
	}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestForwardRuleDirect(t *testing.T) {
	echo := startEcho(t)
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)

	if err := AddForwardRule(src, "", echo); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	t.Cleanup(func() { _ = DeleteForwardRule(int32(port)) })

	assertTCPEcho(t, src)
	assertUDPEcho(t, src)

	// 同一端口重复添加需返回 already exists，manager 依赖这个错误文本做重试判断
	if err := AddForwardRule(src, "", echo); err == nil || !bytes.Contains([]byte(err.Error()), []byte("already exists")) {
		t.Fatalf("expected already exists error, got %v", err)
	}
}

func TestForwardRuleViaRelayTLS(t *testing.T) {
	echo := startEcho(t)
	relayPort := freePort(t)
	if err := AddRelayTLSServer(int32(relayPort)); err != nil {
		t.Fatalf("add relay server: %v", err)
	}
	t.Cleanup(func() { _ = DeleteRelayTLSServer(int32(relayPort)) })

	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)
	if err := AddForwardRule(src, "127.0.0.1:"+strconv.Itoa(relayPort), echo); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	t.Cleanup(func() { _ = DeleteForwardRule(int32(port)) })

	assertTCPEcho(t, src)
	assertUDPEcho(t, src)
}

func TestTrafficReport(t *testing.T) {
	echo := startEcho(t)
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)
	if err := AddForwardRule(src, "", echo); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	t.Cleanup(func() { _ = DeleteForwardRule(int32(port)) })

	assertTCPEcho(t, src)
	assertUDPEcho(t, src)

	st := statsOf(int32(port))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := st.get(); s.tcpUp > 0 && s.tcpDown > 0 && s.udpUp > 0 && s.udpDown > 0 && s.conns > 0 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("stats not observed for port %d: %+v", port, st.get())
}

// testStats 记录 observer 汇入的统计。
type testStats struct {
	mu sync.Mutex
	v  statVals
}

type statVals struct {
	tcpUp, tcpDown, udpUp, udpDown, conns int64
	fails, active, sessions               int64
}

func statsOf(port int32) *testStats {
	statsMu.Lock()
	defer statsMu.Unlock()
	if portStats[port] == nil {
		portStats[port] = &testStats{}
	}
	return portStats[port]
}

func (s *testStats) get() statVals {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v
}

func (s *testStats) do(f func(v *statVals)) {
	s.mu.Lock()
	f(&s.v)
	s.mu.Unlock()
}

func (s *testStats) AddTCP(up, down int64) {
	s.do(func(v *statVals) { v.tcpUp, v.tcpDown = v.tcpUp+up, v.tcpDown+down })
}

func (s *testStats) AddUDP(up, down int64) {
	s.do(func(v *statVals) { v.udpUp, v.udpDown = v.udpUp+up, v.udpDown+down })
}

func (s *testStats) AddConns(n int64)       { s.do(func(v *statVals) { v.conns += n }) }
func (s *testStats) AddDialFails(n int64)   { s.do(func(v *statVals) { v.fails += n }) }
func (s *testStats) SetActive(n int64)      { s.do(func(v *statVals) { v.active = n }) }
func (s *testStats) SetUDPSessions(n int64) { s.do(func(v *statVals) { v.sessions = n }) }

func TestDeleteForwardRuleReleasesPort(t *testing.T) {
	echo := startEcho(t)
	port := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(port)

	if err := AddForwardRule(src, "", echo); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if err := DeleteForwardRule(int32(port)); err != nil {
		t.Fatalf("delete rule: %v", err)
	}
	if err := DeleteForwardRule(int32(port)); err == nil {
		t.Fatalf("expected not found error on second delete")
	}

	// 端口释放后可以重新监听
	time.Sleep(100 * time.Millisecond)
	if err := AddForwardRule(src, "", echo); err != nil {
		t.Fatalf("re-add rule: %v", err)
	}
	t.Cleanup(func() { _ = DeleteForwardRule(int32(port)) })
	assertTCPEcho(t, src)
}

// ---- helpers ----

// startEcho 在同一个端口上启动 TCP 和 UDP 回显服务。
func startEcho(t *testing.T) string {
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
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
			}
		}()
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

// freePort 返回一个 TCP / UDP 都空闲的端口。
func freePort(t *testing.T) int {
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
	for i := 0; i < 20; i++ { // 服务异步启动，稍等监听就绪
		lastErr = tryTCPEcho(addr)
		if lastErr == nil {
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
	msg := bytes.Repeat([]byte("stander-tcp"), 1000)
	if _, err := c.Write(msg); err != nil {
		return err
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if !bytes.Equal(got, msg) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func assertUDPEcho(t *testing.T, addr string) {
	t.Helper()
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	msg := []byte("stander-udp")
	buf := make([]byte, 1024)
	for i := 0; i < 20; i++ {
		_ = c.SetDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := c.Write(msg); err != nil {
			continue
		}
		n, err := c.Read(buf)
		if err == nil && bytes.Equal(buf[:n], msg) {
			return
		}
	}
	t.Fatalf("udp echo via %s failed", addr)
}

func writeSelfSignedCert(certFile, keyFile string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: testServerName},
		DNSNames:              []string{testServerName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	keyDer, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		panic(err)
	}
	_ = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDer}), 0o600)
}

func TestRelayTLSServerRequiresClientCert(t *testing.T) {
	relayPort := freePort(t)
	if err := AddRelayTLSServer(int32(relayPort)); err != nil {
		t.Fatalf("add relay server: %v", err)
	}
	t.Cleanup(func() { _ = DeleteRelayTLSServer(int32(relayPort)) })

	addr := "127.0.0.1:" + strconv.Itoa(relayPort)
	var err error
	for i := 0; i < 20; i++ {
		var c *tls.Conn
		c, err = tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			// TLS 1.3 下服务端在握手后才校验客户端证书，需要读一次才能拿到拒绝结果
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			_, err = c.Read(make([]byte, 1))
			c.Close()
		}
		if err != nil && !isConnRefused(err) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("expected client certificate error, got %v", err)
	}
}

func TestWriteTLS(t *testing.T) {
	files, err := WriteTLS("CERT", "KEY", "CA", "example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(files.CertFile)) })
	for path, want := range map[string]string{files.CertFile: "CERT", files.KeyFile: "KEY", files.CAFile: "CA"} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("%s: got %q, err %v", path, b, err)
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: unexpected perm %v", path, st.Mode().Perm())
		}
	}
	if files.ServerName != "example" {
		t.Fatalf("unexpected server name %q", files.ServerName)
	}

	// 没有 CA 时不生成 ca 文件
	noCA, err := WriteTLS("CERT", "KEY", "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(noCA.CertFile)) })
	if noCA.CAFile != "" {
		t.Fatalf("expected empty CAFile, got %q", noCA.CAFile)
	}
}

func isConnRefused(err error) bool {
	return strings.Contains(err.Error(), "connection refused")
}
