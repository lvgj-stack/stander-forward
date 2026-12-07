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
	for _, tbl := range []string{"rules", "chains", "nodes", "user_daily_traffic", "user_role_node_mappings",
		"rule_traffic_hourly", "rule_status", "node_status", "stats_batches", "`user`", "traffic_plan"} {
		db.Exec("DROP TABLE IF EXISTS " + tbl)
	}
	db.Config.DisableForeignKeyConstraintWhenMigrating = true // 生成实体的关联会建出不兼容的外键，测试只要表
	if err := db.AutoMigrate(&entity.Node{}, &entity.Chain{}, &entity.Rule{}, &entity.UserDailyTraffic{}, &entity.UserRoleNodeMapping{},
		&entity.TrafficPlan{}, &entity.User{}); err != nil {
		t.Fatal(err)
	}
	ConfigurePlanUsage(true, false)
	if err := model.EnsureStatsTables(db); err != nil {
		t.Fatal(err)
	}
	if err := model.EnsureStatsTables(db); err != nil { // 可重复执行
		t.Fatal(err)
	}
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
