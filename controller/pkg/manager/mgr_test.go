package manager

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/forward"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
)

func setAgent(t *testing.T, a *config.Agent) {
	t.Helper()
	config.SetConfig(&config.Config{Agent: a})
	t.Cleanup(func() { config.SetConfig(nil) })
}

func setRelayTLS(t *testing.T) {
	t.Helper()
	b, err := relaytls.Generate(relaytls.DefaultServerName)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := forward.NewRelayTLS([]byte(b.Cert), []byte(b.Key), []byte(b.CA), b.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	forward.SetRelayTLS(rt)
	t.Cleanup(func() { forward.SetRelayTLS(nil) })
}

// 原生模式：TLS 中转链 + 经它转发的规则，重复端口报 already exists，删除后端口释放。
func TestNativeRuleViaTLSChain(t *testing.T) {
	setAgent(t, &config.Agent{EnableUdp: true})
	setRelayTLS(t)
	echo := startEcho(t)

	chainPort := freePort(t)
	if err := AddChain(int32(chainPort), common.TLSConnector); err != nil {
		t.Fatalf("add chain: %v", err)
	}
	t.Cleanup(func() { _ = DelPort(int32(chainPort), ChainPortType) })
	if err := AddChain(int32(chainPort), common.TLSConnector); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected already exists, got %v", err)
	}

	rulePort := freePort(t)
	src := "127.0.0.1:" + strconv.Itoa(rulePort)
	if err := AddRule(src, "127.0.0.1:"+strconv.Itoa(chainPort), echo, common.TLSConnector); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if err := AddRule(src, "", echo, common.TCPConnector); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected already exists, got %v", err)
	}
	assertTCPEcho(t, src)

	if err := DelPort(int32(rulePort), ServicePortType); err != nil {
		t.Fatalf("del rule: %v", err)
	}
	// 不存在的端口与旧版一致返回 nil
	if err := DelPort(int32(rulePort), ServicePortType); err != nil {
		t.Fatalf("del missing rule: %v", err)
	}
	// 端口已释放，可以用另一种类型重新添加
	if err := AddRule(src, "", echo, ""); err != nil {
		t.Fatalf("re-add rule: %v", err)
	}
	t.Cleanup(func() { _ = DelPort(int32(rulePort), ServicePortType) })
	assertTCPEcho(t, src)
}

// gost 模式下 TCP 中转链由原生实现提供，DelPort 必须能删掉它（旧实现只删 gost 服务，监听泄漏）。
func TestDelPortNativeChainInGostMode(t *testing.T) {
	setAgent(t, &config.Agent{EnableGost: true})
	port := freePort(t)
	if err := AddChain(int32(port), common.TCPConnector); err != nil {
		t.Fatalf("add chain: %v", err)
	}
	if err := DelPort(int32(port), ChainPortType); err != nil {
		t.Fatalf("del chain: %v", err)
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("port not released: %v", err)
	}
	ln.Close()
}

func TestTLSWithoutRelayCert(t *testing.T) {
	setAgent(t, &config.Agent{})
	forward.SetRelayTLS(nil)
	port := int32(freePort(t))
	if err := AddChain(port, common.TLSConnector); !errors.Is(err, forward.ErrRelayTLSNotConfigured) {
		t.Fatalf("AddChain: expected ErrRelayTLSNotConfigured, got %v", err)
	}
	if err := AddRule("127.0.0.1:"+strconv.Itoa(int(port)), "127.0.0.1:1", "127.0.0.1:2", common.TLSConnector); !errors.Is(err, forward.ErrRelayTLSNotConfigured) {
		t.Fatalf("AddRule: expected ErrRelayTLSNotConfigured, got %v", err)
	}
	// 没有证书不影响 TLS 类型但不经中转的规则，也不影响 TCP
	echo := startEcho(t)
	src := "127.0.0.1:" + strconv.Itoa(int(port))
	if err := AddRule(src, "", echo, common.TLSConnector); err != nil {
		t.Fatalf("direct tls-type rule: %v", err)
	}
	t.Cleanup(func() { _ = DelPort(port, ServicePortType) })
	assertTCPEcho(t, src)
}

func TestUnsupportedType(t *testing.T) {
	setAgent(t, &config.Agent{})
	if err := AddRule("127.0.0.1:0", "", "127.0.0.1:1", "QUIC"); err == nil {
		t.Fatal("expected error for unsupported rule type")
	}
	if err := AddChain(0, "QUIC"); err == nil {
		t.Fatal("expected error for unsupported chain type")
	}
}

// ---- helpers ----

func startEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String()
}

// freePort 返回一个 TCP / UDP 都空闲的端口。
func freePort(t *testing.T) int {
	t.Helper()
	for i := 0; i < 10; i++ {
		ln, err := net.Listen("tcp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		pc, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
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
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	msg := bytes.Repeat([]byte("stander"), 1000)
	if _, err := c.Write(msg); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatalf("tcp echo via %s: %v", addr, err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("tcp echo via %s: mismatch", addr)
	}
}
