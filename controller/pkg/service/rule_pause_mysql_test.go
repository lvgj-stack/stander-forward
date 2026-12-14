//go:build mysql

// 规则暂停 / 启动的集成测试（spec 0021），运行方式见 stats_mysql_test.go 头部。
package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

// recordingAgent 记录控制面下发的 action；fail 非空时对应 action 返回 500 {"Error": fail[action]}。
type recordingAgent struct {
	mu    sync.Mutex
	calls []agentCall
	fail  map[string]string
	srv   *httptest.Server
}

type agentCall struct {
	Action string
	Body   map[string]any
}

func newRecordingAgent(t *testing.T) *recordingAgent {
	a := &recordingAgent{fail: map[string]string{}}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bs, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(bs, &body)
		action := r.URL.Query().Get("Action")
		a.mu.Lock()
		a.calls = append(a.calls, agentCall{Action: action, Body: body})
		msg, failed := a.fail[action]
		a.mu.Unlock()
		if failed {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"Error": msg})
			return
		}
		_, _ = w.Write([]byte(`{"Result":{}}`))
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *recordingAgent) port(t *testing.T) int32 {
	u, _ := url.Parse(a.srv.URL)
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return int32(p)
}

// take 返回并清空已记录的调用。
func (a *recordingAgent) take() []agentCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.calls
	a.calls = nil
	return out
}

func TestMySQLPauseResumeRule(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	agent := newRecordingAgent(t)

	node := &entity.Node{NodeName: ptr("tokyo"), Key: ptr("k1"), ManagerIP: "127.0.0.1", Port: ptr(agent.port(t))}
	if err := db.Create(node).Error; err != nil {
		t.Fatal(err)
	}
	// 普通用户在节点上建规则需要节点授权（spec 0022）
	db.Create(&entity.UserRoleNodeMapping{RoleCode: ptr("USER"), NodeID: int32(node.ID)})
	newRule := func(name string, port int32, uid int32) *entity.Rule {
		r := &entity.Rule{RuleName: ptr(name), NodeID: &node.ID, ChainID: ptr(int64(0)), ListenPort: ptr(port),
			RemoteAddr: ptr("1.1.1.1:443"), Protocol: ptr("TCP"), UserID: ptr(uid)}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	r1 := newRule("game", 8000, 3)
	r2 := newRule("web", 8001, 4)

	owner, other, admin := webCtx(3, "USER"), webCtx(4, "USER"), webCtx(1, common.SUPER_ADMIN)
	paused := func(id int64) bool {
		t.Helper()
		r, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(id)).First()
		if err != nil {
			t.Fatal(err)
		}
		return r.Paused
	}
	expectCalls := func(step string, want ...string) []agentCall {
		t.Helper()
		calls := agent.take()
		var got []string
		for _, c := range calls {
			got = append(got, c.Action)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: agent calls %v, want %v", step, got, want)
		}
		return calls
	}
	registered := func() []int32 {
		t.Helper()
		res, err := registerNode(ctx, agentCtx("k1"), &req.RegisterNodeReq{Port: agent.port(t)})
		if err != nil {
			t.Fatal(err)
		}
		var ports []int32
		for _, r := range res.Rules {
			ports = append(ports, r.ListenPort)
		}
		return ports
	}
	listed := func(status string) []int64 {
		t.Helper()
		res, err := listRule(ctx, admin, &req.ListRuleReq{Status: status, OrderBy: "id", Asc: true})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, r := range res.Rules {
			ids = append(ids, r.ID)
		}
		return ids
	}

	// R4：不能操作别人的规则
	if _, err := pauseRule(ctx, other, &req.PauseRuleReq{ID: r1.ID}); err == nil {
		t.Fatal("pause other's rule: want error")
	}
	expectCalls("pause other's rule")

	// R1 + R3：暂停下发 DeleteRule，重复暂停不再下发
	if _, err := pauseRule(ctx, owner, &req.PauseRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	calls := expectCalls("pause", "DeleteRule")
	if calls[0].Body["Port"] != float64(8000) {
		t.Fatalf("pause: DeleteRule body %v", calls[0].Body)
	}
	if !paused(r1.ID) {
		t.Fatal("pause: rule not paused")
	}
	if _, err := pauseRule(ctx, owner, &req.PauseRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	expectCalls("pause again")

	// R5：注册时不下发已暂停的规则
	if got := registered(); !slices.Equal(got, []int32{8001}) {
		t.Fatalf("register: ports %v, want [8001]", got)
	}

	// R9：按状态筛选
	if got := listed(req.ListRulePaused); !slices.Equal(got, []int64{r1.ID}) {
		t.Fatalf("list paused: %v", got)
	}
	if got := listed(req.ListRuleRunning); !slices.Equal(got, []int64{r2.ID}) {
		t.Fatalf("list running: %v", got)
	}
	if got := listed(""); !slices.Equal(got, []int64{r1.ID, r2.ID}) {
		t.Fatalf("list all: %v", got)
	}

	// R8：已暂停规则的端口不能被新规则 / 改端口占用
	_, err := addRule(ctx, owner, &req.AddRuleReq{RuleName: "dup", NodeId: node.ID, ListenPort: 8000, RemoteAddr: "2.2.2.2:443"})
	if err == nil || err.Error() != "端口 8000 已被规则「game」（已暂停）占用" {
		t.Fatalf("add on paused port: err %v", err)
	}
	if _, err := modifyRule(ctx, other, &req.ModifyRuleReq{ID: r2.ID, ListenPort: 8000}); err == nil {
		t.Fatal("modify to paused port: want error")
	}
	expectCalls("port taken")

	// R6：修改已暂停的规则只改记录
	if _, err := modifyRule(ctx, owner, &req.ModifyRuleReq{ID: r1.ID, RemoteAddr: "3.3.3.3:443", ListenPort: 8002}); err != nil {
		t.Fatal(err)
	}
	expectCalls("modify paused")
	// 非超级管理员不能修改别人的规则
	if _, err := modifyRule(ctx, other, &req.ModifyRuleReq{ID: r1.ID, RuleName: "x"}); err == nil {
		t.Fatal("modify other's rule: want error")
	}

	// R2：启动失败保持暂停
	agent.fail["AddRule"] = "listen tcp :8002: bind: address already in use"
	if _, err := resumeRule(ctx, owner, &req.ResumeRuleReq{ID: r1.ID}); err == nil {
		t.Fatal("resume with agent error: want error")
	}
	expectCalls("resume failed", "AddRule")
	if !paused(r1.ID) {
		t.Fatal("resume failed: rule should stay paused")
	}
	delete(agent.fail, "AddRule")

	// R2：启动按修改后的配置下发 AddRule；R3：重复启动不再下发
	if _, err := resumeRule(ctx, admin, &req.ResumeRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	calls = expectCalls("resume", "AddRule")
	if b := calls[0].Body; b["ListenPort"] != float64(8002) || b["RemoteAddr"] != "3.3.3.3:443" || b["ChainType"] != "TCP" || b["ChainAddr"] != "" {
		t.Fatalf("resume: AddRule body %v", b)
	}
	if paused(r1.ID) {
		t.Fatal("resume: rule still paused")
	}
	if _, err := resumeRule(ctx, owner, &req.ResumeRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	expectCalls("resume again")
	if got := registered(); !slices.Equal(got, []int32{8002, 8001}) && !slices.Equal(got, []int32{8001, 8002}) {
		t.Fatalf("register after resume: ports %v", got)
	}

	// R1：暂停时 agent 返回其他错误（超时等）不改状态
	agent.fail["DeleteRule"] = "boom"
	if _, err := pauseRule(ctx, owner, &req.PauseRuleReq{ID: r1.ID}); err == nil {
		t.Fatal("pause with agent error: want error")
	}
	expectCalls("pause failed", "DeleteRule")
	if paused(r1.ID) {
		t.Fatal("pause failed: rule should keep running")
	}
	// agent 上已没有该服务（gost）视为已关闭
	agent.fail["DeleteRule"] = "service tcp-8002 not found"
	if _, err := pauseRule(ctx, owner, &req.PauseRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	expectCalls("pause, service gone", "DeleteRule")
	delete(agent.fail, "DeleteRule")

	// R7：删除已暂停的规则不下发 agent
	if _, err := delRule(ctx, owner, &req.DelRuleReq{ID: r1.ID}); err != nil {
		t.Fatal(err)
	}
	expectCalls("delete paused")

	// R1：agent 不可达（connection refused）时照样标记暂停
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := int32(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	if _, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(node.ID)).UpdateSimple(dal.Node.Port.Value(deadPort)); err != nil {
		t.Fatal(err)
	}
	if _, err := pauseRule(ctx, other, &req.PauseRuleReq{ID: r2.ID}); err != nil {
		t.Fatalf("pause with agent down: %v", err)
	}
	if !paused(r2.ID) {
		t.Fatal("pause with agent down: rule not paused")
	}
	if _, err := resumeRule(ctx, other, &req.ResumeRuleReq{ID: r2.ID}); err == nil || !paused(r2.ID) {
		t.Fatalf("resume with agent down: err %v, want error and stay paused", err)
	}
}

// R11：老库没有 paused 列时 agent 注册照常（全部规则下发），Migrate 补列后可暂停。
func TestMySQLRulePausedColumnMigration(t *testing.T) {
	setupMySQL(t)
	ctx := context.Background()
	db := model.GetDb()
	node := &entity.Node{NodeName: ptr("tokyo"), Key: ptr("k1"), ManagerIP: "127.0.0.1", Port: ptr(int32(1))}
	db.Create(node)
	for _, port := range []int32{8000, 8001} {
		db.Create(&entity.Rule{NodeID: &node.ID, ChainID: ptr(int64(0)), ListenPort: ptr(port), RemoteAddr: ptr("1.1.1.1:443"), Protocol: ptr("TCP")})
	}
	if err := db.Exec("ALTER TABLE rules DROP COLUMN paused").Error; err != nil {
		t.Fatal(err)
	}
	res, err := registerNode(ctx, agentCtx("k1"), &req.RegisterNodeReq{Port: 1})
	if err != nil {
		t.Fatalf("register without paused column: %v", err)
	}
	if len(res.Rules) != 2 {
		t.Fatalf("register without paused column: %d rules, want 2", len(res.Rules))
	}
	added, err := model.Migrate(db)
	if err != nil || !slices.Contains(added, model.ColRulePaused) {
		t.Fatalf("migrate: added %v, err %v", added, err)
	}
	if _, err := dal.Rule.WithContext(ctx).Where(dal.Rule.Paused.Is(false)).Find(); err != nil {
		t.Fatalf("query paused after migrate: %v", err)
	}
}
