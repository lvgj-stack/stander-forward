// Package planner validates an entire batch before any tool can run.
package planner

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
)

type Plan struct {
	Pending, Completed []tools.Call
}

func Key(c tools.Call) string {
	if c.Hours == 0 {
		return c.Name
	}
	return fmt.Sprintf("%s(%dh)", c.Name, c.Hours)
}

func canonical(c tools.Call) tools.Call {
	if c.Name == "hour" {
		return tools.Call{Name: "traffic", Hours: 1}
	}
	return c
}

func (p *Plan) Add(r tools.Registry, batch []tools.Call) (string, error) {
	if len(p.Pending) > 0 || len(batch) == 0 || len(batch) > 6 || len(batch)+len(p.Completed) > 12 {
		return "", tools.ErrDenied
	}
	var labels []string
	seen := map[tools.Call]bool{}
	for _, c := range p.Completed {
		seen[canonical(c)] = true
	}
	for _, c := range batch {
		if err := r.Check(c); err != nil {
			return "", err
		}
		if seen[canonical(c)] {
			return "", errors.New("重复工具调用，已停止")
		}
		seen[canonical(c)] = true
		labels = append(labels, Key(c))
	}
	p.Pending = slices.Clone(batch)
	return strings.Join(labels, " → "), nil
}

func (p *Plan) Complete() {
	p.Completed = append(p.Completed, p.Pending[0])
	p.Pending = p.Pending[1:]
}
