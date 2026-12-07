package service

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

// 入口 / 出口合并为每台机器一行，只保留可见节点、没有流量的补 0（spec 0017 R6）。
func TestMergeNodeTraffic(t *testing.T) {
	rows := []nodeTrafficRow{
		{NodeID: 1, Role: roleEntry, Up: 10, Down: 90, Raw: 100},
		{NodeID: 2, Role: roleExit, Up: 5, Down: 35, Raw: 40},
		{NodeID: 2, Role: roleEntry, Up: 1, Down: 1, Raw: 2},
		{NodeID: 9, Role: roleExit, Raw: 999}, // 不可见
	}
	got := mergeNodeTraffic(rows, []int64{2, 1, 3})
	want := []struct{ id, up, down, raw, entry, exit int64 }{
		{2, 6, 36, 42, 2, 40},
		{1, 10, 90, 100, 100, 0},
		{3, 0, 0, 0, 0, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		g := got[i]
		if g.NodeId != w.id || g.Up != w.up || g.Down != w.down || g.Raw != w.raw || g.EntryRaw != w.entry || g.ExitRaw != w.exit {
			t.Fatalf("row %d = %+v, want %+v", i, g, w)
		}
	}
	if got := mergeNodeTraffic(nil, nil); len(got) != 0 {
		t.Fatalf("empty = %+v", got)
	}
}

// 规则拆分：入口为该机器记 entry，否则 exit；已删除规则带标记；按流量降序、同量按规则 ID（spec 0017 R7）。
func TestNodeRuleBreakdown(t *testing.T) {
	name := func(s string) *string { return &s }
	rules := map[int64]*entity.Rule{
		1: {ID: 1, RuleName: name("direct")},
		2: {ID: 2, RuleName: name("via"), DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true}},
	}
	rows := []nodeRuleRow{
		{RuleID: 3, NodeID: 5, UserID: 8, Raw: 50}, // 规则查不到（被硬删）：名字为空
		{RuleID: 1, NodeID: 7, UserID: 4, Up: 1, Down: 49, Raw: 50},
		{RuleID: 2, NodeID: 5, UserID: 4, Raw: 300},
	}
	got := nodeRuleBreakdown(rows, 7, rules, map[int32]string{4: "alice"})
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if g := got[0]; g.RuleId != 2 || g.Role != roleExit || !g.Deleted || g.RuleName != "via" || g.Username != "alice" || g.Raw != 300 {
		t.Fatalf("first = %+v", g)
	}
	if g := got[1]; g.RuleId != 1 || g.Role != roleEntry || g.Deleted || g.RuleName != "direct" || g.Up != 1 || g.Down != 49 {
		t.Fatalf("second = %+v", g)
	}
	if g := got[2]; g.RuleId != 3 || g.RuleName != "" || g.Username != "" || g.UserId != 8 {
		t.Fatalf("third = %+v", g)
	}
}

func TestSeriesFrom(t *testing.T) {
	now := time.Date(2026, 12, 7, 18, 25, 0, 0, time.Local)
	if got := seriesFrom(now, 24); !got.Equal(time.Date(2026, 12, 6, 19, 0, 0, 0, time.Local)) {
		t.Fatalf("seriesFrom = %v", got)
	}
}

// 机器过滤同时匹配入口与出口（spec 0017）。
func TestSeriesFilterMachine(t *testing.T) {
	where, args := seriesFilter{From: time.Unix(0, 0), MachineID: 7, UserID: 3}.where()
	if where != "hour >= ? AND (node_id = ? OR exit_node_id = ?) AND user_id = ?" || len(args) != 4 || args[1] != int64(7) || args[2] != int64(7) {
		t.Fatalf("where = %q, args = %v", where, args)
	}
}
