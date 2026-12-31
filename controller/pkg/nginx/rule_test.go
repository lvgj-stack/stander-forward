package nginx

import (
	"strings"
	"testing"
)

func TestRuleSite(t *testing.T) {
	s := RuleSite{RuleID: 42, Name: "relay.example.org", Target: "192.0.2.10:8080", Mode: "http"}
	conf, err := s.Config()
	if err != nil || !strings.Contains(conf, "proxy_pass http://192.0.2.10:8080;") {
		t.Fatal(conf, err)
	}
	p := policy
	if p.validate(conf) == nil {
		t.Fatal("ordinary editor accepted rule target")
	}
	p.ruleTarget = s.Target
	if err := p.validate(conf); err != nil {
		t.Fatal(err)
	}
	c := Client{policy: policy}
	cm := configMap{Data: map[string]string{s.File(): conf}}
	cm.Metadata.Version = "1"
	snap := c.snapshot(&cm)
	if snap.Files[0].Editable {
		t.Fatal("managed file editable")
	}
	if _, err := c.Apply(t.Context(), Change{Name: s.File(), Delete: true}, 1, true); err == nil {
		t.Fatal("manual delete")
	}
	if _, err := s.Inspect(snap, false, false); err == nil {
		t.Fatal("took over existing file")
	}
	if ok, err := s.Inspect(snap, true, false); !ok || err != nil {
		t.Fatal(err)
	}
	snap.Files[0].Content += "\n"
	if _, err := s.Inspect(snap, true, true); err == nil {
		t.Fatal("deleted modified file")
	}
	snap.Files[0].Name = "other.conf"
	if _, err := s.Inspect(snap, false, false); err == nil {
		t.Fatal("duplicate site")
	}
	for _, target := range []string{"127.0.0.1:80", "[::1]:80", "172.16.0.1:8080", "node.internal:80", "192.0.2.1:90;", "169.254.169.254:80", "192.0.2.1:0"} {
		s.Target = target
		if _, err := s.Config(); err == nil {
			t.Error(target)
		}
	}
	s.Target = "[2001:db8::1]:8443"
	s.Mode = "https"
	p.ruleTarget = s.Target
	conf, err = s.Config()
	if err != nil || !strings.Contains(conf, "proxy_ssl_verify on;") || !strings.Contains(conf, "proxy_ssl_name $host;") {
		t.Fatal(conf, err)
	}
	if err = p.validate(conf); err != nil {
		t.Fatal(err)
	}
	s.Name = "relay.example.org; include /key"
	if _, err := s.Config(); err == nil {
		t.Fatal("invalid host")
	}
}
