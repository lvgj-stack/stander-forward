//go:build mysql

// 套餐的落库集成测试（spec 0013），运行方式见 stats_mysql_test.go：
//
//	STANDER_TEST_DSN_ADDR=127.0.0.1:13306 go test -tags mysql -run MySQL ./pkg/service/
package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func loadUser(t *testing.T, id int32) entity.User {
	t.Helper()
	var u entity.User
	if err := model.GetDb().Where("id = ?", id).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func TestMySQLPlanPeriods(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	now := time.Now().Truncate(time.Second)

	monthly := &entity.TrafficPlan{TotalTraffic: 1000, Period: ptr(int32(entity.Month)), PlanName: ptr("月付")}
	yearly := &entity.TrafficPlan{TotalTraffic: 9000, Period: ptr(int32(entity.Year)), PlanName: ptr("年付")}
	broken := &entity.TrafficPlan{TotalTraffic: 1, Period: ptr(int32(42)), PlanName: ptr("坏数据")}
	db.Create(monthly)
	db.Create(yearly)
	db.Create(broken)

	past := now.Add(-40 * 24 * time.Hour)  // 停在过去一个多周期
	future := now.Add(10 * 24 * time.Hour) // 周期进行中
	exp := now.Add(-24 * time.Hour)        // 已过期
	for _, u := range []entity.User{
		{ID: ptr(int32(10)), Username: ptr("stale"), PlanID: monthly.ID, ResetTrafficTime: &past, PeriodUsed: 500},
		{ID: ptr(int32(11)), Username: ptr("never-expire"), PlanID: monthly.ID, ResetTrafficTime: &past, PeriodUsed: 600}, // 旧实现：永不重置
		{ID: ptr(int32(12)), Username: ptr("running"), PlanID: monthly.ID, ResetTrafficTime: &future, PeriodUsed: 2000, ExpirationTime: &exp},
		{ID: ptr(int32(13)), Username: ptr("no-period"), PlanID: yearly.ID},
		{ID: ptr(int32(14)), Username: ptr("broken"), PlanID: broken.ID, ResetTrafficTime: &past, PeriodUsed: 7},
		{ID: ptr(int32(15)), Username: ptr("no-plan"), PeriodUsed: 3},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 顺延：周期结束的清零并按锚点顺延（与到期时间无关）；进行中的、周期无效的、未绑定的不动；再跑一次不变
	for i := 0; i < 2; i++ {
		if err := rollPlanPeriods(ctx); err != nil {
			t.Fatal(err)
		}
	}
	wantNext, _ := nextResetTime(&past, entity.Month, time.Now())
	for _, id := range []int32{10, 11} {
		u := loadUser(t, id)
		if u.PeriodUsed != 0 || u.ResetTrafficTime == nil || !u.ResetTrafficTime.Equal(wantNext) {
			t.Fatalf("user %d after roll = used %d, reset %v, want reset %v", id, u.PeriodUsed, u.ResetTrafficTime, wantNext)
		}
	}
	if u := loadUser(t, 12); u.PeriodUsed != 2000 || !u.ResetTrafficTime.Equal(future) {
		t.Fatalf("running user changed: %+v", u)
	}
	if u := loadUser(t, 13); u.ResetTrafficTime == nil || u.ResetTrafficTime.Before(now.AddDate(1, 0, -1)) {
		t.Fatalf("user without period should start one: %+v", u.ResetTrafficTime)
	}
	if u := loadUser(t, 14); u.PeriodUsed != 7 || !u.ResetTrafficTime.Equal(past) {
		t.Fatalf("broken plan user changed: %+v", u)
	}

	// 状态：12 已过期（优先于用尽），列表只对超管开放
	list, err := listUsers(ctx, webCtx(1, common.SUPER_ADMIN), &req.ListUsersReq{PageNo: 1, PageSize: 20, OrderBy: "id", Asc: true})
	if err != nil {
		t.Fatal(err)
	}
	status := map[int32]string{}
	for _, u := range list.Users {
		status[*u.ID] = u.Status
	}
	if status[10] != PlanStatusActive || status[12] != PlanStatusExpired || status[15] != PlanStatusNone {
		t.Fatalf("status = %v", status)
	}
	info, err := getUserPlanInfo(ctx, webCtx(12, "USER"), &req.GetUserPlanInfoReq{UserId: 12})
	if err != nil || info.Status != PlanStatusExpired || info.UsedBytes != 2000 || info.PlanName != "月付" {
		t.Fatalf("self plan info = %+v, %v", info, err)
	}
	info, err = getUserPlanInfo(ctx, webCtx(15, "USER"), &req.GetUserPlanInfoReq{UserId: 15})
	if err != nil || info.Status != PlanStatusNone || info.PlanName != "" || info.ExpirationTime != nil {
		t.Fatalf("no-plan info = %+v, %v", info, err)
	}

	admin := webCtx(1, common.SUPER_ADMIN)
	edit := func(r *req.EditUserReq) error { _, err := editUser(ctx, admin, r); return err }

	// 换套餐：保留周期与已用
	if err := edit(&req.EditUserReq{ID: 12, PlanId: ptr(yearly.ID)}); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 12); u.PlanID != yearly.ID || u.PeriodUsed != 2000 || !u.ResetTrafficTime.Equal(future) {
		t.Fatalf("change plan: %+v", u)
	}
	// 永不过期 + 从现在开始新周期
	if err := edit(&req.EditUserReq{ID: 12, NeverExpire: true, ResetTraffic: true}); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 12); u.ExpirationTime != nil || u.PeriodUsed != 0 || u.ResetTrafficTime.Before(now.AddDate(1, 0, -1)) {
		t.Fatalf("never expire + reset: %+v", u)
	}
	// 套餐不存在：报错且不改任何字段（包括同一请求里的到期时间）
	newExp := now.AddDate(0, 2, 0)
	if err := edit(&req.EditUserReq{ID: 10, PlanId: ptr(int64(999)), ExpirationTime: &newExp}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing plan: %v", err)
	}
	if u := loadUser(t, 10); u.PlanID != monthly.ID || u.ExpirationTime != nil {
		t.Fatalf("missing plan must not write: %+v", u)
	}
	// 解绑
	if err := edit(&req.EditUserReq{ID: 10, PlanId: ptr(int64(0))}); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 10); u.PlanID != 0 || u.ResetTrafficTime != nil || u.PeriodUsed != 0 {
		t.Fatalf("unbind: %+v", u)
	}
	// 从未绑定到绑定：开始新周期，已用清零
	if err := edit(&req.EditUserReq{ID: 15, PlanId: ptr(monthly.ID), ExpirationTime: &newExp}); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 15); u.PlanID != monthly.ID || u.PeriodUsed != 0 || u.ResetTrafficTime == nil || !u.ExpirationTime.Equal(newExp) {
		t.Fatalf("bind: %+v", u)
	}
	if _, err := editUser(ctx, webCtx(15, "USER"), &req.EditUserReq{ID: 15, NeverExpire: true}); err != permissionDenyError {
		t.Fatalf("user must not edit himself: %v", err)
	}

	// 新建用户：PlanId 0 不绑定；非 0 绑定并设置到期 / 重置时间
	db.Create(&entity.User{ID: ptr(int32(20)), Username: ptr("new")})
	if err := AssociatePlan(ctx, 20, 0); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 20); u.PlanID != 0 || u.ExpirationTime != nil {
		t.Fatalf("associate 0: %+v", u)
	}
	if err := AssociatePlan(ctx, 20, 999); err == nil {
		t.Fatal("associate missing plan must fail")
	}
	if err := AssociatePlan(ctx, 20, monthly.ID); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 20); u.PlanID != monthly.ID || u.ExpirationTime == nil || !u.ExpirationTime.Equal(*u.ResetTrafficTime) {
		t.Fatalf("associate: %+v", u)
	}
}

func TestMySQLPlanBackfill(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	now := time.Now()

	plan := &entity.TrafficPlan{TotalTraffic: 1000, Period: ptr(int32(entity.Month)), PlanName: ptr("月付")}
	db.Create(plan)
	reset := now.Add(5 * 24 * time.Hour) // 当前周期 [reset - 1 月, reset)
	stale := now.AddDate(0, -3, 0)       // 停在过去：先顺延到当前周期
	db.Create(&entity.User{ID: ptr(int32(30)), Username: ptr("a"), PlanID: plan.ID, ResetTrafficTime: &reset})
	db.Create(&entity.User{ID: ptr(int32(31)), Username: ptr("b"), PlanID: plan.ID, ResetTrafficTime: &stale})

	_, fromA, _ := backfillWindow(&reset, entity.Month, now)
	endB, fromB, _ := backfillWindow(&stale, entity.Month, now)
	for _, d := range []entity.UserDailyTraffic{
		{UserID: 30, Date: fromA.AddDate(0, 0, -1), TotalTraffic: 1}, // 上个周期，不计
		{UserID: 30, Date: fromA, TotalTraffic: 10},
		{UserID: 30, Date: dayOf(now), TotalTraffic: 20},
		{UserID: 31, Date: fromB.AddDate(0, 0, -1), TotalTraffic: 100},
		{UserID: 31, Date: fromB, TotalTraffic: 200},
	} {
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := backfillPlanUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if u := loadUser(t, 30); u.PeriodUsed != 30 || u.ResetTrafficTime.Sub(reset).Abs() > time.Millisecond {
		t.Fatalf("backfill a: used %d, reset %v", u.PeriodUsed, u.ResetTrafficTime)
	}
	if u := loadUser(t, 31); u.PeriodUsed != 200 || u.ResetTrafficTime.Sub(endB).Abs() > time.Millisecond {
		t.Fatalf("backfill b: used %d, reset %v want %v", u.PeriodUsed, u.ResetTrafficTime, endB)
	}
}

// 缺 period_used 列时：流量统计照常落库、写用户跳过该列；Migrate 补列并只在本次新加时报告。
func TestMySQLPlanColumnMissing(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	t.Cleanup(func() { ConfigurePlanUsage(true, false) })

	if err := db.Exec("ALTER TABLE `user` DROP COLUMN period_used").Error; err != nil {
		t.Fatal(err)
	}
	ConfigurePlanUsage(model.HasPeriodUsed(db), false)
	if planUsageReady.Load() {
		t.Fatal("column dropped but reported ready")
	}
	node := &entity.Node{NodeName: ptr("n"), Key: ptr("k-n"), Rate: 1}
	db.Create(node)
	db.Create(&entity.Rule{RuleName: ptr("r"), NodeID: &node.ID, ChainID: ptr(int64(0)), ListenPort: ptr(int32(8000)), UserID: ptr(int32(3))})
	db.Exec("INSERT INTO `user` (id, username, plan_id) VALUES (3, 'u3', 0)")
	if _, err := reportStats(ctx, agentCtx("k-n"), &req.ReportStatsReq{BatchID: "x", Rules: []req.RulePortStats{{Port: 8000, TCPUp: 10}}}); err != nil {
		t.Fatalf("stats must not depend on period_used: %v", err)
	}
	plan := &entity.TrafficPlan{TotalTraffic: 1, Period: ptr(int32(entity.Month))}
	db.Create(plan)
	if err := AssociatePlan(ctx, 3, plan.ID); err != nil {
		t.Fatalf("associate without column: %v", err)
	}

	added, err := model.Migrate(db)
	if err != nil || len(added) != 1 || added[0] != model.ColPeriodUsed {
		t.Fatalf("migrate = %v, %v", added, err)
	}
	if added, err = model.Migrate(db); err != nil || len(added) != 0 {
		t.Fatalf("second migrate = %v, %v", added, err)
	}
	if !model.HasPeriodUsed(db) {
		t.Fatal("column not added")
	}
}
