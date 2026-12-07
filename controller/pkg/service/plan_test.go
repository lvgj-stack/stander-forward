package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

// 套餐逻辑的纯函数与权限单测（spec 0013），不依赖数据库。

func p32(v int32) *int32        { return &v }
func p64(v int64) *int64        { return &v }
func pt(t time.Time) *time.Time { return &t }
func pstr(s string) *string     { return &s }
func testPlan(id int64, total int64, period entity.PlanPeriod) entity.TrafficPlan {
	return entity.TrafficPlan{ID: id, TotalTraffic: total, Period: p32(int32(period)), PlanName: pstr("plan")}
}

var planNow = time.Date(2026, 12, 7, 20, 0, 0, 0, time.Local)

func TestPlanStatusOf(t *testing.T) {
	plan := testPlan(1, 100, entity.Month)
	cases := []struct {
		name string
		u    entity.User
		want string
	}{
		{"no plan", entity.User{}, PlanStatusNone},
		{"plan row missing", entity.User{PlanID: 9}, PlanStatusNone},
		{"active", entity.User{PlanID: 1, TrafficPlan: plan, PeriodUsed: 99, ExpirationTime: pt(planNow.Add(time.Hour))}, PlanStatusActive},
		{"never expire", entity.User{PlanID: 1, TrafficPlan: plan, PeriodUsed: 10}, PlanStatusActive},
		{"exceeded at total", entity.User{PlanID: 1, TrafficPlan: plan, PeriodUsed: 100}, PlanStatusExceeded},
		{"zero total never exceeded", entity.User{PlanID: 1, TrafficPlan: testPlan(1, 0, entity.Month), PeriodUsed: 100}, PlanStatusActive},
		{"expired at now", entity.User{PlanID: 1, TrafficPlan: plan, ExpirationTime: pt(planNow)}, PlanStatusExpired},
		{"expired beats exceeded", entity.User{PlanID: 1, TrafficPlan: plan, PeriodUsed: 500, ExpirationTime: pt(planNow.Add(-time.Hour))}, PlanStatusExpired},
	}
	for _, c := range cases {
		if got := planStatusOf(&c.u, planNow); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestNextResetTime(t *testing.T) {
	anchor := time.Date(2026, 1, 15, 10, 0, 0, 0, time.Local)
	cases := []struct {
		name   string
		end    *time.Time
		period entity.PlanPeriod
		want   time.Time
		ok     bool
	}{
		{"no period yet", nil, entity.Month, planNow.AddDate(0, 1, 0), true},
		{"future end unchanged", pt(planNow.Add(time.Hour)), entity.Month, planNow.Add(time.Hour), true},
		{"end == now rolls", pt(planNow), entity.Month, planNow.AddDate(0, 1, 0), true},
		// 停了几个周期：按原锚点（每月 15 日 10:00）顺延，而不是从现在起算
		{"keeps anchor", pt(anchor), entity.Month, time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local), true},
		{"quarter", pt(anchor), entity.Quarter, time.Date(2027, 1, 15, 10, 0, 0, 0, time.Local), true},
		{"half year", pt(anchor), entity.HalfYear, time.Date(2027, 1, 15, 10, 0, 0, 0, time.Local), true},
		{"year", pt(anchor), entity.Year, time.Date(2027, 1, 15, 10, 0, 0, 0, time.Local), true},
		{"ancient data restarts from now", pt(time.Date(1800, 1, 1, 0, 0, 0, 0, time.Local)), entity.Month, planNow.AddDate(0, 1, 0), true},
		{"unknown period", pt(anchor), entity.PlanPeriod(99), time.Time{}, false},
		{"negative period", nil, entity.PlanPeriod(-1), time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := nextResetTime(c.end, c.period, planNow)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestBackfillWindow(t *testing.T) {
	// 重置时间在未来：当前周期 [11-20 10:00, 12-20 10:00)，从 11-20 零点开始累计
	end, from, ok := backfillWindow(pt(time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)), entity.Month, planNow)
	if !ok || !end.Equal(time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)) || !from.Equal(time.Date(2026, 11, 20, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("future reset: %v %v %v", end, from, ok)
	}
	// 重置时间停在过去：先按锚点顺延
	end, from, ok = backfillWindow(pt(time.Date(2026, 3, 5, 8, 0, 0, 0, time.Local)), entity.Month, planNow)
	if !ok || !end.Equal(time.Date(2027, 1, 5, 8, 0, 0, 0, time.Local)) || !from.Equal(time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("stale reset: %v %v %v", end, from, ok)
	}
	if _, _, ok := backfillWindow(nil, entity.PlanPeriod(7), planNow); ok {
		t.Fatal("unknown period must not be ok")
	}
}

func TestAssociatePlanFields(t *testing.T) {
	plan := testPlan(2, 100, entity.Quarter)
	f, err := associatePlanFields(&plan, planNow)
	if err != nil {
		t.Fatal(err)
	}
	want := planNow.AddDate(0, 3, 0)
	if f[colPlanID] != int64(2) || f[colPeriodUsed] != int64(0) || f[colResetTime] != want || f[colExpiration] != want {
		t.Fatalf("fields = %v", f)
	}
	bad := entity.TrafficPlan{ID: 3}
	if _, err := associatePlanFields(&bad, planNow); err == nil {
		t.Fatal("plan without period must fail")
	}
}

func TestAssociatePlanZero(t *testing.T) {
	// PlanId 为 0：不绑定，直接成功（不会碰数据库，未初始化 dal 也不 panic）
	if err := AssociatePlan(context.Background(), 5, 0); err != nil {
		t.Fatal(err)
	}
}

func TestEditUserFields(t *testing.T) {
	monthly, yearly := testPlan(1, 100, entity.Month), testPlan(2, 1000, entity.Year)
	exp := planNow.AddDate(0, 0, 30)
	reset := planNow.AddDate(0, 0, 10)
	bound := func() *entity.User {
		return &entity.User{ID: p32(3), PlanID: 1, TrafficPlan: monthly, ResetTrafficTime: pt(reset), PeriodUsed: 42}
	}
	cases := []struct {
		name    string
		u       *entity.User
		newPlan *entity.TrafficPlan
		r       req.EditUserReq
		want    map[string]any
		err     string
	}{
		{"nothing", bound(), nil, req.EditUserReq{ID: 3}, map[string]any{}, ""},
		{"set expiration", bound(), nil, req.EditUserReq{ID: 3, ExpirationTime: &exp}, map[string]any{colExpiration: exp}, ""},
		{"never expire", bound(), nil, req.EditUserReq{ID: 3, NeverExpire: true}, map[string]any{colExpiration: nil}, ""},
		{"both expiration flags", bound(), nil, req.EditUserReq{ID: 3, ExpirationTime: &exp, NeverExpire: true}, nil, "不能同时设置"},
		{"same plan is no-op", bound(), nil, req.EditUserReq{ID: 3, PlanId: p64(1)}, map[string]any{}, ""},
		{"unbind", bound(), nil, req.EditUserReq{ID: 3, PlanId: p64(0)},
			map[string]any{colPlanID: int64(0), colResetTime: nil, colPeriodUsed: int64(0)}, ""},
		// 换套餐保留当前周期与已用
		{"change plan keeps period", bound(), &yearly, req.EditUserReq{ID: 3, PlanId: p64(2)}, map[string]any{colPlanID: int64(2)}, ""},
		{"change plan and reset", bound(), &yearly, req.EditUserReq{ID: 3, PlanId: p64(2), ResetTraffic: true},
			map[string]any{colPlanID: int64(2), colPeriodUsed: int64(0), colResetTime: planNow.AddDate(1, 0, 0)}, ""},
		// 原来未绑定：绑定即开始新周期
		{"bind from none", &entity.User{ID: p32(3), PeriodUsed: 999}, &monthly, req.EditUserReq{ID: 3, PlanId: p64(1)},
			map[string]any{colPlanID: int64(1), colPeriodUsed: int64(0), colResetTime: planNow.AddDate(0, 1, 0)}, ""},
		{"bound without period", &entity.User{ID: p32(3), PlanID: 2, TrafficPlan: yearly}, &monthly, req.EditUserReq{ID: 3, PlanId: p64(1)},
			map[string]any{colPlanID: int64(1), colPeriodUsed: int64(0), colResetTime: planNow.AddDate(0, 1, 0)}, ""},
		{"plan not found", bound(), nil, req.EditUserReq{ID: 3, PlanId: p64(7), NeverExpire: true}, nil, "套餐 7 不存在"},
		{"reset traffic", bound(), nil, req.EditUserReq{ID: 3, ResetTraffic: true},
			map[string]any{colPeriodUsed: int64(0), colResetTime: planNow.AddDate(0, 1, 0)}, ""},
		{"reset without plan", &entity.User{ID: p32(3)}, nil, req.EditUserReq{ID: 3, ResetTraffic: true}, nil, "未绑定套餐"},
		{"unbind and reset", bound(), nil, req.EditUserReq{ID: 3, PlanId: p64(0), ResetTraffic: true}, nil, "未绑定套餐"},
		{"reset with broken plan", &entity.User{ID: p32(3), PlanID: 1}, nil, req.EditUserReq{ID: 3, ResetTraffic: true}, nil, "周期无效"},
		{"renew and reset", bound(), nil, req.EditUserReq{ID: 3, ExpirationTime: &exp, ResetTraffic: true},
			map[string]any{colExpiration: exp, colPeriodUsed: int64(0), colResetTime: planNow.AddDate(0, 1, 0)}, ""},
	}
	for _, c := range cases {
		r := c.r
		got, err := editUserFields(c.u, c.newPlan, &r, planNow)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected err %v", c.name, err)
			continue
		}
		if !sameFields(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func sameFields(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		at, aIsTime := av.(time.Time)
		bt, bIsTime := bv.(time.Time)
		if aIsTime || bIsTime {
			if !aIsTime || !bIsTime || !at.Equal(bt) {
				return false
			}
			continue
		}
		if av != bv {
			return false
		}
	}
	return true
}

func TestPlanInfoOf(t *testing.T) {
	u := &entity.User{ID: p32(3), Username: pstr("alice"), PlanID: 1, TrafficPlan: testPlan(1, 3*gb, entity.Quarter),
		PeriodUsed: gb + 5, ResetTrafficTime: pt(planNow.Add(time.Hour))}
	got := planInfoOf(u, planNow)
	if got.Username != "alice" || got.PlanId != 1 || got.PlanName != "plan" || got.PlanPeriod != int32(entity.Quarter) ||
		got.Status != PlanStatusActive || got.ExpirationTime != nil || got.ResetTrafficTime == nil ||
		got.PlanBytes != 3*gb || got.UsedBytes != gb+5 || got.PlanTraffic != 3 || got.UsedTraffic != 1 {
		t.Fatalf("plan info = %+v", got)
	}
	// 未绑定：不返回任何套餐数据（旧实现返回「测试套餐」和当前时间）
	none := planInfoOf(&entity.User{ID: p32(4), Username: pstr("bob"), PeriodUsed: 123, ResetTrafficTime: pt(planNow)}, planNow)
	if none.Username != "bob" || none.Status != PlanStatusNone || none.PlanId != 0 || none.PlanName != "" ||
		none.ExpirationTime != nil || none.ResetTrafficTime != nil || none.UsedBytes != 0 || none.PlanBytes != 0 {
		t.Fatalf("none = %+v", none)
	}
}

func TestUserTo(t *testing.T) {
	u := &entity.User{ID: p32(3), Password: pstr("hash"), PlanID: 1, TrafficPlan: testPlan(1, gb, entity.Month), PeriodUsed: 2 * gb}
	got := userTo(u, planNow)
	if got.Password != nil || got.Status != PlanStatusExceeded || got.UsedBytes != 2*gb || got.UsedTraffic != 2 {
		t.Fatalf("user = %+v", got)
	}
	none := userTo(&entity.User{ID: p32(4), PeriodUsed: 77}, planNow)
	if none.Status != PlanStatusNone || none.UsedBytes != 0 {
		t.Fatalf("none = %+v", none)
	}
}

func callerCtx(uid int32, role string) *app.RequestContext {
	c := app.NewContext(0)
	c.Set(common.HeaderUserKey, uid)
	c.Set(common.HeaderRoleKey, role)
	return c
}

func TestPlanPermissions(t *testing.T) {
	ctx := context.Background()
	user := callerCtx(3, "USER")
	if _, err := listUsers(ctx, user, &req.ListUsersReq{}); err != permissionDenyError {
		t.Errorf("ListUsers by user: %v", err)
	}
	if _, err := editUser(ctx, user, &req.EditUserReq{ID: 3, NeverExpire: true}); err != permissionDenyError {
		t.Errorf("EditUser by user (self renew): %v", err)
	}
	if _, err := getUserPlanInfo(ctx, user, &req.GetUserPlanInfoReq{UserId: 4}); err != permissionDenyError {
		t.Errorf("GetUserPlanInfo of others: %v", err)
	}
	if _, err := listUsers(ctx, callerCtx(0, ""), &req.ListUsersReq{}); err != permissionDenyError {
		t.Errorf("ListUsers without identity: %v", err)
	}
}

// 套餐管理（spec 0019）：非超级管理员（含无身份）调用三个写接口都被拒绝，且在碰数据库之前返回。
func TestPlanManagePermissions(t *testing.T) {
	ctx := context.Background()
	valid := req.AddPlanReq{PlanName: "月付", TotalTraffic: gb, Period: int32(entity.Month)}
	for _, c := range []*app.RequestContext{callerCtx(3, "USER"), callerCtx(0, "")} {
		if _, err := addPlan(ctx, c, &valid); err != permissionDenyError {
			t.Errorf("AddPlan: %v", err)
		}
		if _, err := editPlan(ctx, c, &req.EditPlanReq{ID: 1, PlanName: valid.PlanName, TotalTraffic: valid.TotalTraffic}); err != permissionDenyError {
			t.Errorf("EditPlan: %v", err)
		}
		if _, err := deletePlan(ctx, c, &req.DeletePlanReq{ID: 1}); err != permissionDenyError {
			t.Errorf("DeletePlan: %v", err)
		}
	}
}

func TestPlanOf(t *testing.T) {
	long := strings.Repeat("套", maxPlanNameLen)
	cases := []struct {
		name    string
		plan    string
		total   int64
		period  int32
		want    string // 规范化后的名称
		wantErr string
	}{
		{"ok", "月付 200G", 200 * gb, int32(entity.Month), "月付 200G", ""},
		{"trim", "  年付 \t", 1, int32(entity.Year), "年付", ""},
		{"64 runes", long, 1, int32(entity.Quarter), long, ""},
		{"half year", "半年", 1, int32(entity.HalfYear), "半年", ""},
		{"empty", "", gb, 0, "", "不能为空"},
		{"blank", "   ", gb, 0, "", "不能为空"},
		{"too long", long + "x", gb, 0, "", "不能超过 64"},
		{"zero traffic", "a", 0, 0, "", "大于 0"},
		{"negative traffic", "a", -1, 0, "", "大于 0"},
		{"negative period", "a", 1, -1, "", "周期 -1 无效"},
		{"unknown period", "a", 1, 4, "", "周期 4 无效"},
	}
	for _, c := range cases {
		p, err := planOf(c.plan, c.total, c.period)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if *p.PlanName != c.want || p.TotalTraffic != c.total || *p.Period != c.period || p.ID != 0 {
			t.Errorf("%s: got %q %d %d id=%d", c.name, *p.PlanName, p.TotalTraffic, *p.Period, p.ID)
		}
	}
}
