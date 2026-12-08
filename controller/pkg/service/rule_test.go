package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/client"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func TestPageByBilled(t *testing.T) {
	ids := []int64{1, 2, 3, 4, 5}
	billed := map[int64]int64{2: 300, 4: 100, 5: 300} // 1、3 没有流量
	cases := []struct {
		name          string
		asc           bool
		offset, limit int
		want          []int64
	}{
		{name: "desc, ties by id desc", limit: 10, want: []int64{5, 2, 4, 3, 1}},
		{name: "asc, ties by id asc", asc: true, limit: 10, want: []int64{1, 3, 4, 2, 5}},
		{name: "first page", limit: 2, want: []int64{5, 2}},
		{name: "second page", offset: 2, limit: 2, want: []int64{4, 3}},
		{name: "last partial page", offset: 4, limit: 2, want: []int64{1}},
		{name: "past the end", offset: 6, limit: 2, want: []int64{}},
		{name: "negative offset (PageNo=-1)", offset: -2000, limit: 1000, want: []int64{5, 2, 4, 3, 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := slices.Clone(ids)
			got := pageByBilled(in, billed, c.asc, c.offset, c.limit)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	if got := pageByBilled(nil, nil, false, 0, 10); len(got) != 0 {
		t.Fatalf("empty: got %v", got)
	}
}

func TestPortClosedOnAgent(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"ok", nil, true},
		{"agent down", errors.New(`Post "http://10.0.0.1:8123/api/v1/rule?Action=DeleteRule": dial tcp 10.0.0.1:8123: connect: connection refused`), true},
		{"gost service gone", &client.StatusError{Code: 500, Body: `{"Error":"service tcp-8000 not found"}`}, true},
		{"timeout", errors.New(`Post "http://10.0.0.1:8123/api/v1/rule?Action=DeleteRule": context deadline exceeded`), false},
		{"other agent error", &client.StatusError{Code: 500, Body: `{"Error":"boom"}`}, false},
	}
	for _, c := range cases {
		if got := portClosedOnAgent(c.err); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAgentRuleVOs(t *testing.T) {
	ip, chainPort := "10.0.0.2", int32(9000)
	rules := []*entity.Rule{
		{ID: 1, ListenPort: ptrOf(int32(8000)), RemoteAddr: ptrOf("1.1.1.1:443"), Protocol: ptrOf("TCP")},
		{ID: 2, ListenPort: ptrOf(int32(8001)), RemoteAddr: ptrOf("2.2.2.2:443"), Protocol: ptrOf("TLS"), Paused: true},
		{ID: 3, ListenPort: ptrOf(int32(8002)), RemoteAddr: ptrOf("3.3.3.3:443"), Protocol: ptrOf("TLS"),
			Chain: entity.Chain{IP: &ip, Port: &chainPort}},
	}
	got := agentRuleVOs(rules)
	want := []resp.RuleVO{
		{ListenPort: 8000, RemoteAddr: "1.1.1.1:443", ChainType: "TCP"},
		{ListenPort: 8002, RemoteAddr: "3.3.3.3:443", ChainType: "TLS", ChainAddr: "10.0.0.2:9000"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rules, want %d", len(got), len(want))
	}
	for i := range want {
		if *got[i] != want[i] {
			t.Errorf("rule %d: got %+v, want %+v", i, *got[i], want[i])
		}
	}
	if got := agentRuleVOs(nil); got == nil || len(got) != 0 { // 注册响应里是 []，不是 null
		t.Fatalf("empty: got %#v", got)
	}
}

func TestAgentAddRuleOf(t *testing.T) {
	ip, chainPort := "10.0.0.2", int32(9000)
	rule := &entity.Rule{ID: 7, RuleName: ptrOf("game"), NodeID: ptrOf(int64(3)), ChainID: ptrOf(int64(5)),
		ListenPort: ptrOf(int32(8000)), RemoteAddr: ptrOf("1.1.1.1:443"), Protocol: ptrOf("TLS"),
		Chain: entity.Chain{IP: &ip, Port: &chainPort}}
	want := req.AddRuleReq{RuleName: "game", ListenPort: 8000, RemoteAddr: "1.1.1.1:443", ChainAddr: "10.0.0.2:9000",
		ChainType: "TLS", NodeId: 3, ChainId: 5}
	if got := agentAddRuleOf(rule); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// 历史数据：chain_id / protocol 为 NULL、无隧道
	legacy := &entity.Rule{ID: 8, NodeID: ptrOf(int64(3)), ListenPort: ptrOf(int32(8001)), RemoteAddr: ptrOf("2.2.2.2:80")}
	want = req.AddRuleReq{ListenPort: 8001, RemoteAddr: "2.2.2.2:80", NodeId: 3}
	if got := agentAddRuleOf(legacy); got != want {
		t.Fatalf("legacy: got %+v, want %+v", got, want)
	}
}

func TestPortTakenError(t *testing.T) {
	if got := portTakenError(8000, &entity.Rule{ID: 3, RuleName: ptrOf("game")}).Error(); got != "端口 8000 已被规则「game」占用" {
		t.Errorf("running: %q", got)
	}
	if got := portTakenError(8000, &entity.Rule{ID: 3, Paused: true}).Error(); got != "端口 8000 已被规则「#3」（已暂停）占用" {
		t.Errorf("paused unnamed: %q", got)
	}
}

func ptrOf[T any](v T) *T { return &v }
