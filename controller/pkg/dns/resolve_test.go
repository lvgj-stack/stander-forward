package dns

import (
	"context"
	"net"
	"slices"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestLookupTimeout(t *testing.T) {
	for _, err := range []error{context.DeadlineExceeded, &net.DNSError{IsTimeout: true}} {
		if got := lookupError(err); got != "查询超时" {
			t.Errorf("lookupError(%v) = %q", err, got)
		}
	}
}

// 仅使用本地 UDP 应答，覆盖多种查询并发返回成功、空结果、服务器错误。
func TestResolve(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, peer, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if err := msg.Unpack(buf[:n]); err != nil || len(msg.Questions) != 1 {
				t.Errorf("unexpected question: %v", err)
				return
			}
			q := msg.Questions[0]
			msg.Response = true
			msg.RecursionAvailable = true
			msg.Additionals = nil
			var body dnsmessage.ResourceBody
			switch q.Type {
			case dnsmessage.TypeA:
				body = &dnsmessage.AResource{A: [4]byte{192, 0, 2, 4}}
			case dnsmessage.TypeMX:
				body = &dnsmessage.MXResource{Pref: 10, MX: dnsmessage.MustNewName("mail.example.com.")}
			case dnsmessage.TypeTXT:
				body = &dnsmessage.TXTResource{TXT: []string{"hello", " world"}}
			case dnsmessage.TypeNS:
				msg.RCode = dnsmessage.RCodeServerFailure
			}
			if body != nil {
				msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type}, Body: body}}
			}
			reply, err := msg.Pack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.WriteTo(reply, peer)
		}
	}()
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "udp4", conn.LocalAddr().String())
	}}
	got := Resolve(t.Context(), resolver, "www.example.com")
	want := []Answer{
		{Type: "A", Values: []string{"192.0.2.4"}}, {Type: "AAAA"}, {Type: "CNAME"},
		{Type: "MX", Values: []string{"10 mail.example.com."}}, {Type: "TXT", Values: []string{"hello world"}},
		{Type: "NS", Error: "解析器查询失败"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, a := range want {
		if a.Type != got[i].Type || !slices.Equal(a.Values, got[i].Values) || got[i].Error != a.Error {
			t.Errorf("answer %d: got %+v want %+v", i, got[i], a)
		}
	}
}
