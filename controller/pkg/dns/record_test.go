package dns

import (
	"strings"
	"testing"
)

func TestDomainName(t *testing.T) {
	for input, want := range map[string]string{
		" EXAMPLE.COM. ":         "example.com",
		"例子.测试":                  "xn--fsqu00a.xn--0zwm56d",
		"edge-1.cdn.example.com": "edge-1.cdn.example.com",
	} {
		if got, err := DomainName(input); err != nil || got != want {
			t.Errorf("DomainName(%q) = %q, %v", input, got, err)
		}
	}
	for _, bad := range []string{"", ".", "localhost", "192.0.2.1", "::1", "https://example.com", "a.b:443",
		"-x.com", "x-.com", "a..b", "a.b..", "*.example.com", "a_b.org", strings.Repeat("a", 64) + ".org"} {
		if _, err := DomainName(bad); err == nil {
			t.Errorf("accepted domain %q", bad)
		}
	}
}

func TestRecordName(t *testing.T) {
	for host, want := range map[string]string{
		"@": "example.com", "Edge.EU": "edge.eu.example.com", "*.eu": "*.eu.example.com",
		"_acme-challenge": "_acme-challenge.example.com", "例子": "xn--fsqu00a.example.com",
	} {
		if got, err := RecordName("example.com", host); err != nil || got != want {
			t.Errorf("RecordName(%q) = %q, %v", host, got, err)
		}
	}
	for _, bad := range []string{"", "@.a", "a.*", "a/b", "../", "a..b", "a.", "bad:80", strings.Repeat("a.", 120) + "abc"} {
		if _, err := RecordName("example.com", bad); err == nil {
			t.Errorf("accepted host %q", bad)
		}
	}
}

func TestRecordValidation(t *testing.T) {
	zero, invalid := 0, 65536
	for _, tt := range []struct {
		record Record
		want   string
	}{
		{Record{Type: "A", Content: " 192.0.2.10 ", TTL: 60}, "192.0.2.10"},
		{Record{Type: "AAAA", Content: "2001:0db8::1", TTL: 86400}, "2001:db8::1"},
		{Record{Type: "CNAME", Content: "Backend.EXAMPLE.org.", TTL: 1, Proxied: true}, "backend.example.org"},
		{Record{Type: "MX", Content: "mx.example.org", Priority: &zero, TTL: 1}, "mx.example.org"},
		{Record{Type: "TXT", Content: `a"b`, TTL: 1}, `"a\"b"`},
		{Record{Type: "TXT", Content: `"one" "two"`, TTL: 1}, `"one" "two"`},
	} {
		if err := tt.record.normalize(); err != nil || tt.record.Content != tt.want {
			t.Errorf("%+v, want %q, err %v", tt.record, tt.want, err)
		}
	}
	for _, r := range []Record{
		{Type: "A", Content: "::1", TTL: 1}, {Type: "AAAA", Content: "192.0.2.1", TTL: 1},
		{Type: "AAAA", Content: "fe80::1%abc", TTL: 1}, {Type: "AAAA", Content: "::ffff:192.0.2.1", TTL: 1},
		{Type: "CNAME", Name: "a.example", Content: "A.example.", TTL: 1}, {Type: "CNAME", Content: "1.2.3.4", TTL: 1},
		{Type: "MX", Content: "mx.example", TTL: 1}, {Type: "MX", Content: "mx.example", TTL: 1, Priority: &invalid},
		{Type: "TXT", Content: "abc", TTL: 1, Proxied: true}, {Type: "TXT", Content: " ", TTL: 1}, {Type: "NS", Content: "a.example", TTL: 1},
		{Type: "A", Content: "192.0.2.1", TTL: 59}, {Type: "A", Content: "192.0.2.1", TTL: 86401},
		{Type: "A", Content: "192.0.2.1", TTL: 60, Proxied: true},
	} {
		if err := r.normalize(); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}
