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
