package client

import "testing"

func TestActionURL(t *testing.T) {
	cases := []struct {
		addr, want string
	}{
		// host:port：与 v1.0.3 完全一致（控制面调用 agent 也走这里）
		{"sf.byte.gs:8123", "http://sf.byte.gs:8123/api/v1/node?Action=RegisterNode"},
		{"10.0.0.1:18123", "http://10.0.0.1:18123/api/v1/node?Action=RegisterNode"},
		{"[::1]:18123", "http://[::1]:18123/api/v1/node?Action=RegisterNode"},
		// base URL
		{"https://sf.byte.gs", "https://sf.byte.gs/api/v1/node?Action=RegisterNode"},
		{"https://sf.byte.gs/", "https://sf.byte.gs/api/v1/node?Action=RegisterNode"},
		{"http://sf.byte.gs:8123", "http://sf.byte.gs:8123/api/v1/node?Action=RegisterNode"},
		{"https://example.com/stander/", "https://example.com/stander/api/v1/node?Action=RegisterNode"},
	}
	for _, c := range cases {
		if got := actionURL(c.addr, "node", "RegisterNode"); got != c.want {
			t.Errorf("actionURL(%q) = %q, want %q", c.addr, got, c.want)
		}
	}
}

func TestNormalizeControllerAddr(t *testing.T) {
	ok := map[string]string{
		"sf.byte.gs:8123":               "sf.byte.gs:8123",
		"https://sf.byte.gs":            "https://sf.byte.gs",
		"https://sf.byte.gs/":           "https://sf.byte.gs",
		"HTTPS://sf.byte.gs":            "HTTPS://sf.byte.gs",
		"http://1.2.3.4:8123":           "http://1.2.3.4:8123",
		"https://example.com/stander//": "https://example.com/stander",
	}
	for in, want := range ok {
		got, err := NormalizeControllerAddr(in)
		if err != nil || got != want {
			t.Errorf("NormalizeControllerAddr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"",
		"ftp://sf.byte.gs",
		"https://",
		"https:///api",
		"https://sf.byte.gs?x=1",
		"https://sf.byte.gs/#frag",
		"https://user:pass@sf.byte.gs",
	}
	for _, in := range bad {
		if got, err := NormalizeControllerAddr(in); err == nil {
			t.Errorf("NormalizeControllerAddr(%q) = %q, want error", in, got)
		}
	}
}
