//go:build mysql

// 节点 / 中转链授权的集成测试（spec 0022），运行方式见 stats_mysql_test.go 头部。
package service

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

// setupRoles 建 role 表（DDL 同 scripts/db_init.sql）并写入测试用角色。
func setupRoles(t *testing.T, codes ...string) {
	t.Helper()
	db := model.GetDb()
	db.Exec("DROP TABLE IF EXISTS role")
	if err := db.Exec(`CREATE TABLE role (id int NULL, code varchar(50) NULL, name varchar(50) NULL, enable tinyint NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	for i, code := range codes {
		db.Exec("INSERT INTO role (id, code, name, enable) VALUES (?, ?, ?, 1)", i+1, code, code)
	}
}

func TestMySQLGrants(t *testing.T) {
	setupMySQL(t)
	setupRoles(t, common.SUPER_ADMIN, "USER", "TEST_ACCOUNT")
	ctx := context.Background()
	db := model.GetDb()
	admin := webCtx(1, common.SUPER_ADMIN)
	member := webCtx(2, "USER")
	agentIP, agentPort, agentCalls := fakeAgent(t)

	node := func(name, typ string) *entity.Node {
		n := &entity.Node{NodeName: ptr(name), NodeType: ptr(typ), Key: ptr("k-" + name), ManagerIP: agentIP, Port: ptr(agentPort)}
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	entry, hk, jp := node("entry", "inbound"), node("hk", "outbound"), node("jp", "outbound")
	// 与 addNode 一致：超级管理员建的节点有一行 SUPER_ADMIN；jp 归用户 5 所有
	db.Create(&entity.UserRoleNodeMapping{RoleCode: ptr(common.SUPER_ADMIN), NodeID: int32(entry.ID)})
	db.Create(&entity.UserRoleNodeMapping{UserID: ptr(int32(5)), NodeID: int32(jp.ID)})

	chain := func(name string, n *entity.Node, port int32, owner int32) *entity.Chain {
		c := &entity.Chain{ChainName: ptr(name), NodeID: n.ID, IP: ptr("10.0.0." + strconv.Itoa(int(n.ID))), Port: ptr(port), Protocol: ptr("TCP")}
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
		db.Create(&entity.UserRoleChainMapping{UserID: ptr(owner), ChainID: int32(c.ID)}) // 与 addChain 一致：授权给创建者
		return c
	}
	cHK, cJP := chain("via-hk", hk, 9001, 1), chain("via-jp", jp, 9002, 1)
	cOwn := chain("member-own", jp, 9003, 2) // member 自己建的

	nodeGrantsOf := func() map[int64][]string {
		t.Helper()
		res, err := listNodeGrants(ctx, admin, &req.EmptyReq{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64][]string{}
		for _, g := range res.Items {
			out[g.ID] = g.RoleCodes
		}
		return out
	}
	chainGrantsOf := func() map[int64][]string {
		t.Helper()
		res, err := listChainGrants(ctx, admin, &req.EmptyReq{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64][]string{}
		for _, g := range res.Items {
			out[g.ID] = g.RoleCodes
		}
		return out
	}
	setNode := func(n *entity.Node, codes ...string) error {
		_, err := setNodeGrants(ctx, admin, &req.SetGrantsReq{ID: n.ID, RoleCodes: codes})
		return err
	}
	setChain := func(c *entity.Chain, codes ...string) error {
		_, err := setChainGrants(ctx, admin, &req.SetGrantsReq{ID: c.ID, RoleCodes: codes})
		return err
	}
	visible := func(who caller) []int64 {
		t.Helper()
		res, err := listNode(ctx, webCtx(who.UserID, who.Role), &req.ListNodeReq{PageNo: -1})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, n := range res.Nodes {
			ids = append(ids, n.ID)
		}
		slices.Sort(ids)
		viaStats, err := visibleNodeIDs(ctx, who)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(viaStats)
		if !slices.Equal(ids, viaStats) {
			t.Fatalf("ListNodes %v != visibleNodeIDs %v", ids, viaStats)
		}
		return ids
	}
	chainsOf := func(who caller, n *entity.Node) []int64 {
		t.Helper()
		res, err := listNodeChainRelationShips(ctx, webCtx(who.UserID, who.Role), &req.ListNodeChainRelationShipsReq{NodeId: n.ID})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, c := range res.Chains {
			ids = append(ids, c.ID)
		}
		slices.Sort(ids)
		return ids
	}
	roleRows := func(table, col string, id int64, role string) (n int64) {
		db.Raw("SELECT COUNT(*) FROM "+table+" WHERE "+col+" = ? AND role_code = ?", id, role).Scan(&n)
		return n
	}
	memberWho, testerWho := caller{UserID: 2, Role: "USER"}, caller{UserID: 3, Role: "TEST_ACCOUNT"}

	// 未授权：普通用户看不到 entry，ListNodeGrants 为空（SUPER_ADMIN 行不返回）
	if got := visible(memberWho); len(got) != 0 {
		t.Fatalf("no grant: member sees %v", got)
	}
	if got := nodeGrantsOf(); len(got) != 0 {
		t.Fatalf("no grant: ListNodeGrants = %v", got)
	}

	// R1 / R2 / R4：整体替换、去重排序；授权后对应角色可见；SUPER_ADMIN 行保留
	if err := setNode(entry, "USER", "TEST_ACCOUNT", "USER"); err != nil {
		t.Fatal(err)
	}
	if got := nodeGrantsOf(); !slices.Equal(got[entry.ID], []string{"TEST_ACCOUNT", "USER"}) || len(got) != 1 {
		t.Fatalf("ListNodeGrants = %v", got)
	}
	if got := visible(memberWho); !slices.Equal(got, []int64{entry.ID}) {
		t.Fatalf("granted: member sees %v", got)
	}
	if got := visible(testerWho); !slices.Equal(got, []int64{entry.ID}) {
		t.Fatalf("granted: tester sees %v", got)
	}
	if err := setNode(entry, "USER"); err != nil {
		t.Fatal(err)
	}
	if got := visible(testerWho); len(got) != 0 {
		t.Fatalf("revoked: tester sees %v", got)
	}
	if roleRows("user_role_node_mappings", "node_id", entry.ID, common.SUPER_ADMIN) != 1 {
		t.Fatal("SUPER_ADMIN row must be kept")
	}

	// R1：本人的节点（user_id 行）不受授权替换影响
	if err := setNode(jp, "USER"); err != nil {
		t.Fatal(err)
	}
	if err := setNode(jp); err != nil {
		t.Fatal(err)
	}
	if got := visible(caller{UserID: 5, Role: "USER"}); !slices.Equal(got, []int64{entry.ID, jp.ID}) {
		t.Fatalf("owner of jp sees %v", got)
	}

	// R3：非法授权报错，不改动原有授权
	for name, err := range map[string]error{
		"missing node": func() error {
			_, err := setNodeGrants(ctx, admin, &req.SetGrantsReq{ID: 9999, RoleCodes: []string{"USER"}})
			return err
		}(),
		"missing role": setNode(entry, "USER", "NOPE"),
		"super admin":  setNode(entry, common.SUPER_ADMIN),
		"blank role":   setNode(entry, " "),
	} {
		if err == nil {
			t.Fatalf("%s: want error", name)
		}
	}
	if got := nodeGrantsOf(); !slices.Equal(got[entry.ID], []string{"USER"}) || len(got) != 1 {
		t.Fatalf("after invalid sets: %v", got)
	}

	// R7：普通用户的候选 = 授权给本人 / 当前角色 ∪ 本人创建，不需要 node_chain_mappings；超级管理员为全部
	if got := chainsOf(memberWho, entry); !slices.Equal(got, []int64{cOwn.ID}) {
		t.Fatalf("no chain grant: member chains = %v", got)
	}
	if got := chainsOf(caller{UserID: 1, Role: common.SUPER_ADMIN}, entry); !slices.Equal(got, []int64{cHK.ID, cJP.ID, cOwn.ID}) {
		t.Fatalf("admin chains = %v", got)
	}
	// R5：中转链授权同节点
	if err := setChain(cHK, "USER", "USER"); err != nil {
		t.Fatal(err)
	}
	if got := chainGrantsOf(); !slices.Equal(got[cHK.ID], []string{"USER"}) || len(got) != 1 {
		t.Fatalf("ListChainGrants = %v", got)
	}
	if got := chainsOf(memberWho, entry); !slices.Equal(got, []int64{cHK.ID, cOwn.ID}) {
		t.Fatalf("chain granted: member chains = %v", got)
	}
	if got := chainsOf(testerWho, entry); len(got) != 0 {
		t.Fatalf("tester chains = %v", got)
	}
	if err := setChain(cHK, "NOPE"); err == nil {
		t.Fatal("chain: missing role must fail")
	}
	if _, err := setChainGrants(ctx, admin, &req.SetGrantsReq{ID: 9999, RoleCodes: []string{"USER"}}); err == nil {
		t.Fatal("chain: missing chain must fail")
	}
	if got := chainGrantsOf(); !slices.Equal(got[cHK.ID], []string{"USER"}) {
		t.Fatalf("chain grants after invalid sets: %v", got)
	}
	if err := setChain(cOwn); err != nil { // 清除角色授权不影响创建者
		t.Fatal(err)
	}
	if got := chainsOf(memberWho, entry); !slices.Equal(got, []int64{cHK.ID, cOwn.ID}) {
		t.Fatalf("creator row must be kept: member chains = %v", got)
	}
	// 之后照旧按可选出口过滤
	if _, err := setNodeExits(ctx, admin, &req.SetNodeExitsReq{NodeId: entry.ID, ExitNodeIds: []int64{hk.ID}}); err != nil {
		t.Fatal(err)
	}
	if got := chainsOf(memberWho, entry); !slices.Equal(got, []int64{cHK.ID}) {
		t.Fatalf("exits limited: member chains = %v", got)
	}
	if _, err := setNodeExits(ctx, admin, &req.SetNodeExitsReq{NodeId: entry.ID}); err != nil {
		t.Fatal(err)
	}

	// R8：AddRule 的节点 / 中转链须对调用者可用；拒绝时不下发 agent、不写库
	port := int32(20000)
	add := func(who caller, n *entity.Node, c *entity.Chain) error {
		port++
		chainID := int64(0)
		if c != nil {
			chainID = c.ID
		}
		_, err := addRule(ctx, webCtx(who.UserID, who.Role), &req.AddRuleReq{RuleName: "r", NodeId: n.ID, ChainId: chainID, ListenPort: port, RemoteAddr: "1.1.1.1:443"})
		return err
	}
	var rulesBefore int64
	db.Model(&entity.Rule{}).Count(&rulesBefore)
	callsBefore := agentCalls.Load()
	for name, err := range map[string]error{
		"node not granted":  add(memberWho, hk, nil),
		"chain not granted": add(memberWho, entry, cJP),
		"tester no node":    add(testerWho, entry, nil),
	} {
		if err != permissionDenyError {
			t.Fatalf("%s: err = %v, want permission deny", name, err)
		}
	}
	var rulesAfter int64
	db.Model(&entity.Rule{}).Count(&rulesAfter)
	if rulesAfter != rulesBefore || agentCalls.Load() != callsBefore {
		t.Fatalf("denied add must not write db / call agent: rules %d -> %d, calls %d -> %d", rulesBefore, rulesAfter, callsBefore, agentCalls.Load())
	}
	for name, err := range map[string]error{
		"direct":        add(memberWho, entry, nil),
		"granted chain": add(memberWho, entry, cHK),
		"own chain":     add(memberWho, entry, cOwn),
		"admin any":     add(caller{UserID: 1, Role: common.SUPER_ADMIN}, hk, cJP),
	} {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// R9：ModifyRule 改中转链须为可用的中转链；不改中转链时不校验（撤销授权后已有规则照常编辑）
	var viaHK entity.Rule
	if err := db.Where("node_id = ? AND chain_id = ? AND user_id = 2", entry.ID, cHK.ID).First(&viaHK).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := modifyRule(ctx, member, &req.ModifyRuleReq{ID: viaHK.ID, ChainId: cJP.ID}); err != permissionDenyError {
		t.Fatalf("modify to ungranted chain: err = %v", err)
	}
	if _, err := modifyRule(ctx, member, &req.ModifyRuleReq{ID: viaHK.ID, ChainId: cOwn.ID}); err != nil {
		t.Fatalf("modify to own chain: %v", err)
	}
	if err := setNode(entry); err != nil { // 撤销节点授权
		t.Fatal(err)
	}
	if err := setChain(cHK); err != nil { // 撤销中转链授权
		t.Fatal(err)
	}
	if _, err := modifyRule(ctx, member, &req.ModifyRuleReq{ID: viaHK.ID, RuleName: "renamed", ChainId: cOwn.ID, RemoteAddr: "2.2.2.2:443"}); err != nil {
		t.Fatalf("existing rule must stay editable after revoke: %v", err)
	}
	db.First(&viaHK, viaHK.ID)
	if *viaHK.RuleName != "renamed" || *viaHK.ChainID != cOwn.ID || *viaHK.RemoteAddr != "2.2.2.2:443" {
		t.Fatalf("rule after modify = %+v", viaHK)
	}

	// R4：已删除的节点 / 中转链不返回
	if err := setNode(hk, "USER"); err != nil {
		t.Fatal(err)
	}
	if err := setChain(cJP, "USER"); err != nil {
		t.Fatal(err)
	}
	db.Delete(&entity.Node{}, hk.ID)
	db.Delete(&entity.Chain{}, cJP.ID)
	if got := nodeGrantsOf(); len(got) != 0 {
		t.Fatalf("deleted node must not be listed: %v", got)
	}
	if got := chainGrantsOf(); len(got) != 0 {
		t.Fatalf("deleted chain must not be listed: %v", got)
	}
	if err := setNode(hk, "USER"); err == nil {
		t.Fatal("set grants on deleted node must fail")
	}
}
