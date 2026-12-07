//go:build mysql

// 按机器的流量分布（spec 0017）集成测试，启动方式见 stats_mysql_test.go 文件头。
package service

import (
	"context"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func nodeTrafficOf(t *testing.T, ctx context.Context, uid int32, role string) map[int64]resp.NodeTrafficVO {
	t.Helper()
	out, err := listNodeTraffic(ctx, webCtx(uid, role), &req.ListNodeTrafficReq{})
	if err != nil {
		t.Fatal(err)
	}
	m := map[int64]resp.NodeTrafficVO{}
	for _, n := range out.Nodes {
		m[n.NodeId] = n
	}
	return m
}

func TestMySQLNodeTraffic(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()

	entryA := &entity.Node{NodeName: ptr("A"), Key: ptr("k-a"), Rate: 1}
	entryB := &entity.Node{NodeName: ptr("B"), Key: ptr("k-b"), Rate: 1}
	exitX := &entity.Node{NodeName: ptr("X"), Key: ptr("k-x"), Rate: 0.5}
	exitY := &entity.Node{NodeName: ptr("Y"), Key: ptr("k-y"), Rate: 0.5}
	for _, n := range []*entity.Node{entryA, entryB, exitX, exitY} {
		db.Create(n)
	}
	cX, cY := &entity.Chain{NodeID: exitX.ID}, &entity.Chain{NodeID: exitY.ID}
	db.Create(cX)
	db.Create(cY)
	r1 := &entity.Rule{RuleName: ptr("a-direct"), NodeID: &entryA.ID, ChainID: ptr(int64(0)), ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))}
	r2 := &entity.Rule{RuleName: ptr("a-via-x"), NodeID: &entryA.ID, ChainID: &cX.ID, ListenPort: ptr(int32(8001)), UserID: ptr(int32(4))}
	r3 := &entity.Rule{RuleName: ptr("b-via-x"), NodeID: &entryB.ID, ChainID: &cX.ID, ListenPort: ptr(int32(8002)), UserID: ptr(int32(3))}
	for _, r := range []*entity.Rule{r1, r2, r3} {
		db.Create(r)
	}
	db.Create(&entity.User{ID: ptr(int32(3)), Username: ptr("u3")})
	db.Create(&entity.User{ID: ptr(int32(4)), Username: ptr("u4")})
	// 用户 3 可见 A 与 X（B 不可见）
	db.Create(&entity.UserRoleNodeMapping{NodeID: int32(entryA.ID), UserID: ptr(int32(3))})
	db.Create(&entity.UserRoleNodeMapping{NodeID: int32(exitX.ID), UserID: ptr(int32(3))})

	report := func(key, batch string, ports ...req.RulePortStats) {
		t.Helper()
		if _, err := reportStats(ctx, agentCtx(key), &req.ReportStatsReq{BatchID: batch, Period: 60, Rules: ports}); err != nil {
			t.Fatal(err)
		}
	}
	report("k-a", "a-1", req.RulePortStats{Port: 8000, TCPUp: 100, TCPDown: 300}, req.RulePortStats{Port: 8001, TCPUp: 1000})
	report("k-b", "b-1", req.RulePortStats{Port: 8002, TCPDown: 500})

	// R6：超管看全部机器；经隧道的规则同时计入入口与出口，没有流量的可见节点为 0
	all := nodeTrafficOf(t, ctx, 1, common.SUPER_ADMIN)
	if a := all[entryA.ID]; len(all) != 4 || a.Raw != 1400 || a.EntryRaw != 1400 || a.ExitRaw != 0 || a.Up != 1100 || a.Down != 300 {
		t.Fatalf("admin node traffic = %+v", all)
	}
	if x := all[exitX.ID]; x.Raw != 1500 || x.ExitRaw != 1500 || x.EntryRaw != 0 || all[entryB.ID].Raw != 500 || all[exitY.ID].Raw != 0 {
		t.Fatalf("admin node traffic = %+v", all)
	}
	// R8：普通用户只看可见节点上的本人规则
	mine := nodeTrafficOf(t, ctx, 3, "USER")
	if len(mine) != 2 || mine[entryA.ID].Raw != 400 || mine[exitX.ID].Raw != 500 {
		t.Fatalf("user node traffic = %+v", mine)
	}

	// R7：机器详情 = 逐小时序列（入口 + 出口，不含计费值）+ 规则拆分
	d, err := getNodeTraffic(ctx, webCtx(1, common.SUPER_ADMIN), &req.GetNodeTrafficReq{NodeId: exitX.ID, Hours: 3})
	if err != nil {
		t.Fatal(err)
	}
	last := d.Points[len(d.Points)-1]
	if len(d.Points) != 3 || last.Raw != 1500 || last.Billed != 0 || d.Points[0].Raw != 0 {
		t.Fatalf("points = %+v", d.Points)
	}
	if len(d.Rules) != 2 || d.Rules[0].RuleId != r2.ID || d.Rules[0].Role != roleExit || d.Rules[0].Username != "u4" ||
		d.Rules[0].RuleName != "a-via-x" || d.Rules[1].RuleId != r3.ID || d.Rules[1].Raw != 500 {
		t.Fatalf("rules = %+v", d.Rules)
	}
	d, _ = getNodeTraffic(ctx, webCtx(1, common.SUPER_ADMIN), &req.GetNodeTrafficReq{NodeId: entryA.ID})
	if len(d.Points) != 24 || len(d.Rules) != 2 || d.Rules[0].Role != roleEntry || d.Rules[0].Raw != 1000 {
		t.Fatalf("entry detail = %+v", d.Rules)
	}
	// R8：普通用户只看本人规则；不可见节点无权限
	d, err = getNodeTraffic(ctx, webCtx(3, "USER"), &req.GetNodeTrafficReq{NodeId: exitX.ID})
	if err != nil || len(d.Rules) != 1 || d.Rules[0].RuleId != r3.ID || d.Points[len(d.Points)-1].Raw != 500 {
		t.Fatalf("user detail = %+v, %v", d, err)
	}
	if _, err := getNodeTraffic(ctx, webCtx(3, "USER"), &req.GetNodeTrafficReq{NodeId: entryB.ID}); err != permissionDenyError {
		t.Fatalf("expected permission denied, got %v", err)
	}

	// R2：同一小时内 r2 改到隧道 Y，整小时归到新出口
	db.Model(&entity.Rule{}).Where("id = ?", r2.ID).Update("chain_id", cY.ID)
	report("k-a", "a-2", req.RulePortStats{Port: 8001, TCPUp: 200})
	all = nodeTrafficOf(t, ctx, 1, common.SUPER_ADMIN)
	if all[exitY.ID].ExitRaw != 1200 || all[exitX.ID].ExitRaw != 500 || all[entryA.ID].EntryRaw != 1600 {
		t.Fatalf("after chain change = %+v", all)
	}

	// 已删除的规则仍在拆分里，带标记
	db.Delete(&entity.Rule{}, r3.ID)
	d, _ = getNodeTraffic(ctx, webCtx(1, common.SUPER_ADMIN), &req.GetNodeTrafficReq{NodeId: exitX.ID})
	if len(d.Rules) != 1 || !d.Rules[0].Deleted || d.Rules[0].RuleName != "b-via-x" {
		t.Fatalf("deleted rule = %+v", d.Rules)
	}
}

// 0011 版本的小时表（没有 exit_node_id），用来模拟已有库升级。
const legacyHourlyDDL = `CREATE TABLE rule_traffic_hourly (
  rule_id      BIGINT   NOT NULL,
  hour         DATETIME NOT NULL,
  node_id      BIGINT   NOT NULL,
  user_id      INT      NOT NULL DEFAULT 0,
  up_bytes     BIGINT   NOT NULL DEFAULT 0,
  down_bytes   BIGINT   NOT NULL DEFAULT 0,
  raw_bytes    BIGINT   NOT NULL DEFAULT 0,
  billed_bytes BIGINT   NOT NULL DEFAULT 0,
  conns        BIGINT   NOT NULL DEFAULT 0,
  dial_ok      BIGINT   NOT NULL DEFAULT 0,
  dial_fails   BIGINT   NOT NULL DEFAULT 0,
  dial_millis  BIGINT   NOT NULL DEFAULT 0,
  peak_conns   BIGINT   NOT NULL DEFAULT 0,
  PRIMARY KEY (rule_id, hour),
  KEY idx_rth_hour (hour),
  KEY idx_rth_user_hour (user_id, hour),
  KEY idx_rth_node_hour (node_id, hour)
) DEFAULT CHARSET = utf8mb4`

func TestMySQLExitNodeMigration(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	db.Exec("DROP TABLE rule_traffic_hourly")
	if err := db.Exec(legacyHourlyDDL).Error; err != nil {
		t.Fatal(err)
	}

	entry := &entity.Node{NodeName: ptr("E"), Key: ptr("k-e"), Rate: 1}
	exitX := &entity.Node{NodeName: ptr("X"), Key: ptr("k-x"), Rate: 1}
	exitY := &entity.Node{NodeName: ptr("Y"), Key: ptr("k-y"), Rate: 1}
	for _, n := range []*entity.Node{entry, exitX, exitY} {
		db.Create(n)
	}
	cX, cY := &entity.Chain{NodeID: exitX.ID}, &entity.Chain{NodeID: exitY.ID}
	db.Create(cX)
	db.Create(cY)
	rVia := &entity.Rule{NodeID: &entry.ID, ChainID: &cX.ID, ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))}
	rDirect := &entity.Rule{NodeID: &entry.ID, ChainID: ptr(int64(0)), ListenPort: ptr(int32(8001)), UserID: ptr(int32(3))}
	rGone := &entity.Rule{NodeID: &entry.ID, ChainID: &cY.ID, ListenPort: ptr(int32(8002)), UserID: ptr(int32(3))}
	for _, r := range []*entity.Rule{rVia, rDirect, rGone} {
		db.Create(r)
	}

	// R5：缺列时上报照常落库计费，按机器的查询返回明确错误
	ConfigureNodeTraffic(false, false)
	if _, err := reportStats(ctx, agentCtx("k-e"), &req.ReportStatsReq{BatchID: "m-1", Rules: []req.RulePortStats{{Port: 8000, TCPUp: 10}}}); err != nil {
		t.Fatalf("report without exit column: %v", err)
	}
	var traffic int64
	db.Raw("SELECT traffic FROM rules WHERE id = ?", rVia.ID).Scan(&traffic)
	if traffic != 20 {
		t.Fatalf("rule traffic = %d, want 20 (rate 1 + 1)", traffic)
	}
	if _, err := listNodeTraffic(ctx, webCtx(1, common.SUPER_ADMIN), &req.ListNodeTrafficReq{}); err != errNodeTrafficUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}

	// 历史数据：跨多天，已删除的规则与隧道也要回填
	now := time.Now()
	for _, h := range []time.Time{hourOf(now.Add(-80 * 24 * time.Hour)), hourOf(now.Add(-3 * 24 * time.Hour)), hourOf(now.Add(-time.Hour))} {
		for _, r := range []*entity.Rule{rVia, rDirect, rGone} {
			db.Exec("INSERT INTO rule_traffic_hourly (rule_id, hour, node_id, user_id, raw_bytes) VALUES (?, ?, ?, 3, 100)", r.ID, h, entry.ID)
		}
	}
	db.Delete(&entity.Rule{}, rGone.ID)
	db.Delete(&entity.Chain{}, cY.ID)

	// R4：已有库启动时只 INSTANT 加列，索引留到后台
	schema, err := model.EnsureStatsTables(db)
	if err != nil || !schema.ExitNodeReady || !schema.ExitNodeAdded {
		t.Fatalf("migrate = %+v, %v", schema, err)
	}
	if schema, _ := model.EnsureStatsTables(db); !schema.ExitNodeReady || schema.ExitNodeAdded {
		t.Fatalf("second migrate = %+v", schema)
	}
	hasIndex := func() bool {
		var n int64
		db.Raw("SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'rule_traffic_hourly' AND INDEX_NAME = 'idx_rth_exit_hour'").Scan(&n)
		return n > 0
	}
	if hasIndex() {
		t.Fatal("index must not be created at startup")
	}
	var instantCols int64 // 8.0.12–8.0.28 有 INSTANT_COLS 列（生产 8.0.23）；更新的版本没有，跳过该断言
	if err := db.Raw("SELECT INSTANT_COLS FROM information_schema.INNODB_TABLES WHERE NAME = CONCAT(DATABASE(), '/rule_traffic_hourly')").Scan(&instantCols).Error; err == nil && instantCols == 0 {
		t.Fatal("exit_node_id must be added with ALGORITHM = INSTANT")
	}

	// R3：建索引 + 回填
	ConfigureNodeTraffic(schema.ExitNodeReady, true)
	if err := model.EnsureExitNodeIndex(db); err != nil || !hasIndex() {
		t.Fatalf("index: %v", err)
	}
	if err := model.EnsureExitNodeIndex(db); err != nil { // 已存在视为成功
		t.Fatal(err)
	}
	n, err := backfillExitNodes(ctx, now)
	if err != nil || n != 7 { // rVia 4 行（含缺列时上报的当前小时）+ rGone 3 行
		t.Fatalf("backfill = %d, %v", n, err)
	}
	var rows []struct {
		RuleID     int64
		ExitNodeID int64
		N          int64
	}
	db.Raw("SELECT rule_id, exit_node_id, COUNT(*) AS n FROM rule_traffic_hourly GROUP BY rule_id, exit_node_id ORDER BY rule_id").Scan(&rows)
	want := map[int64]int64{rVia.ID: exitX.ID, rDirect.ID: 0, rGone.ID: exitY.ID}
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, r := range rows {
		if want[r.RuleID] != r.ExitNodeID {
			t.Fatalf("rule %d exit = %d, want %d", r.RuleID, r.ExitNodeID, want[r.RuleID])
		}
	}
	// 回填后新上报直接带出口
	if _, err := reportStats(ctx, agentCtx("k-e"), &req.ReportStatsReq{BatchID: "m-2", Rules: []req.RulePortStats{{Port: 8000, TCPUp: 10}}}); err != nil {
		t.Fatal(err)
	}
	x := nodeTrafficOf(t, ctx, 1, common.SUPER_ADMIN)[exitX.ID]
	if x.ExitRaw != 100+10+10 { // 一小时前的 100 + 当前小时两次上报
		t.Fatalf("exit X = %+v", x)
	}
}
