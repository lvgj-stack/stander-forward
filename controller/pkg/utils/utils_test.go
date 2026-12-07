package utils

import (
	"net"
	"testing"
)

func TestMd5Hash(t *testing.T) {
	if got := Md5Hash("123456"); got != "e10adc3949ba59abbe56e057f20f883e" {
		t.Errorf("Md5Hash() = %s", got)
	}
}

func TestGenIpAndPort(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4": "1.2.3.4:80",
		"::1":     "[::1]:80",
	}
	for ip, want := range cases {
		if got := GenIpAndPort(ip, 80); got != want {
			t.Errorf("GenIpAndPort(%q) = %q, want %q", ip, got, want)
		}
	}
}

func TestIsPrivateIP(t *testing.T) {
	for ip, want := range map[string]bool{"10.0.0.1": true, "192.168.1.1": true, "8.8.8.8": false} {
		if got := IsPrivateIP(ip); got != want {
			t.Errorf("IsPrivateIP(%q) = %v, want %v", ip, got, want)
		}
	}
}

func TestHandleTcpping(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
		}
	}()
	if _, err := HandleTcpping(ln.Addr().String()); err != nil {
		t.Errorf("HandleTcpping() err = %v", err)
	}
}
