// Package subagent runs specialist reviews with isolated observations and no tools.
package subagent

import (
	"context"

	"github.com/Mr-LvGJ/stander/pkg/assistant/model"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
)

func Review(ctx context.Context, name string, parent model.Task, reserve func(string, int) error) (model.Step, error) {
	guide := "分析流量变化、基线和拨号失败，给出复核建议。"
	if name == "network_review" {
		guide = "分析节点在线状态与转发路径，指出无法确认的故障。"
	}
	child := model.Task{Question: guide, Mode: "diagnose", Deadline: parent.Deadline}
	for _, f := range parent.Facts {
		switch f.Kind {
		case "rule":
		case "node", "fleet_nodes":
			if name != "network_review" {
				continue
			}
		case "fleet_drops", "traffic", "connections", "compare":
			if name != "traffic_review" {
				continue
			}
		default:
			continue
		}
		child.Facts = append(child.Facts, f)
	}
	if len(child.Facts) == 0 {
		return model.Step{}, tools.ErrDenied
	}
	result, err := model.Generate(ctx, model.Request{Task: child, Guide: guide, Tools: tools.Registry{}}, true, reserve)
	if err != nil {
		return model.Step{}, err
	}
	if result.Action != "finish" {
		return model.Step{}, tools.ErrDenied
	}
	return result.Step, nil
}
