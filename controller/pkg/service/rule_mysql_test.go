//go:build mysql

// 规则列表筛选的集成测试（spec 0014），运行方式见 stats_mysql_test.go 头部。
package service

import (
	"context"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func TestMySQLListRules(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()

	n1 := &entity.Node{NodeName: ptr("tokyo"), Key: ptr("k1")}
	n2 := &entity.Node{NodeName: ptr("osaka"), Key: ptr("k2")}
	db.Create(n1)
	db.Create(n2)
	c1 := &entity.Chain{NodeID: n2.ID}
	db.Create(c1)
	rule := func(name string, node, chain *int64, port int32, addr string, uid int32) *entity.Rule {
		r := &entity.Rule{RuleName: ptr(name), NodeID: node, ChainID: chain, ListenPort: ptr(port), RemoteAddr: ptr(addr), UserID: ptr(uid)}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	rDirect := rule("game-direct", &n1.ID, ptr(int64(0)), 8000, "1.1.1.1:443", 3)
	rNull := rule("legacy", &n1.ID, nil, 8001, "a_b.example.com:80", 3) // 历史数据 chain_id 为 NULL
	rVia := rule("game-via", &n1.ID, &c1.ID, 8002, "2.2.2.2:443", 4)
	rOther := rule("web", &n2.ID, ptr(int64(0)), 8000, "abb.example.com:80", 4)

	cases := []struct {
		name string
		uid  int32
		role string
		r    req.ListRuleReq
		want []int64
	}{
		{"no filter", 1, common.SUPER_ADMIN, req.ListRuleReq{}, []int64{rDirect.ID, rNull.ID, rVia.ID, rOther.ID}},
		{"node", 1, common.SUPER_ADMIN, req.ListRuleReq{NodeId: n2.ID}, []int64{rOther.ID}},
		{"chain", 1, common.SUPER_ADMIN, req.ListRuleReq{ChainId: c1.ID}, []int64{rVia.ID}},
		{"direct incl. NULL", 1, common.SUPER_ADMIN, req.ListRuleReq{ChainId: req.ListRuleDirect}, []int64{rDirect.ID, rNull.ID, rOther.ID}},
		{"port", 1, common.SUPER_ADMIN, req.ListRuleReq{ListenPort: 8000}, []int64{rDirect.ID, rOther.ID}},
		{"remote addr contains", 1, common.SUPER_ADMIN, req.ListRuleReq{RemoteAddr: ":443"}, []int64{rDirect.ID, rVia.ID}},
		{"remote addr _ is literal", 1, common.SUPER_ADMIN, req.ListRuleReq{RemoteAddr: "a_b"}, []int64{rNull.ID}},
		{"admin by user", 1, common.SUPER_ADMIN, req.ListRuleReq{UserId: 4}, []int64{rVia.ID, rOther.ID}},
		{"user ignores UserId", 3, "USER", req.ListRuleReq{UserId: 4}, []int64{rDirect.ID, rNull.ID}},
		{"combined", 1, common.SUPER_ADMIN, req.ListRuleReq{RuleName: "game", ChainId: req.ListRuleDirect, ListenPort: 8000}, []int64{rDirect.ID}},
		{"user combined", 4, "USER", req.ListRuleReq{ListenPort: 8000}, []int64{rOther.ID}},
		// 直连条件是 OR，必须带括号，否则会把其他节点 / 其他用户 chain_id 为 NULL 的规则漏出来
		{"direct + node", 1, common.SUPER_ADMIN, req.ListRuleReq{NodeId: n2.ID, ChainId: req.ListRuleDirect}, []int64{rOther.ID}},
		{"user direct", 4, "USER", req.ListRuleReq{ChainId: req.ListRuleDirect}, []int64{rOther.ID}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := c.r
			res, err := listRule(ctx, webCtx(c.uid, c.role), &r)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, rl := range res.Rules {
				got = append(got, rl.ID)
			}
			sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
			if len(got) != len(c.want) || res.TotalCount != int64(len(c.want)) {
				t.Fatalf("got %v (total %d), want %v", got, res.TotalCount, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
		})
	}
}

// 按时间段计费流量排序（spec 0018）。
func TestMySQLListRulesRangeTraffic(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()

	n1 := &entity.Node{NodeName: ptr("tokyo"), Key: ptr("k1")}
	n2 := &entity.Node{NodeName: ptr("osaka"), Key: ptr("k2")}
	db.Create(n1)
	db.Create(n2)
	rule := func(name string, node *entity.Node, uid int32) *entity.Rule {
		r := &entity.Rule{RuleName: ptr(name), NodeID: &node.ID, ListenPort: ptr(int32(8000)), RemoteAddr: ptr("1.1.1.1:443"), UserID: ptr(uid)}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	r1 := rule("r1", n1, 3)
	r2 := rule("r2", n1, 4)
	r3 := rule("r3", n2, 3)
	r4 := rule("r4", n1, 3) // 只有当前小时有流量
	r5 := rule("r5", n2, 4) // 只有 d2 有流量
	gone := rule("gone", n1, 3)
	if err := db.Delete(gone).Error; err != nil { // 软删除：小时表里有数据，也不能出现在列表里
		t.Fatal(err)
	}

	d1 := dayOf(time.Now()).AddDate(0, 0, -2)
	d2 := d1.AddDate(0, 0, 1)
	d3 := d2.AddDate(0, 0, 1) // 今天零点
	insert := func(r *entity.Rule, hour time.Time, billed int64) {
		t.Helper()
		err := db.Exec(`INSERT INTO rule_traffic_hourly (rule_id, hour, node_id, user_id, raw_bytes, billed_bytes) VALUES (?, ?, ?, ?, ?, ?)`,
			r.ID, hour, *r.NodeID, *r.UserID, billed, billed).Error
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(r1, d1.Add(-time.Hour), 100000) // 前一天最后一小时：不计入 d1
	insert(r1, d1, 100)
	insert(r1, d2, 5000) // To 所在整点：不计入 d1
	insert(r2, d1.Add(5*time.Hour), 300)
	insert(r3, d1.Add(23*time.Hour), 200)
	insert(r5, d2, 9999)                   // 昨天零点：永远不在「最近 24 小时」内
	insert(r4, hourOf(time.Now()), 1)      // 当前小时
	insert(gone, d1.Add(time.Hour), 1<<40) // 已删除规则

	day1 := func(r req.ListRuleReq) req.ListRuleReq {
		r.OrderBy, r.From, r.To = req.ListRuleOrderRangeTraffic, d1.Unix(), d2.Unix()
		return r
	}
	cases := []struct {
		name  string
		uid   int32
		role  string
		r     req.ListRuleReq
		want  []int64
		total int64
	}{
		{"desc, zeros by id desc", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{}), []int64{r2.ID, r3.ID, r1.ID, r5.ID, r4.ID}, 5},
		{"asc", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{Asc: true}), []int64{r4.ID, r5.ID, r1.ID, r3.ID, r2.ID}, 5},
		{"page 2", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{PageNo: 2, PageSize: 2}), []int64{r1.ID, r5.ID}, 5},
		{"page past end", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{PageNo: 4, PageSize: 2}), nil, 5},
		{"all pages (PageNo -1)", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{PageNo: -1}), []int64{r2.ID, r3.ID, r1.ID, r5.ID, r4.ID}, 5},
		{"two days", 1, common.SUPER_ADMIN,
			req.ListRuleReq{OrderBy: req.ListRuleOrderRangeTraffic, From: d1.Unix(), To: d3.Unix()},
			[]int64{r5.ID, r1.ID, r2.ID, r3.ID, r4.ID}, 5},
		{"last 24h by default", 1, common.SUPER_ADMIN, req.ListRuleReq{OrderBy: req.ListRuleOrderRangeTraffic},
			[]int64{r4.ID, r5.ID, r3.ID, r2.ID, r1.ID}, 5},
		{"node filter", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{NodeId: n1.ID}), []int64{r2.ID, r1.ID, r4.ID}, 3},
		{"admin by user", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{UserId: 3}), []int64{r3.ID, r1.ID, r4.ID}, 3},
		{"user only own", 3, "USER", day1(req.ListRuleReq{}), []int64{r3.ID, r1.ID, r4.ID}, 3},
		{"user ignores UserId", 4, "USER", day1(req.ListRuleReq{UserId: 3}), []int64{r2.ID, r5.ID}, 2},
		{"no match", 1, common.SUPER_ADMIN, day1(req.ListRuleReq{RuleName: "nope"}), nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := c.r
			res, err := listRule(ctx, webCtx(c.uid, c.role), &r)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, rl := range res.Rules {
				got = append(got, rl.ID)
				if rl.Node.ID != *rl.NodeID { // 与原分页一样预加载入口节点
					t.Fatalf("rule %d: node not preloaded", rl.ID)
				}
			}
			if !slices.Equal(got, c.want) || res.TotalCount != c.total {
				t.Fatalf("got %v (total %d), want %v (total %d)", got, res.TotalCount, c.want, c.total)
			}
		})
	}

	// R3：时间段不合法 / 超过 90 天报错；其它 OrderBy 忽略 From / To
	for _, c := range []struct {
		name string
		r    req.ListRuleReq
		want error
	}{
		{"to only", req.ListRuleReq{OrderBy: req.ListRuleOrderRangeTraffic, To: d2.Unix()}, errBadRange},
		{"to before from", req.ListRuleReq{OrderBy: req.ListRuleOrderRangeTraffic, From: d2.Unix(), To: d1.Unix()}, errBadRange},
		{"over 90 days", req.ListRuleReq{OrderBy: req.ListRuleOrderRangeTraffic, From: d1.AddDate(0, 0, -100).Unix()}, errRangeTooLarge},
		{"ignored without range order", req.ListRuleReq{From: -1, To: -1}, nil},
		{"ignored with traffic order", req.ListRuleReq{OrderBy: "traffic", From: -1}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.r
			res, err := listRule(ctx, webCtx(1, common.SUPER_ADMIN), &r)
			if err != c.want {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if err == nil && res.TotalCount != 5 {
				t.Fatalf("total = %d", res.TotalCount)
			}
		})
	}
}
