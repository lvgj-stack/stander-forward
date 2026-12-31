// Package assistant exposes the domain types shared by the console and runtime.
package assistant

import (
	ctxbuild "github.com/Mr-LvGJ/stander/pkg/assistant/context"
	"github.com/Mr-LvGJ/stander/pkg/assistant/model"
	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
)

type Evidence = ctxbuild.Evidence
type Task = model.Task
type Step = model.Step
type Model = model.Model

var ErrModel = model.ErrModel
var ErrBudget = model.ErrBudget

func Safe(s string) bool { return policy.Safe(s) }
