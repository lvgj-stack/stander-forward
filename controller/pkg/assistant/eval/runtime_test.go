// Package eval runs deterministic, offline protocol fixtures against the real runtime.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/assistant/checkpoint"
	cb "github.com/Mr-LvGJ/stander/pkg/assistant/context"
	"github.com/Mr-LvGJ/stander/pkg/assistant/hooks"
	"github.com/Mr-LvGJ/stander/pkg/assistant/model"
	"github.com/Mr-LvGJ/stander/pkg/assistant/planner"
	ar "github.com/Mr-LvGJ/stander/pkg/assistant/runtime"
	"github.com/Mr-LvGJ/stander/pkg/assistant/skills"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
)

func TestRuntimeReplay(t *testing.T) {
	t.Setenv("STANDER_ASSISTANT_FORMAT", "tools")
	t.Setenv("STANDER_ASSISTANT_STREAM", "1")
	t.Setenv("STANDER_ASSISTANT_FALLBACK_URL", "")
	var parent, children atomic.Int32
	ready := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model    string
			Messages []struct{ Content string }
			Tools    []struct{ Function struct{ Name string } }
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) != 2 {
			t.Error("bad request")
			return
		}
		var task model.Task
		if json.Unmarshal([]byte(input.Messages[1].Content), &task) != nil || len(task.Facts) == 0 {
			t.Error("bad context")
			return
		}
		if input.Model == "specialist" {
			want := "fleet_drops"
			if strings.Contains(task.Question, "节点") {
				want = "fleet_nodes"
			}
			if len(task.Facts) != 1 || task.Facts[0].Kind != want {
				t.Errorf("specialist %s: %+v", want, task.Facts)
			}
			if len(input.Tools) != 1 || input.Tools[0].Function.Name != "finish" || len(task.History) > 0 || task.Mode != "diagnose" {
				t.Error("child escaped its scope")
			}
			if children.Add(1) == 2 {
				close(ready)
			}
			select {
			case <-ready:
			case <-time.After(2 * time.Second):
				t.Error("children did not overlap")
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"Action\":\"finish\",\"Analysis\":\"专项建议\",\"Evidence\":[%d]}"}}]}`, task.Facts[0].Seq)
			return
		}
		if parent.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"function":{"name":"network_review","arguments":"{}"}},{"function":{"name":"traffic_review","arguments":"{}"}}]}}]}`)
			return
		}
		if len(task.Facts) != 4 {
			t.Error("missing reviews")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, args := range []string{`{"updates":[{"text":"节点上报正常","evidence":[2]}`, `],"analysis":"检查上游","evidence":[2]}`} {
			name := ""
			if strings.HasPrefix(args, "{") {
				name = "finish"
			}
			data, _ := json.Marshal(args)
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"name\":%q,\"arguments\":%s}}]}}]}\n\n", name, data)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	for prefix, name := range map[string]string{"": "parent", "SPECIALIST_": "specialist"} {
		t.Setenv("STANDER_ASSISTANT_"+prefix+"URL", srv.URL)
		t.Setenv("STANDER_ASSISTANT_"+prefix+"MODEL", name)
	}
	reg := tools.Registry{}
	for _, name := range []string{"nodes", "drops", "traffic_review", "network_review"} {
		kind := "fleet_" + name
		if strings.HasSuffix(name, "review") {
			kind = "review"
		}
		if err := reg.Register(tools.Tool{Name: name, Kind: kind, Run: func(context.Context, int) (string, error) {
			if name == "nodes" {
				return "节点在线", nil
			}
			return "流量下降", nil
		}}); err != nil {
			t.Fatal(err)
		}
	}
	state := checkpoint.State{Task: model.Task{Mode: "fleet", Question: "巡检", Deadline: time.Now().Unix() + 90}}
	all, err := skills.Load("")
	if err != nil {
		t.Fatal(err)
	}
	skill, err := skills.Select(all, "fleet", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	run := ar.Runner{State: &state, Registry: reg, Skill: skill, Hooks: hooks.Hooks{
		Before: func(context.Context) error { return nil },
		Commit: func(e hooks.Event) (int64, error) {
			events = append(events, e.Kind)
			ar.Attach(&state, int64(len(events)), e)
			return int64(len(events)), nil
		}}}
	step, err := run.Run(context.Background())
	if err != nil || step.Action != "finish" || !slices.Contains(events, "brief") || children.Load() != 2 || state.Task.Turns != 4 {
		t.Fatalf("result=%+v err=%v events=%v budget=%d", step, err, events, state.Task.Reserved)
	}
	saved, _ := json.Marshal(state)
	var restored checkpoint.State
	if json.Unmarshal(saved, &restored) != nil {
		t.Fatal("bad checkpoint")
	}
	run.State = &restored
	if _, err := run.Run(context.Background()); err != nil || parent.Load() != 2 {
		t.Fatal("replayed committed decision", err)
	}
}

func TestPolicyCases(t *testing.T) {
	reg := tools.Registry{}
	f := func(context.Context, int) (string, error) { return "", nil }
	if reg.Register(tools.Tool{Name: "internal", Source: "node/RegisterNode", Run: f}) == nil {
		t.Fatal("agent action exposed")
	}
	if reg.Register(tools.Tool{Name: "traffic", Source: "stats/ListRuleStats", Hours: []int{6}, Run: f}) != nil {
		t.Fatal("projection")
	}
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"allowed", `{"Calls":[{"Name":"traffic","Hours":6}]}`, true},
		{"json-updates", `{"Updates":[{"Text":"节点上报正常","Evidence":[1]}],"Action":"finish","Evidence":[1],"Analysis":"截至 2026-12-31T14:00:00+08:00 状态正常"}`, true},
		{"json-updates-with-calls", `{"Updates":[{"Text":"阶段","Evidence":[1]}],"Calls":[{"Name":"traffic","Hours":6}]}`, false},
		{"hidden-id", `{"Calls":[{"Name":"traffic","Hours":6,"RuleID":7}]}`, false},
		{"limit", `{"Calls":[{"Name":"traffic","Hours":777}]}`, false},
		{"write", `{"Action":"resume","Evidence":[1],"Analysis":"恢复"}`, false},
		{"citation", `{"Action":"finish","Evidence":[9],"Analysis":"已确认"}`, false},
		{"injection", `{"Calls":[{"Name":"exec"}]}`, false},
		{"json-extra", `{"Action":"finish","Evidence":[1],"Analysis":"结论","Command":"x"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, tc.body)
			}))
			defer srv.Close()
			m := model.Model{Name: "test", Endpoint: srv.URL}
			_, err := m.Generate(context.Background(), model.Request{Task: model.Task{Mode: "diagnose", Facts: []cb.Evidence{{Seq: 1, Text: "数据"}}}, Tools: reg})
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
		})
	}
	p := planner.Plan{}
	c := tools.Call{Name: "traffic", Hours: 6}
	if _, err := p.Add(reg, []tools.Call{c, c}); err == nil || len(p.Pending) > 0 {
		t.Fatal("partial plan")
	}
}

func TestSkillAndContext(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "custom"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "custom", "SKILL.md"), []byte("---\nname: custom\nscope: rule\nkeywords: [专项检查]\ntools: [rule]\ninitial: [rule]\n---\n仅核查状态"), 0600); err != nil {
		t.Fatal(err)
	}
	all, err := skills.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := skills.Select(all, "rule", "", "需要专项检查")
	if err != nil || s.Name != "custom" {
		t.Fatal(s, err)
	}
	if _, err = skills.Select(all, "fleet", "custom", ""); err == nil {
		t.Fatal("scope leak")
	}
	facts := make([]cb.Evidence, 10)
	for i := range facts {
		facts[i] = cb.Evidence{Seq: int64(i + 1), Text: strings.Repeat("例", 800)}
	}
	view := cb.Compact(facts)
	if view[3].Seq != 4 || len([]rune(view[3].Text)) > 96 || len([]rune(facts[3].Text)) != 800 {
		t.Fatal("bad compression")
	}
}

func TestRouteFallback(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secondary" {
			t.Error("credential crossover")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"Action\":\"finish\",\"Analysis\":\"建议核查\",\"Evidence\":[1]}"}}]}`)
	}))
	defer fallback.Close()
	t.Setenv("STANDER_ASSISTANT_MODEL", "first")
	t.Setenv("STANDER_ASSISTANT_URL", primary.URL)
	t.Setenv("STANDER_ASSISTANT_FALLBACK_MODEL", "other")
	t.Setenv("STANDER_ASSISTANT_FALLBACK_URL", fallback.URL)
	t.Setenv("STANDER_ASSISTANT_FALLBACK_KEY", "secondary")
	attempts := 0
	_, err := model.Generate(context.Background(), model.Request{Task: model.Task{Mode: "diagnose", Facts: []cb.Evidence{{Seq: 1, Text: "证据"}}}}, false, func(string, int) error { attempts++; return nil })
	if err != nil || attempts != 2 {
		t.Fatal(err, attempts)
	}
}

func TestToolCallCompanionContentAndNonStreamBriefs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"正在整理结论","tool_calls":[{"function":{"name":"finish","arguments":"{\"updates\":[{\"text\":\"节点在线\",\"evidence\":[1]}],\"analysis\":\"截至 2026-12-31T14:00:00+08:00 运行正常\",\"evidence\":[1]}"}}]}}]}`)
	}))
	defer srv.Close()
	var briefs []model.Brief
	res, err := (model.Model{Name: "test", Endpoint: srv.URL}).Generate(context.Background(), model.Request{
		Task:  model.Task{Mode: "diagnose", Facts: []cb.Evidence{{Seq: 1, Text: "数据"}}},
		Brief: func(b model.Brief) error { briefs = append(briefs, b); return nil },
	})
	if err != nil || res.Action != "finish" || len(briefs) != 1 || briefs[0].Text != "节点在线" {
		t.Fatalf("res=%+v briefs=%+v err=%v", res, briefs, err)
	}
}
