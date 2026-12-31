// Package runtime runs resumable read plans. It has no write capability.
// A validated proposal is returned to the host's human approval state machine.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/assistant/checkpoint"
	ctxbuild "github.com/Mr-LvGJ/stander/pkg/assistant/context"
	"github.com/Mr-LvGJ/stander/pkg/assistant/hooks"
	"github.com/Mr-LvGJ/stander/pkg/assistant/model"
	"github.com/Mr-LvGJ/stander/pkg/assistant/planner"
	"github.com/Mr-LvGJ/stander/pkg/assistant/skills"
	"github.com/Mr-LvGJ/stander/pkg/assistant/subagent"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tracing"
)

type Runner struct {
	State    *checkpoint.State
	Registry tools.Registry
	Skill    skills.Skill
	Hooks    hooks.Hooks
	mu       sync.Mutex
}

func (r *Runner) reserve(route string, size int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := &r.State.Task
	if err := t.Reserve(time.Now(), size); err != nil {
		return err
	}
	return r.Hooks.Emit("model", fmt.Sprintf("%s · 第 %d 次调用", route, t.Turns))
}

func (r *Runner) plan(batch []tools.Call) error {
	label, err := r.State.Plan.Add(r.Registry, batch)
	if err != nil {
		return err
	}
	return r.Hooks.Emit("plan", r.Skill.Name+" · "+label)
}

func (r *Runner) observe(kind, text string, refs ...int64) error {
	s := r.State
	s.Plan.Complete()
	// The host binds the event sequence under its version fence before committing.
	return r.Hooks.Emit(kind, text, refs...)
}

func (r *Runner) reviews(ctx context.Context, n int) error {
	// Child agents see the same immutable snapshot. Only their budget reservations
	// touch the parent, serialized under mu. Commit results in planned order.
	batch := slices.Clone(r.State.Plan.Pending[:n])
	task := r.State.Task
	results := make([]model.Step, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i, c := range batch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = subagent.Review(ctx, c.Name, task, r.reserve)
		}()
	}
	wg.Wait()
	if err := r.Hooks.Before(ctx); err != nil {
		return err
	}
	for i, res := range results {
		if errs[i] != nil {
			return errs[i]
		}
		if err := r.observe("review", batch[i].Name+" 专项推断："+res.Analysis, res.Evidence...); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) runNext(ctx context.Context) error {
	p := r.State.Plan.Pending
	c := p[0]
	if r.Registry.Check(c) != nil {
		return tools.ErrDenied
	}
	n := 0
	for _, call := range p {
		if r.Registry[call.Name].Kind != "review" {
			break
		}
		n++
	}
	if n > 0 {
		return r.reviews(ctx, n)
	}
	tool := r.Registry[c.Name]
	start := time.Now()
	text, err := tool.Run(ctx, c.Hours)
	tracing.End(planner.Key(c), start, r.State.Task.Reserved, err)
	if err != nil {
		return err
	}
	if err = r.Hooks.Before(ctx); err != nil {
		return err
	}
	return r.observe(tool.Kind, text)
}

func (r *Runner) Run(ctx context.Context) (model.Step, error) {
	var zero model.Step
	s := r.State
	t := &s.Task
	ctx, cancel := context.WithDeadline(ctx, time.Unix(t.Deadline, 0))
	defer cancel()
	if err := r.Hooks.Before(ctx); err != nil {
		return zero, err
	}
	if s.Final != nil {
		return *s.Final, t.Validate(*s.Final)
	}
	for name := range r.Registry {
		if !slices.Contains(r.Skill.Tools, name) {
			delete(r.Registry, name)
		}
	}
	if len(s.Plan.Completed) == 0 && len(s.Plan.Pending) == 0 {
		var initial []tools.Call
		for _, name := range r.Skill.Initial {
			c := tools.Call{Name: name}
			if name == "traffic" {
				c.Hours = 24
			}
			initial = append(initial, c)
		}
		if err := r.plan(initial); err != nil {
			return zero, err
		}
	}
	for {
		if ctx.Err() != nil {
			return zero, model.ErrBudget
		}
		if err := r.Hooks.Before(ctx); err != nil {
			return zero, err
		}
		if len(s.Plan.Pending) > 0 {
			if err := r.runNext(ctx); err != nil {
				return zero, err
			}
			continue
		}
		var done []string
		for _, c := range s.Plan.Completed {
			done = append(done, planner.Key(c))
		}
		request := model.Request{Task: *t, Tools: r.Registry, Guide: r.Skill.Guide + "\n已执行：" + strings.Join(done, ","),
			Brief: func(b model.Brief) error {
				if err := r.Hooks.Before(ctx); err != nil {
					return err
				}
				return r.Hooks.Emit("brief", b.Text, b.Evidence...)
			},
			Progress: func(size int) error {
				return r.Hooks.Emit("progress", fmt.Sprintf("正在接收模型输出 · %d 字节", size))
			}}
		started := time.Now()
		out, err := model.Generate(ctx, request, false, r.reserve)
		tracing.End("reason", started, t.Reserved, err)
		if err != nil {
			return zero, err
		}
		if err = r.Hooks.Before(ctx); err != nil {
			return zero, err
		}
		if len(out.Calls) > 0 {
			if err = r.plan(out.Calls); err != nil {
				return zero, err
			}
			continue
		}
		s.Final = &out.Step
		if err = r.Hooks.Emit("analysis", out.Analysis, out.Evidence...); err != nil {
			return zero, err
		}
		return out.Step, nil
	}
}

func Failure(err error) string {
	switch {
	case errors.Is(err, model.ErrBudget), errors.Is(err, context.DeadlineExceeded):
		return model.ErrBudget.Error()
	case errors.Is(err, model.ErrModel), errors.Is(err, model.ErrTransport):
		return model.ErrModel.Error() + "，仅展示已采集的事实"
	case errors.Is(err, tools.ErrDenied):
		return tools.ErrDenied.Error()
	default:
		return "权限、配置或执行计划已失效，请重新诊断"
	}
}

// Attach stores bounded model context. Complete evidence is retained in the event.
func Attach(s *checkpoint.State, seq int64, e hooks.Event) {
	switch e.Kind {
	case "rule", "node", "traffic", "review", "external", "fleet_nodes", "fleet_drops", "connections", "compare":
		s.Task.Facts = append(s.Task.Facts, ctxbuild.Evidence{Kind: e.Kind, Seq: seq, Text: ctxbuild.Clip(e.Text, 800)})
	}
}
