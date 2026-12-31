//go:build mysql

// 统计落库与查询的集成测试（spec 0011），需要一个空的 MySQL 库，默认不运行：
//
//	docker run -d --rm --name stander-stats-mysql -e MYSQL_ROOT_PASSWORD=test -e MYSQL_DATABASE=stander -p 13306:3306 mysql:8.0
//	STANDER_TEST_DSN_ADDR=127.0.0.1:13306 go test -tags mysql -run MySQL ./pkg/service/
package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func setupMySQL(t *testing.T) {
	t.Helper()
	addr := os.Getenv("STANDER_TEST_DSN_ADDR")
	if addr == "" {
		t.Skip("STANDER_TEST_DSN_ADDR not set")
	}
	model.InitMysql(&config.Database{Username: "root", Password: "test", Addr: addr, DBName: "stander"})
	db := model.GetDb()
	for _, tbl := range []string{"rule_domains", "rules", "chains", "nodes", "user_daily_traffic", "user_role_node_mappings",
		"rule_traffic_hourly", "rule_status", "node_status", "stats_batches", "`user`", "traffic_plan",
		"user_role_chain_mappings", "node_chain_mappings", "node_allowed_exits"} {
		db.Exec("DROP TABLE IF EXISTS " + tbl)
	}
	db.Config.DisableForeignKeyConstraintWhenMigrating = true // 生成实体的关联会建出不兼容的外键，测试只要表
	if err := db.AutoMigrate(&entity.Node{}, &entity.Chain{}, &entity.Rule{}, &entity.UserDailyTraffic{}, &entity.UserRoleNodeMapping{},
		&entity.TrafficPlan{}, &entity.User{}, &entity.UserRoleChainMapping{}, &entity.NodeChainMapping{}); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureNodeExitTables(db); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureRuleDomains(db); err != nil {
		t.Fatal(err)
	}
	ConfigurePlanUsage(true, false)
	for i := 0; i < 2; i++ { // 可重复执行；新库直接带 exit_node_id，不算新加
		schema, err := model.EnsureStatsTables(db)
		if err != nil || !schema.ExitNodeReady || schema.ExitNodeAdded {
			t.Fatalf("ensure stats tables = %+v, %v", schema, err)
		}
	}
	ConfigureNodeTraffic(true, false)
}

func ptr[T any](v T) *T { return &v }

func agentCtx(key string) *app.RequestContext {
	c := app.NewContext(0)
	c.Request.Header.Set(common.KeyHeader, key)
	return c
}

func webCtx(uid int32, role string) *app.RequestContext {
	c := app.NewContext(0)
	c.Set(common.HeaderUserKey, uid)
	c.Set(common.HeaderRoleKey, role)
	return c
}

func TestMySQLStats(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()

	entry := &entity.Node{NodeName: ptr("entry"), Key: ptr("k-entry"), Rate: 1.5}
	relay := &entity.Node{NodeName: ptr("relay"), Key: ptr("k-relay"), Rate: 0.5}
	db.Create(entry)
	db.Create(relay)
	chain := &entity.Chain{NodeID: relay.ID}
	if err := db.Create(chain).Error; err != nil {
		t.Fatal(err)
	}
	r1 := &entity.Rule{RuleName: ptr("direct"), NodeID: &entry.ID, ChainID: ptr(int64(0)), ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))}
	r2 := &entity.Rule{RuleName: ptr("via"), NodeID: &entry.ID, ChainID: &chain.ID, ListenPort: ptr(int32(8001)), UserID: ptr(int32(4))}
	db.Create(r1)
	db.Create(r2)
	db.Create(&entity.UserRoleNodeMapping{NodeID: int32(entry.ID), UserID: ptr(int32(3))})
	db.Create(&entity.User{ID: ptr(int32(3)), Username: ptr("u3")})
	db.Create(&entity.User{ID: ptr(int32(4)), Username: ptr("u4")})

	batch := &req.ReportStatsReq{BatchID: "b-1", Period: 60, Rules: []req.RulePortStats{
		{Port: 8000, TCPUp: 100, TCPDown: 300, UDPUp: 50, UDPDown: 50, Conns: 3, DialOK: 3, DialMillis: 30, ActiveConns: 2},
		{Port: 8001, TCPUp: 1000},
		{Port: 9999, TCPUp: 1}, // 未知端口
	}, Node: &req.NodeSysStats{CPUs: 2, CPUPercent: 12.5, Load1: 0.3, MemTotal: 100, MemUsed: 40, NetRx: 1000, NetTx: 2000, Uptime: 9}}
	for i := 0; i < 2; i++ { // 第二次是重复批次，应被忽略
		if _, err := reportStats(ctx, agentCtx("k-entry"), batch); err != nil {
			t.Fatal(err)
		}
	}
	// 用户 3 当天首次就是 INSERT：必须是计费值 500 × 1.5 = 750（旧实现这里写的是原始 500）
	var daily []entity.UserDailyTraffic
	db.Order("user_id").Find(&daily)
	if len(daily) != 2 || daily[0].TotalTraffic != 750 || daily[1].TotalTraffic != 2000 {
		t.Fatalf("daily = %+v", daily)
	}
	var rules []entity.Rule
	db.Order("id").Find(&rules)
	if rules[0].Traffic != 750 || rules[1].Traffic != 2000 {
		t.Fatalf("rule traffic = %d/%d", rules[0].Traffic, rules[1].Traffic)
	}

	// 旧接口：同一小时累加到小时表，未知端口返回成功
	if _, err := reportNetworkTraffic(ctx, agentCtx("k-entry"), &req.ReportNetworkTrafficReq{Port: 8000, Traffic: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := reportNetworkTraffic(ctx, agentCtx("k-entry"), &req.ReportNetworkTrafficReq{Port: 7777, Traffic: 100}); err != nil {
		t.Fatalf("unknown port must succeed: %v", err)
	}
	db.Order("user_id").Find(&daily)
	if daily[0].TotalTraffic != 900 {
		t.Fatalf("daily after legacy = %+v", daily)
	}
	// 套餐本期已用与每日流量在同一事务累加，重复批次不重复计（spec 0013）
	var users []entity.User
	db.Order("id").Find(&users)
	if len(users) != 2 || users[0].PeriodUsed != 900 || users[1].PeriodUsed != 2000 {
		t.Fatalf("period used = %+v", users)
	}

	// 第二批：网卡速率按差值计算
	time.Sleep(1100 * time.Millisecond)
	batch2 := &req.ReportStatsReq{BatchID: "b-2", Period: 60, Rules: nil,
		Node: &req.NodeSysStats{CPUs: 2, NetRx: 1000 + 5000, NetTx: 2000}}
	if _, err := reportStats(ctx, agentCtx("k-entry"), batch2); err != nil {
		t.Fatal(err)
	}

	// 超管：全部序列
	series, err := getTrafficSeries(ctx, webCtx(1, common.SUPER_ADMIN), &req.GetTrafficSeriesReq{Hours: 3})
	if err != nil {
		t.Fatal(err)
	}
	last := series.Points[len(series.Points)-1]
	if len(series.Points) != 3 || last.Raw != 1600 || last.Billed != 2900 || last.Up != 1150 || last.Down != 350 ||
		last.Conns != 3 || last.AvgDialMs != 10 {
		t.Fatalf("series = %+v", series.Points)
	}
	// 普通用户 3：只看自己的规则；访问别人的规则被拒绝
	series, err = getTrafficSeries(ctx, webCtx(3, "USER"), &req.GetTrafficSeriesReq{Hours: 1})
	if err != nil || series.Points[0].Billed != 900 {
		t.Fatalf("user series = %+v, %v", series, err)
	}
	if _, err := getTrafficSeries(ctx, webCtx(3, "USER"), &req.GetTrafficSeriesReq{RuleId: r2.ID}); err != permissionDenyError {
		t.Fatalf("expected permission denied, got %v", err)
	}

	rs, err := listRuleStats(ctx, webCtx(3, "USER"), &req.ListRuleStatsReq{})
	if err != nil {
		t.Fatal(err)
	}
	// 第二批没有该规则：实时状态清零
	if len(rs.Rules) != 1 || rs.Rules[0].Raw != 600 || rs.Rules[0].PeakConns != 2 || rs.Rules[0].ActiveConns != 0 || rs.Rules[0].UpdatedAt == nil {
		t.Fatalf("rule stats = %+v", rs.Rules)
	}

	ns, err := listNodeStatus(ctx, webCtx(3, "USER"), &req.EmptyReq{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ns.Nodes) != 1 || ns.Nodes[0].Status != "online" || ns.Nodes[0].RxRate <= 0 || ns.Nodes[0].RxRate > 5000 || ns.Nodes[0].CPUs != 2 {
		t.Fatalf("node status = %+v", ns.Nodes)
	}
	ns, _ = listNodeStatus(ctx, webCtx(1, common.SUPER_ADMIN), &req.EmptyReq{})
	if len(ns.Nodes) != 2 || ns.Nodes[1].Status != "unknown" {
		t.Fatalf("admin node status = %+v", ns.Nodes)
	}

	if err := cleanupStats(ctx, time.Now().Add(100*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Raw("SELECT COUNT(*) FROM rule_traffic_hourly").Scan(&n)
	if n != 0 {
		t.Fatalf("hourly rows after cleanup = %d", n)
	}
}

// TestMySQLTrafficRange 验证按时间段 / 入口节点查询（spec 0015）。
func TestMySQLTrafficRange(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()

	nodeA := &entity.Node{NodeName: ptr("a"), Key: ptr("k-a"), Rate: 1}
	nodeB := &entity.Node{NodeName: ptr("b"), Key: ptr("k-b"), Rate: 1}
	db.Create(nodeA)
	db.Create(nodeB)
	rA1 := &entity.Rule{RuleName: ptr("a1"), NodeID: &nodeA.ID, ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))}
	rA2 := &entity.Rule{RuleName: ptr("a2"), NodeID: &nodeA.ID, ListenPort: ptr(int32(8001)), UserID: ptr(int32(4))}
	rB1 := &entity.Rule{RuleName: ptr("b1"), NodeID: &nodeB.ID, ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))}
	for _, r := range []*entity.Rule{rA1, rA2, rB1} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	const deletedRule = 99999 // 已删除的规则：小时表里还有数据，rules 表里没有

	d1 := dayOf(time.Now()).AddDate(0, 0, -2)
	d2 := d1.AddDate(0, 0, 1)
	insert := func(ruleID, nodeID int64, userID int32, hour time.Time, raw int64) {
		t.Helper()
		err := db.Exec(`INSERT INTO rule_traffic_hourly (rule_id, hour, node_id, user_id, up_bytes, down_bytes, raw_bytes, billed_bytes, conns)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)`, ruleID, hour, nodeID, userID, raw/2, raw-raw/2, raw, raw*2).Error
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(rA1.ID, nodeA.ID, 3, d1.Add(-time.Hour), 5000) // 前一天最后一小时：不计入 d1
	insert(rA1.ID, nodeA.ID, 3, d1, 100)
	insert(rA1.ID, nodeA.ID, 3, d1.Add(23*time.Hour), 10)
	insert(rA1.ID, nodeA.ID, 3, d2, 1000) // To 所在整点：不计入 d1
	insert(rA2.ID, nodeA.ID, 4, d1.Add(5*time.Hour), 200)
	insert(rB1.ID, nodeB.ID, 3, d1.Add(6*time.Hour), 300)
	insert(deletedRule, nodeA.ID, 3, d1.Add(7*time.Hour), 7)

	admin, user3 := webCtx(1, common.SUPER_ADMIN), webCtx(3, "USER")
	day1 := func(r req.GetTrafficSeriesReq) req.GetTrafficSeriesReq {
		r.From, r.To = d1.Unix(), d2.Unix()
		return r
	}
	sumRaw := func(c *app.RequestContext, r req.GetTrafficSeriesReq) (int64, []int64) {
		t.Helper()
		out, err := getTrafficSeries(ctx, c, &r)
		if err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
		var sum int64
		raws := make([]int64, len(out.Points))
		for i, p := range out.Points {
			sum += p.Raw
			raws[i] = p.Raw
		}
		return sum, raws
	}

	// R1 / R3：一天 24 个点，首尾整点在区间内，前一天与 To 所在整点不计入
	sum, raws := sumRaw(admin, day1(req.GetTrafficSeriesReq{}))
	if len(raws) != 24 || raws[0] != 100 || raws[23] != 10 || raws[5] != 200 || sum != 617 {
		t.Fatalf("admin day1 = %d %v", sum, raws)
	}
	for _, c := range []struct {
		name string
		ctx  *app.RequestContext
		r    req.GetTrafficSeriesReq
		want int64
	}{
		{"admin node A (incl. deleted rule)", admin, day1(req.GetTrafficSeriesReq{NodeId: nodeA.ID}), 317},
		{"admin node B", admin, day1(req.GetTrafficSeriesReq{NodeId: nodeB.ID}), 300},
		{"admin rule a1", admin, day1(req.GetTrafficSeriesReq{RuleId: rA1.ID}), 110},
		{"user3 all", user3, day1(req.GetTrafficSeriesReq{}), 417},
		{"user3 node A", user3, day1(req.GetTrafficSeriesReq{NodeId: nodeA.ID}), 117},
		{"from only runs to now", admin, req.GetTrafficSeriesReq{From: d1.Unix()}, 1617},
		{"unaligned to ceils", admin, req.GetTrafficSeriesReq{From: d1.Unix(), To: d1.Add(30 * time.Minute).Unix()}, 100},
		{"hours ignored with from", admin, day1(req.GetTrafficSeriesReq{Hours: 1}), 617},
	} {
		if got, _ := sumRaw(c.ctx, c.r); got != c.want {
			t.Errorf("%s: raw = %d, want %d", c.name, got, c.want)
		}
	}
	if _, err := getTrafficSeries(ctx, user3, &req.GetTrafficSeriesReq{RuleId: rA2.ID, From: d1.Unix(), To: d2.Unix()}); err != permissionDenyError {
		t.Fatalf("expected permission denied, got %v", err)
	}
	if _, err := getTrafficSeries(ctx, admin, &req.GetTrafficSeriesReq{From: d2.Unix(), To: d1.Unix()}); err != errBadRange {
		t.Fatalf("expected bad range, got %v", err)
	}

	// R4：按规则汇总支持时间段与入口过滤；已删除规则不在列表里（前端用差额行补）
	ruleRaw := func(c *app.RequestContext, r req.ListRuleStatsReq) map[int64]int64 {
		t.Helper()
		out, err := listRuleStats(ctx, c, &r)
		if err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
		m := map[int64]int64{}
		for _, vo := range out.Rules {
			m[vo.RuleId] = vo.Raw
		}
		return m
	}
	eq := func(name string, got, want map[int64]int64) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", name, got, want)
			return
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %v, want %v", name, got, want)
				return
			}
		}
	}
	eq("admin node A day1", ruleRaw(admin, req.ListRuleStatsReq{NodeId: nodeA.ID, From: d1.Unix(), To: d2.Unix()}),
		map[int64]int64{rA1.ID: 110, rA2.ID: 200})
	eq("user3 node A day1", ruleRaw(user3, req.ListRuleStatsReq{NodeId: nodeA.ID, From: d1.Unix(), To: d2.Unix()}),
		map[int64]int64{rA1.ID: 110})
	eq("admin two days", ruleRaw(admin, req.ListRuleStatsReq{From: d1.Unix(), To: d2.AddDate(0, 0, 1).Unix()}),
		map[int64]int64{rA1.ID: 1110, rA2.ID: 200, rB1.ID: 300})
	eq("admin node B default hours", ruleRaw(admin, req.ListRuleStatsReq{NodeId: nodeB.ID}), map[int64]int64{rB1.ID: 0})
	if _, err := listRuleStats(ctx, admin, &req.ListRuleStatsReq{To: d2.Unix()}); err != errBadRange {
		t.Fatalf("expected bad range, got %v", err)
	}
}
