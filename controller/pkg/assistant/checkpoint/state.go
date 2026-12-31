package checkpoint

import (
	"github.com/Mr-LvGJ/stander/pkg/assistant/model"
	"github.com/Mr-LvGJ/stander/pkg/assistant/planner"
)

// State is persisted atomically with each event. No auth material belongs here.
type State struct {
	Task           model.Task
	Digest, Policy string
	Skill          string
	Plan           planner.Plan
	Final          *model.Step
}
