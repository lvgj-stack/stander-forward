package planner

import (
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	"testing"
)

func TestHourAlias(t *testing.T) {
	r := tools.Registry{"hour": {}, "traffic": {Hours: []int{1, 24}}}
	a, b := tools.Call{Name: "hour"}, tools.Call{Name: "traffic", Hours: 1}
	for range 2 {
		var p Plan
		if _, err := p.Add(r, []tools.Call{a, b}); err == nil {
			t.Fatal("same batch")
		}
		if _, err := p.Add(r, []tools.Call{a}); err != nil {
			t.Fatal(err)
		}
		p.Complete()
		if _, err := p.Add(r, []tools.Call{b}); err == nil {
			t.Fatal("later batch")
		}
		if _, err := p.Add(r, []tools.Call{{Name: "traffic", Hours: 24}}); err != nil {
			t.Fatal(err)
		}
		a, b = b, a
	}
}
