//go:build mysql

// 入口可选出口的集成测试（spec 0020），运行方式见 stats_mysql_test.go 头部。
package service

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

// fakeAgent 模拟 agent：所有 action 都成功，记录调用次数。
func fakeAgent(t *testing.T) (ip string, port int32, calls *atomic.Int32) {
	t.Helper()
	calls = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"Result":{}}`))
	}))
	t.Cleanup(srv.Close)
	host, p, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return host, int32(n), calls
}

func TestMySQLNodeExits(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	admin := webCtx(1, common.SUPER_ADMIN)
	agentIP, agentPort, agentCalls := fakeAgent(t)

	node := func(name, typ string) *entity.Node {
		n := &entity.Node{NodeName: ptr(name), NodeType: ptr(typ), Key: ptr("k-" + name), ManagerIP: agentIP, Port: ptr(agentPort)}
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	entryA, entryB := node("entry-a", "inbound"), node("entry-b", "inbound")
	hk, jp, sg := node("hk", "outbound"), node("jp", "outbound"), node("sg", "outbound")
	chain := func(name string, n *entity.Node, port int32) *entity.Chain {
		c := &entity.Chain{ChainName: ptr(name), NodeID: n.ID, IP: ptr("10.0.0." + strconv.Itoa(int(n.ID))), Port: ptr(port), Protocol: ptr("TCP")}
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
		// 超级管理员创建的中转链授权给本人（与 addChain 一致）
		db.Create(&entity.UserRoleChainMapping{UserID: ptr(int32(1)), ChainID: int32(c.ID)})
		return c
	}
	cHK, cJP, cSG := chain("via-hk", hk, 9001), chain("via-jp", jp, 9002), chain("via-sg", sg, 9003)
	deleted := map[int64]bool{} // 已删除的节点：其上的中转链仍会返回（删除节点不删中转链），但预加载不到节点

	chainsOf := func(n *entity.Node) []int64 {
		t.Helper()
		res, err := listNodeChainRelationShips(ctx, admin, &req.ListNodeChainRelationShipsReq{NodeId: n.ID})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, c := range res.Chains {
			if c.Node.NodeName == nil && !deleted[c.NodeID] { // 出口名称要预加载，前端下拉 / 展开行显示
				t.Fatalf("chain %d: exit node not preloaded", c.ID)
			}
			ids = append(ids, c.ID)
		}
		slices.Sort(ids)
		return ids
	}
	set := func(n *entity.Node, exits ...int64) error {
		_, err := setNodeExits(ctx, admin, &req.SetNodeExitsReq{NodeId: n.ID, ExitNodeIds: exits})
		return err
	}
	listed := func() map[int64][]int64 {
		t.Helper()
		res, err := listNodeExits(ctx, admin, &req.EmptyReq{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64][]int64{}
		for _, n := range res.Nodes {
			out[n.NodeId] = n.ExitNodeIds
		}
		return out
	}
	port := int32(10000)
	addRuleVia := func(n *entity.Node, c *entity.Chain) error {
		port++
		chainID := int64(0)
		if c != nil {
			chainID = c.ID
		}
		_, err := addRule(ctx, admin, &req.AddRuleReq{RuleName: "r", NodeId: n.ID, ChainId: chainID, ListenPort: port, RemoteAddr: "1.1.1.1:443"})
		return err
	}
	wantDenied := func(err error, exit string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "不能使用出口「"+exit+"」") {
			t.Fatalf("err = %v, want denied for exit %s", err, exit)
		}
	}

	// R1：未配置时与原来一致，可选全部出口
	all := []int64{cHK.ID, cJP.ID, cSG.ID}
	if got := chainsOf(entryA); !slices.Equal(got, all) {
		t.Fatalf("no config: chains = %v, want %v", got, all)
	}
	if len(listed()) != 0 {
		t.Fatalf("no config: ListNodeExits = %v", listed())
	}
	if err := addRuleVia(entryA, cJP); err != nil {
		t.Fatalf("no config: add rule via jp: %v", err)
	}

	// R6：非法配置报错，不改动原配置
	if err := set(entryA, hk.ID); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"inbound as exit": set(entryA, entryB.ID),
		"missing exit":    set(entryA, 9999),
		"self":            set(hk, hk.ID),
		"missing entry":   func() error { _, err := setNodeExits(ctx, admin, &req.SetNodeExitsReq{NodeId: 9999}); return err }(),
	} {
		if err == nil {
			t.Fatalf("%s: want error", name)
		}
	}
	if got := listed(); !slices.Equal(got[entryA.ID], []int64{hk.ID}) || len(got) != 1 {
		t.Fatalf("after invalid sets: %v", got)
	}

	// R2 / R5：整体替换、去重；只返回可选出口上的中转链，其它入口不受影响
	if err := set(entryA, jp.ID, hk.ID, hk.ID); err != nil {
		t.Fatal(err)
	}
	if got := listed(); !slices.Equal(got[entryA.ID], []int64{hk.ID, jp.ID}) {
		t.Fatalf("ListNodeExits = %v", got)
	}
	if got := chainsOf(entryA); !slices.Equal(got, []int64{cHK.ID, cJP.ID}) {
		t.Fatalf("limited: chains = %v", got)
	}
	if got := chainsOf(entryB); !slices.Equal(got, all) {
		t.Fatalf("other entry: chains = %v", got)
	}

	// R3：新建规则用不在可选出口上的中转链被拒绝，不下发 agent、不写库；直连与可选出口照常
	var before int64
	db.Model(&entity.Rule{}).Count(&before)
	callsBefore := agentCalls.Load()
	wantDenied(addRuleVia(entryA, cSG), "sg")
	var after int64
	db.Model(&entity.Rule{}).Count(&after)
	if after != before || agentCalls.Load() != callsBefore {
		t.Fatalf("denied add rule must not write db / call agent: rules %d -> %d, calls %d -> %d", before, after, callsBefore, agentCalls.Load())
	}
	if err := addRuleVia(entryA, nil); err != nil {
		t.Fatalf("direct rule: %v", err)
	}
	if err := addRuleVia(entryA, cHK); err != nil {
		t.Fatalf("allowed exit: %v", err)
	}
	if err := addRuleVia(entryB, cSG); err != nil {
		t.Fatalf("unlimited entry: %v", err)
	}

	// R4：已有规则（走 jp，配置前建的）不改中转链时可以照常修改；改成不在可选出口上的中转链被拒绝
	var viaJP entity.Rule
	if err := db.Where("node_id = ? AND chain_id = ?", entryA.ID, cJP.ID).First(&viaJP).Error; err != nil {
		t.Fatal(err)
	}
	if err := set(entryA, hk.ID); err != nil { // jp 不再可选
		t.Fatal(err)
	}
	for _, r := range []req.ModifyRuleReq{
		{ID: viaJP.ID, RuleName: "renamed", ListenPort: 12345},
		{ID: viaJP.ID, ChainId: cJP.ID, RemoteAddr: "2.2.2.2:443"}, // ChainId 与当前相同：不算改中转链
	} {
		if _, err := modifyRule(ctx, admin, &r); err != nil {
			t.Fatalf("modify existing rule %+v: %v", r, err)
		}
	}
	_, err := modifyRule(ctx, admin, &req.ModifyRuleReq{ID: viaJP.ID, ChainId: cSG.ID})
	wantDenied(err, "sg")
	if _, err := modifyRule(ctx, admin, &req.ModifyRuleReq{ID: viaJP.ID, ChainId: cHK.ID}); err != nil {
		t.Fatalf("modify to allowed exit: %v", err)
	}
	db.First(&viaJP, viaJP.ID)
	if *viaJP.ChainID != cHK.ID || *viaJP.RuleName != "renamed" || *viaJP.ListenPort != 12345 || *viaJP.RemoteAddr != "2.2.2.2:443" {
		t.Fatalf("rule after modify = %+v", viaJP)
	}

	// R5：空列表清除配置，恢复不限制
	if err := set(entryA); err != nil {
		t.Fatal(err)
	}
	if got := chainsOf(entryA); !slices.Equal(got, all) || len(listed()) != 0 {
		t.Fatalf("cleared: chains = %v, listed = %v", got, listed())
	}

	// R8：配置的出口全部被删（软删除、未清理配置）后视为未配置
	if err := set(entryB, sg.ID); err != nil {
		t.Fatal(err)
	}
	if got := chainsOf(entryB); !slices.Equal(got, []int64{cSG.ID}) {
		t.Fatalf("entry-b limited to sg: %v", got)
	}
	db.Delete(&entity.Node{}, sg.ID)
	deleted[sg.ID] = true
	if got := listed(); len(got) != 0 {
		t.Fatalf("deleted exit must not be listed: %v", got)
	}
	if set, err := allowedExits(ctx, entryB.ID); err != nil || set != nil {
		t.Fatalf("all exits deleted: allowedExits = %v, %v; want unlimited", set, err)
	}

	// R9：删除节点时清理它作为入口和作为出口的配置
	if err := set(entryA, hk.ID, jp.ID); err != nil {
		t.Fatal(err)
	}
	if err := set(entryB, hk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := delNode(ctx, admin, &req.DelNodeReq{ID: hk.ID}); err != nil {
		t.Fatal(err)
	}
	deleted[hk.ID] = true
	if _, err := delNode(ctx, admin, &req.DelNodeReq{ID: entryB.ID}); err != nil {
		t.Fatal(err)
	}
	type row struct{ NodeID, ExitNodeID int64 }
	var rows []row
	db.Raw("SELECT node_id, exit_node_id FROM node_allowed_exits ORDER BY node_id, exit_node_id").Scan(&rows)
	if len(rows) != 1 || rows[0] != (row{entryA.ID, jp.ID}) {
		t.Fatalf("rows after delete nodes = %+v", rows)
	}

	// 表不存在（启动时建表失败）：没有配置，规则侧按不限制；配置接口报错；删除节点不受影响
	if err := db.Exec("DROP TABLE node_allowed_exits").Error; err != nil {
		t.Fatal(err)
	}
	if got := chainsOf(entryA); !slices.Equal(got, all) {
		t.Fatalf("table missing: chains = %v", got)
	}
	if err := addRuleVia(entryA, cJP); err != nil {
		t.Fatalf("table missing: add rule: %v", err)
	}
	if _, err := listNodeExits(ctx, admin, &req.EmptyReq{}); err == nil {
		t.Fatal("table missing: ListNodeExits must fail")
	}
	if err := set(entryA, jp.ID); err == nil {
		t.Fatal("table missing: SetNodeExits must fail")
	}
	if _, err := delNode(ctx, admin, &req.DelNodeReq{ID: jp.ID}); err != nil {
		t.Fatalf("table missing: delete node: %v", err)
	}
}
