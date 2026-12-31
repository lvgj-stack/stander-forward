package service

import (
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

func TestHandlersMatchSpec(t *testing.T) {
	if err := rpc.Check(spec.For(spec.OnController), ControllerHandlers()); err != nil {
		t.Error(err)
	}
	if err := rpc.Check(spec.For(spec.OnAgent), AgentHandlers()); err != nil {
		t.Error(err)
	}
}

func TestAssistantToolBoundary(t *testing.T) {
	for _, tool := range [][2]string{{"rule", "ListRules"}, {"stats", "ListNodeStatus"}, {"stats", "ListRuleStats"}, {"rule", "PauseRule"}, {"rule", "ResumeRule"}} {
		a, ok := spec.Lookup(spec.OnController, tool[0], tool[1])
		if !ok || a.From != spec.Web {
			t.Fatalf("assistant tool unavailable: %v", tool)
		}
	}
}
