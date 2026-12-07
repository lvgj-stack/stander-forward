//go:build mysql

// 规则列表筛选的集成测试（spec 0013），运行方式见 stats_mysql_test.go 头部。
package service

import (
	"context"
	"sort"
	"testing"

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
