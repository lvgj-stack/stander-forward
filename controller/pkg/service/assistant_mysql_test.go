//go:build mysql

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/assistant"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	"github.com/Mr-LvGJ/stander/pkg/config"
	"github.com/Mr-LvGJ/stander/pkg/manager"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/google/uuid"
)

func TestMySQLAssistant(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	sql, err := os.ReadFile("../../scripts/0027_assistant.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(s string) {
		if err := db.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range strings.Split(string(sql), ";") {
		if strings.TrimSpace(s) != "" {
			exec(s)
		}
	}
	exec("DELETE FROM assistant_event")
	exec("DELETE FROM assistant_run")
	exec("CREATE TABLE IF NOT EXISTS role (id int,code varchar(64),enable int)")
	exec("CREATE TABLE IF NOT EXISTS user_roles_role (userId int,roleId int)")
	exec("DELETE FROM role WHERE id=775")
	exec("DELETE FROM user_roles_role WHERE userId=775")
	exec("INSERT INTO role (id,code,enable) VALUES(775,'TEST',1)")
	exec("INSERT INTO user_roles_role VALUES(775,775)")
	exec("INSERT INTO user (id,enable,plan_id,period_used) VALUES (775,1,0,0)")
	c := webCtx(775, "TEST")
	c.Set("assistant.console", true)
	t.Setenv("STANDER_ASSISTANT", "1")
	for _, key := range []string{"KEY", "SKILLS", "FALLBACK_URL", "MEMORY", "AUDIT_DAYS", "QUESTION_DAYS"} {
		t.Setenv("STANDER_ASSISTANT_"+key, "")
	}
	t.Setenv("STANDER_ASSISTANT_WRITERS", "775")
	t.Setenv("STANDER_ASSISTANT_MODEL", "test")
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "PRIVATE") {
			t.Error("leaked rule or node metadata")
		}
		var in struct{ Messages []struct{ Content string } }
		var task assistant.Task
		if json.Unmarshal(b, &in) != nil || len(in.Messages) != 2 || json.Unmarshal([]byte(in.Messages[1].Content), &task) != nil {
			t.Error("invalid model payload")
			return
		}
		action := task.Mode
		if action == "diagnose" || action == "fleet" {
			action = "finish"
		}
		if len(task.Facts) == 3 {
			action = "hour"
		}
		step := assistant.Step{Action: action, Analysis: "参考控制面状态，无法确认端到端连通性。", Evidence: []int64{task.Facts[0].Seq}}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, encode(encode(step)))
	}))
	defer fake.Close()
	t.Setenv("STANDER_ASSISTANT_URL", fake.URL)
	config.SetConfig(&config.Config{Agent: &config.Agent{ListenIp: "127.0.0.1"}})
	defer config.SetConfig(nil)
	var calls atomic.Int32
	var disconnect atomic.Bool
	var dropLock atomic.Int64
	nodeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if id := dropLock.Swap(0); id != 0 {
			var session int64
			if err := db.Raw("SELECT IS_USED_LOCK(CONCAT('stander:rule:',?))", id).Scan(&session).Error; err != nil || session <= 0 {
				t.Error("missing lock", err)
				return
			}
			if err := db.Exec(fmt.Sprintf("KILL CONNECTION %d", session)).Error; err != nil {
				t.Error(err)
				return
			}
			fmt.Fprint(w, `{"Result":{}}`)
			return
		}
		var err error
		switch r.URL.Query().Get("Action") {
		case "AddRule":
			var a req.AddRuleReq
			json.NewDecoder(r.Body).Decode(&a)
			_, err = agentAddRule(ctx, nil, &a)
		case "DeleteRule":
			var a req.DelRuleReq
			json.NewDecoder(r.Body).Decode(&a)
			_, err = agentDelRule(ctx, nil, &a)
		default:
			t.Error("unexpected action")
		}
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		if disconnect.Load() {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `{"Result":{}}`)
	}))
	defer nodeServer.Close()
	port := int32(nodeServer.Listener.Addr().(*net.TCPAddr).Port)
	n := entity.Node{Key: ptr("PRIVATE"), ManagerIP: "127.0.0.1", Port: &port}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	listen := int32(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	defer manager.DelPort(listen, manager.ServicePortType)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "live") }))
	defer upstream.Close()
	rule := entity.Rule{RuleName: ptr("PRIVATE"), UserID: ptr(int32(775)), NodeID: &n.ID, ListenPort: &listen, RemoteAddr: ptr(upstream.Listener.Addr().String()), Protocol: ptr("TCP"), Paused: true}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	other := rule
	other.ID = 0
	other.ListenPort = ptr(int32(123))
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	get := func(id string) *run {
		row, err := loadRun(ctx, c, id)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	start := func(mode string) *resp.RunResp {
		q := &req.StartRunReq{RequestID: uuid.NewString(), Question: "检查规则并按选择处理", Mode: mode, RuleID: rule.ID}
		if _, err := startRun(ctx, webCtx(775, "TEST"), q); err == nil {
			t.Fatal("internal accepted")
		}
		res, err := startRun(ctx, c, q)
		if err != nil {
			t.Fatal(err)
		}
		dup, err := startRun(ctx, c, q)
		if err != nil || dup.RunID != res.RunID {
			t.Fatal("dedup", err)
		}
		work(get(res.RunID))
		res, err = getRun(ctx, c, &req.GetRunReq{RunID: res.RunID})
		if err != nil {
			t.Fatal(err)
		}
		if mode != "diagnose" && res.Proposal == nil {
			t.Fatalf("missing proposal %+v", res)
		}
		return res
	}
	decide := func(res *resp.RunResp, d string) {
		_, err := decideRun(ctx, c, &req.DecideRunReq{RunID: res.RunID, Decision: d, Version: res.Version, ProposalID: res.Proposal.ProposalID})
		if err != nil {
			t.Error(err)
		}
	}
	t.Run("Recovery", func(t *testing.T) {
		res, err := startRun(ctx, c, &req.StartRunReq{RequestID: uuid.NewString(), Question: "检查规则", Mode: "diagnose", RuleID: rule.ID})
		if err != nil {
			t.Fatal(err)
		}
		r := get(res.RunID)
		var cp checkpoint
		if err = json.Unmarshal([]byte(r.Checkpoint), &cp); err != nil {
			t.Fatal(err)
		}
		past := time.Now().Add(-3 * time.Minute)
		cp.Task.Deadline = past.Unix() + 30
		cp.Task.Turns = 1
		cp.Plan.Completed = []tools.Call{{Name: "rule"}}
		cp.Plan.Pending = []tools.Call{{Name: "node"}, {Name: "traffic", Hours: 24}}
		cp.Task.Facts = []assistant.Evidence{{Seq: 2, Kind: "rule", Text: "已有规则"}}
		r.Checkpoint = encode(cp)
		owner := "old"
		r.LeaseOwner = &owner
		if err = transition(r, "running", "worker", "rule", "已有规则"); err != nil {
			t.Fatal(err)
		}
		staleRow := get(r.ID)
		staleRow.LeaseUntil = &past
		work(staleRow)
		if get(r.ID).Version != r.Version {
			t.Fatal("stole live lease")
		}
		if err = db.Model(r).UpdateColumn("lease_until", past).Error; err != nil {
			t.Fatal(err)
		}
		work(get(r.ID))
		r = get(r.ID)
		if err = json.Unmarshal([]byte(r.Checkpoint), &cp); err != nil || r.State != "done" || len(cp.Task.Facts) != 4 || cp.Task.Facts[0].Text != "已有规则" || cp.Task.Turns < 3 || cp.Task.Deadline > time.Now().Unix()+31+int64(assistantRunLeaseTTL/time.Second) {
			t.Fatalf("recovery %s %+v", r.State, cp.Task)
		}
	})
	t.Run("DiagnosisReplay", func(t *testing.T) {
		res := start("diagnose")
		if res.State != "done" || calls.Load() != 0 || !strings.Contains(encode(res.Events), "无流量样本") || !strings.Contains(encode(res.Events), "已暂停") {
			t.Fatalf("%+v", res)
		}
		otherCtx := webCtx(777, "TEST")
		otherCtx.Set("assistant.console", true)
		if _, err := loadRun(ctx, otherCtx, res.RunID); err == nil {
			t.Fatal("cross user")
		}
		if _, err := getRun(ctx, c, &req.GetRunReq{RunID: res.RunID, After: res.Version}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("ZeroAndOffline", func(t *testing.T) {
		if err := db.Create(&entity.UserRoleNodeMapping{RoleCode: ptr("TEST"), NodeID: int32(n.ID)}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO node_status(node_id,last_full_at) VALUES(?,?)", n.ID, time.Now().Add(-time.Hour)).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO rule_traffic_hourly(rule_id,hour,node_id) VALUES(?,?,?)", rule.ID, hourOf(time.Now()), n.ID).Error; err != nil {
			t.Fatal(err)
		}
		res := start("diagnose")
		if text := encode(res.Events); !strings.Contains(text, "offline") || !strings.Contains(text, "原始流量 0 字节") {
			t.Fatal(text)
		}
		t.Setenv("STANDER_ASSISTANT_URL", "")
		res = start("diagnose")
		if res.State != "failed" || !strings.Contains(encode(res.Events), "原始流量 0 字节") {
			t.Fatal(res)
		}
	})
	t.Run("FleetScopeAndMemory", func(t *testing.T) {
		catalog, err := listAssistantSkills(ctx, c, &req.EmptyReq{})
		if err != nil || len(catalog.Rules) < 2 || len(catalog.Fleet) != 1 {
			t.Fatal(catalog, err)
		}
		h, err := recall(ctx, &run{UID: 775, RoleCode: "TEST", RuleID: rule.ID})
		if err != nil || len(h) == 0 {
			t.Fatal("missing history", err)
		}
		for _, r := range []*run{{UID: 775, RoleCode: "OTHER", RuleID: rule.ID}, {UID: 776, RoleCode: "TEST", RuleID: rule.ID}, {UID: 775, RoleCode: "TEST", RuleID: other.ID}} {
			history, err := recall(ctx, r)
			if err != nil || len(history) != 0 {
				t.Fatal("memory leak")
			}
		}
		end := hourOf(time.Now())
		for _, v := range []struct{ id, previous, current int64 }{{rule.ID, 100, 49}, {other.ID, 100, 50}, {9999, 500, 0}} {
			if err := db.Exec("INSERT INTO rule_traffic_hourly(rule_id,hour,node_id,raw_bytes) VALUES(?,?,?,?),(?,?,?,?)", v.id, end.Add(-26*time.Hour), n.ID, v.previous, v.id, end.Add(-2*time.Hour), n.ID, v.current).Error; err != nil {
				t.Fatal(err)
			}
		}
		q := &req.StartRunReq{RequestID: uuid.NewString(), Mode: "fleet", Question: "检查所有节点的流量下降"}
		res, err := startRun(ctx, c, q)
		if err != nil {
			t.Fatal(err)
		}
		work(get(res.RunID))
		res, err = getRun(ctx, c, &req.GetRunReq{RunID: res.RunID})
		if err != nil {
			t.Fatal(err)
		}
		text := encode(res.Events)
		if res.State != "done" || res.Proposal != nil || !strings.Contains(text, "下降超过 50% 共 1 条") || !strings.Contains(text, "-51.0%") || !strings.Contains(text, "离线 1 个") || strings.Contains(text, "9999") {
			t.Fatal(text)
		}
		q.Mode = "resume"
		if _, err := startRun(ctx, c, q); err == nil {
			t.Fatal("fleet write")
		}
		q.Skill = "fleet"
		q.RuleID = rule.ID
		if _, err := startRun(ctx, c, q); err == nil {
			t.Fatal("skill escaped scope")
		}
		if err := db.Exec("UPDATE rules SET user_id=776 WHERE id=?", other.ID).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := loadRun(ctx, c, res.RunID); err == nil {
			t.Fatal("stale fleet access")
		}
		db.Exec("UPDATE rules SET user_id=775 WHERE id=?", other.ID)
	})
	t.Run("PolicyRestart", func(t *testing.T) {
		for _, approved := range []bool{false, true} {
			res := start("resume")
			if approved {
				decide(res, "approve")
			}
			t.Setenv("STANDER_ASSISTANT_WRITERS", "")
			if err := invalidateProposals(db); err != nil {
				t.Fatal(err)
			}
			t.Setenv("STANDER_ASSISTANT_WRITERS", "775")
			if get(res.RunID).State != "expired" {
				t.Fatal("revived proposal")
			}
		}
	})
	t.Run("RevokeAndExpire", func(t *testing.T) {
		res := start("resume")
		exec("UPDATE user SET enable=0 WHERE id=775")
		if _, err := loadRun(ctx, c, res.RunID); err == nil {
			t.Fatal("revoked user")
		}
		exec("UPDATE user SET enable=1 WHERE id=775")
		row := get(res.RunID)
		past := time.Now().Add(-time.Minute)
		row.ExpiresAt = &past
		work(row)
		if get(res.RunID).State != "expired" {
			t.Fatal("expiry")
		}
		res = start("resume")
		decide(res, "approve")
		t.Setenv("STANDER_ASSISTANT_WRITERS", "")
		work(get(res.RunID))
		if get(res.RunID).State != "expired" || calls.Load() != 0 {
			t.Fatal("write switch")
		}
	})
	t.Run("RejectCancelStale", func(t *testing.T) {
		res := start("resume")
		decide(res, "reject")
		if get(res.RunID).State != "rejected" {
			t.Fatal("reject")
		}
		res = start("resume")
		if _, err := cancelRun(ctx, c, &req.CancelRunReq{RunID: res.RunID}); err != nil {
			t.Fatal(err)
		}
		decide(res, "approve")
		if get(res.RunID).State != "cancelled" {
			t.Fatal("cancel")
		}
		res = start("resume")
		decide(res, "approve")
		if _, err := modifyRule(ctx, c, &req.ModifyRuleReq{ID: rule.ID, RuleName: "changed"}); err != nil {
			t.Fatal(err)
		}
		work(get(res.RunID))
		if get(res.RunID).State != "expired" || calls.Load() != 0 {
			t.Fatal("stale proposal executed")
		}
	})
	t.Run("ApprovalRace", func(t *testing.T) {
		res := start("resume")
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() { defer wg.Done(); decide(res, "approve") }()
		}
		wg.Wait()
		a, b := get(res.RunID), get(res.RunID)
		for _, row := range []*run{a, b} {
			wg.Add(1)
			go func() { defer wg.Done(); work(row) }()
		}
		wg.Wait()
		if get(res.RunID).State != "done" || calls.Load() != 1 {
			t.Fatalf("calls=%d state=%s", calls.Load(), get(res.RunID).State)
		}
		client := http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		result, err := client.Get("http://" + addr)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(result.Body)
		result.Body.Close()
		if string(data) != "live" {
			t.Fatal("native forwarding failed")
		}
		res = start("pause")
		decide(res, "approve")
		work(get(res.RunID))
		if get(res.RunID).State != "done" || calls.Load() != 2 {
			t.Fatal("pause")
		}
		if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			conn.Close()
			t.Fatal("port still open")
		}
		if err := db.First(&other, other.ID).Error; err != nil || !other.Paused {
			t.Fatal("other changed")
		}
	})
	t.Run("DispatchRecovery", func(t *testing.T) {
		res := start("resume")
		decide(res, "approve")
		row := get(res.RunID)
		if err := transition(row, "executing", "worker", "executing", "模拟下发后中断"); err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		work(get(res.RunID))
		if get(res.RunID).State != "uncertain" || calls.Load() != before {
			t.Fatal("unexpected retry")
		}
	})

	t.Run("LostLock", func(t *testing.T) {
		res := start("resume")
		decide(res, "approve")
		dropLock.Store(rule.ID)
		work(get(res.RunID))
		current, err := ownRule(ctx, c, rule.ID)
		if err != nil || !current.Paused || get(res.RunID).State != "uncertain" {
			t.Fatal("stale writer committed after losing its lock", err)
		}
	})
	t.Run("LostAcknowledgement", func(t *testing.T) {
		res := start("resume")
		decide(res, "approve")
		disconnect.Store(true)
		before := calls.Load()
		work(get(res.RunID))
		if get(res.RunID).State != "uncertain" || calls.Load() != before+1 {
			t.Fatal("lost response was retried or marked successful")
		}
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal("node did not accept", err)
		}
		conn.Close()
	})
	t.Run("Retention", func(t *testing.T) {
		exec("UPDATE assistant_run SET updated_at=DATE_SUB(NOW(),INTERVAL 8 DAY)")
		purgeAssistant(db)
		var count int64
		if db.Model(&run{}).Where("JSON_EXTRACT(checkpoint,'$.Task') IS NOT NULL").Count(&count).Error != nil || count != 0 {
			t.Fatal("checkpoint retained")
		}
		exec("UPDATE assistant_run SET updated_at=DATE_SUB(NOW(),INTERVAL 91 DAY)")
		purgeAssistant(db)
		if db.Model(&entity.AssistantEvent{}).Count(&count).Error != nil || count != 0 {
			t.Fatal("events retained")
		}
	})
}
