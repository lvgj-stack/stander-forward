package service

import (
	"errors"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/relaytls"
)

func TestPageOf(t *testing.T) {
	cases := []struct{ no, size, offset, limit int32 }{
		{0, 0, 0, 10},
		{2, 20, 20, 20},
		{-1, 10, -2000, 1000}, // 与历史行为一致：PageNo=-1 时 offset 为负，gorm 视为不设 offset
	}
	for _, c := range cases {
		offset, limit := pageOf(c.no, c.size)
		if offset != int(c.offset) || limit != int(c.limit) {
			t.Errorf("pageOf(%d, %d) = (%d, %d), want (%d, %d)", c.no, c.size, offset, limit, c.offset, c.limit)
		}
	}
}

func TestAddPeriod(t *testing.T) {
	base := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		period  entity.PlanPeriod
		n, days int
		want    time.Time
	}{
		{entity.Month, 1, 0, base.AddDate(0, 1, 0)},
		{entity.Quarter, 1, 0, base.AddDate(0, 3, 0)},
		{entity.HalfYear, -1, -1, base.AddDate(0, -6, -1)},
		{entity.Year, -1, -1, base.AddDate(-1, 0, -1)},
		{entity.PlanPeriod(99), -1, -1, base},
	}
	for _, c := range cases {
		if got := addPeriod(base, c.period, c.n, c.days); !got.Equal(c.want) {
			t.Errorf("addPeriod(%v, %d, %d) = %v, want %v", c.period, c.n, c.days, got, c.want)
		}
	}
}

func TestRelayTLSFor(t *testing.T) {
	b := &relaytls.Bundle{CA: "ca", Cert: "cert", Key: "key", ServerName: "stander-relay"}
	if got := relayTLSFor(nil); got != nil {
		t.Fatalf("no bundle: %+v", got)
	}
	got := relayTLSFor(b)
	if got == nil || got.Key != "key" || got.CA != "ca" || got.ServerName != "stander-relay" {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestAgentAlreadyRemoved(t *testing.T) {
	wrap := func(body string) error {
		return errors.New("status not equal 200 failed, addr: 1.2.3.4:18123, group: rule, action: DeleteRule, response: " + body)
	}
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{wrap(`{"Error":"service tcp-13302 not found"}`), true},  // 内置 gost 的 agent
		{wrap(`{"Error":"service chain-8001 not found"}`), true}, // 内置 gost 的 agent，中转链
		{wrap(`{"Error":"object not found"}`), false},            // v1.0.3 经 gost API 的报错，不再兼容（spec 0012）
		{wrap(`{"Error":"address already in use"}`), false},
		{wrap(`{"Error":"action not found"}`), false},
		{errors.New("dial tcp 1.2.3.4:18123: connect: connection refused"), false},
	}
	for _, c := range cases {
		if got := agentAlreadyRemoved(c.err); got != c.want {
			t.Errorf("agentAlreadyRemoved(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestLikeContains(t *testing.T) {
	cases := map[string]string{
		"tokyo":    "%tokyo%",
		"1.2.3.4:": "%1.2.3.4:%",
		"50%":      `%50\%%`,
		"a_b":      `%a\_b%`,
		`c:\x`:     `%c:\\x%`,
	}
	for in, want := range cases {
		if got := likeContains(in); got != want {
			t.Errorf("likeContains(%q) = %q, want %q", in, got, want)
		}
	}
}
