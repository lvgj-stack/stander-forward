package model

import (
	"encoding/json"
	"errors"
	"os"
	"time"
	"unicode/utf8"

	ctxbuild "github.com/Mr-LvGJ/stander/pkg/assistant/context"
	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
)

type Task struct {
	Question, Mode  string
	Facts           []ctxbuild.Evidence
	Turns, Reserved int
	Deadline        int64
	History         []string `json:",omitempty"`
}

type Step struct {
	Action, Analysis string
	Evidence         []int64
}

type Result struct {
	Step
	Updates []Brief
	Calls   []tools.Call
}

type Model struct{ Endpoint, Name, Key string }

type Route struct {
	Label string
	Model Model
}

func Routes(specialist bool) []Route {
	var routes []Route
	for _, label := range []string{"SPECIALIST_", "", "FALLBACK_"} {
		if !specialist && label == "SPECIALIST_" {
			continue
		}
		prefix := "STANDER_ASSISTANT_" + label
		m := Model{Endpoint: os.Getenv(prefix + "URL"), Name: os.Getenv(prefix + "MODEL"), Key: os.Getenv(prefix + "KEY")}
		if m.Name == "" || m.Endpoint == "" {
			continue
		}
		id := map[string]string{"": "主模型", "SPECIALIST_": "专项模型", "FALLBACK_": "备用模型"}[label]
		routes = append(routes, Route{id, m})
	}
	return routes
}

var ErrBudget = errors.New("任务预算已用尽")
var ErrModel = errors.New("模型不可用或返回格式不合规")
var ErrTransport = errors.New("模型服务不可用")

func (t Task) Validate(s Step) error {
	if s.Action != "finish" && s.Action != "hour" && !policy.Proposal(t.Mode, s.Action) {
		return ErrModel
	}
	if !policy.Safe(s.Analysis) || utf8.RuneCountInString(s.Analysis) > 400 || len(s.Evidence) == 0 || len(s.Evidence) > 8 {
		return ErrModel
	}
	for _, id := range s.Evidence {
		ok := false
		for _, f := range t.Facts {
			if f.Seq == id {
				ok = true
				break
			}
		}
		if !ok {
			return ErrModel
		}
	}
	return nil
}

func (t *Task) Reserve(now time.Time, extra ...int) error {
	view := *t
	view.Facts = ctxbuild.Compact(t.Facts)
	b, _ := json.Marshal(view)
	// Reserve the maximum response plus a conservative estimate of mixed
	// Chinese text and JSON. The provider's tokenizer can differ.
	cost := 768 + 128
	inputBytes := len(b) + len(prompt)
	for _, n := range extra {
		inputBytes += max(0, n)
	}
	cost += (inputBytes + 1) / 2
	if t.Turns >= 6 || t.Reserved+cost > 16000 || now.Unix() >= t.Deadline {
		return ErrBudget
	}
	t.Reserved += cost
	t.Turns++
	return nil
}
