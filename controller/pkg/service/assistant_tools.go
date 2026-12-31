package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/assistant/mcp"
	"github.com/Mr-LvGJ/stander/pkg/assistant/memory"
	"github.com/Mr-LvGJ/stander/pkg/assistant/skills"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
	"github.com/cloudwego/hertz/pkg/app"
)

type fleetScope struct{ Rules, Nodes []int64 }

func visibleFleet(ctx context.Context, c *app.RequestContext) (fleetScope, error) {
	var scope fleetScope
	who := callerOf(c)
	q := model.GetDb().WithContext(ctx).Model(&entity.Rule{})
	if !who.superAdmin() {
		q = q.Where("user_id=?", who.UserID)
	}
	if err := q.Order("id").Pluck("id", &scope.Rules).Error; err != nil {
		return scope, err
	}
	ids, err := visibleNodeIDs(ctx, who)
	slices.Sort(ids)
	scope.Nodes = ids
	return scope, err
}

func fleetNodes(ctx context.Context, ids []int64) (string, error) {
	var offline, unknown []int64
	now := time.Now()
	for batch := range slices.Chunk(ids, 500) {
		rows, err := queryNodeStatus(ctx, batch)
		if err != nil {
			return "", err
		}
		for _, id := range batch {
			switch nodeStatusOf(rows[id].LastFullAt, now) {
			case "offline":
				offline = append(offline, id)
			case "unknown":
				unknown = append(unknown, id)
			}
		}
	}
	return fmt.Sprintf("可见节点 %d 个，在线 %d 个，离线 %d 个 %v，无完整上报 %d 个 %v", len(ids), len(ids)-len(offline)-len(unknown), len(offline), offline, len(unknown), unknown), nil
}

func compareTraffic(ctx context.Context, ids []int64, end time.Time, onlyDrops bool) (string, error) {
	var drops []string
	var missing, baseline int
	mid := end.Add(-24 * time.Hour)
	for batch := range slices.Chunk(ids, 500) {
		prev, err := queryRuleSums(ctx, batch, mid.Add(-24*time.Hour), mid)
		if err != nil {
			return "", err
		}
		curr, err := queryRuleSums(ctx, batch, mid, end)
		if err != nil {
			return "", err
		}
		for _, id := range batch {
			before, ok := prev[id]
			after, ok2 := curr[id]
			if !ok || !ok2 {
				missing++
				continue
			}
			if before.Raw <= 0 {
				baseline++
				continue
			}
			if !onlyDrops || after.Raw < before.Raw-after.Raw {
				drops = append(drops, fmt.Sprintf("#%d %d → %d 字节（%+.1f%%），拨号失败 %d → %d", id, before.Raw, after.Raw, 100*(float64(after.Raw)/float64(before.Raw)-1), before.DialFails, after.DialFails))
			}
		}
	}
	title := fmt.Sprintf("截至 %s 的连续两个完整 24 小时窗口，流量按有上报的小时汇总。规则 %d 条，缺少窗口样本 %d 条，零基线 %d 条", end.Format(time.RFC3339), len(ids), missing, baseline)
	if onlyDrops {
		title += fmt.Sprintf("，下降超过 50%% 共 %d 条", len(drops))
	}
	return title + "。" + strings.Join(drops, "；"), nil
}

func recall(ctx context.Context, r *run) ([]string, error) {
	if r.RuleID == 0 || os.Getenv("STANDER_ASSISTANT_MEMORY") == "0" {
		return nil, nil
	}
	// Only local server facts, never prior prompts, model text or external content.
	var events []entity.AssistantEvent
	err := model.GetDb().WithContext(ctx).Table("assistant_event AS e").Select("e.*").Joins("JOIN assistant_run AS a ON a.id=e.run_id").
		Where("a.uid=? AND BINARY a.role_code=? AND a.rule_id=? AND a.state='done' AND e.kind IN ? AND e.created_at>?", r.UID, r.RoleCode, r.RuleID, []string{"rule", "traffic"}, time.Now().AddDate(0, 0, -7)).
		Order("e.created_at DESC,e.seq DESC").Limit(8).Find(&events).Error
	if err != nil {
		return nil, err
	}
	var rows []memory.Observation
	for _, e := range events {
		var event resp.RunEvent
		if json.Unmarshal([]byte(e.Payload), &event) == nil {
			rows = append(rows, memory.Observation{Kind: e.Kind, Text: event.Text, CreatedAt: e.CreatedAt})
		}
	}
	return memory.Summarize(rows), nil
}

func assistantTools(ctx context.Context, c *app.RequestContext, rule *entity.Rule, scope fleetScope, skill skills.Skill, end time.Time) (tools.Registry, func(), error) {
	registry := tools.Registry{}
	list := []tools.Tool{
		{Name: "network_review", Kind: "review", Description: "委派节点专项 Agent 复核", Run: reviewOnly},
		{Name: "traffic_review", Kind: "review", Description: "委派流量专项 Agent 复核", Run: reviewOnly},
	}
	if rule == nil {
		list = append(list,
			tools.Tool{Name: "nodes", Kind: "fleet_nodes", Source: "stats/ListNodeStatus", Description: "巡检全部可见节点", Run: func(ctx context.Context, _ int) (string, error) { return fleetNodes(ctx, scope.Nodes) }},
			tools.Tool{Name: "drops", Kind: "fleet_drops", Source: "stats/ListRuleStats", Description: "对比全部可见规则的流量下降", Run: func(ctx context.Context, _ int) (string, error) { return compareTraffic(ctx, scope.Rules, end, true) }})
	} else {
		list = append(list,
			tools.Tool{Name: "rule", Kind: "rule", Source: "rule/ListRules", Description: "规则状态与路径", Run: func(context.Context, int) (string, error) {
				route := "直连"
				if deref(rule.ChainID) > 0 {
					route = "隧道"
				}
				state := "控制面记录为运行中"
				if rule.Paused {
					state = "控制面已暂停，重新注册时不会下发"
				}
				return state + " · " + route, nil
			}},
			tools.Tool{Name: "node", Kind: "node", Source: "stats/ListNodeStatus", Description: "入口节点完整上报", Run: func(ctx context.Context, _ int) (string, error) { return nodeEvidence(ctx, c, *rule.NodeID), nil }},
			tools.Tool{Name: "traffic", Kind: "traffic", Source: "stats/ListRuleStats", Description: "流量和连接，含本小时", Hours: []int{1, 6, 12, 24, 48, 168}, Run: func(ctx context.Context, h int) (string, error) { return trafficEvidence(ctx, rule.ID, h), nil }},
			tools.Tool{Name: "hour", Kind: "traffic", Source: "stats/ListRuleStats", Description: "本小时流量", Run: func(ctx context.Context, _ int) (string, error) { return trafficEvidence(ctx, rule.ID, 1), nil }},
			tools.Tool{Name: "compare", Kind: "compare", Source: "stats/ListRuleStats", Description: "比较两个完整 24 小时窗口", Run: func(ctx context.Context, _ int) (string, error) {
				return compareTraffic(ctx, []int64{rule.ID}, end, false)
			}},
			tools.Tool{Name: "connections", Kind: "connections", Source: "stats/ListRuleStats", Description: "最新连接数与速率", Run: func(ctx context.Context, _ int) (string, error) {
				rows, err := queryRuleStatus(ctx, []int64{rule.ID})
				if err != nil {
					return "", err
				}
				s, ok := rows[rule.ID]
				if !ok {
					return "无实时连接样本", nil
				}
				return fmt.Sprintf("连接 %d，UDP 会话 %d，上下行速率 %d/%d B/s，采样于 %s", s.ActiveConns, s.UDPSessions, s.UpRate, s.DownRate, s.UpdatedAt.Format(time.RFC3339)), nil
			}})
	}
	for _, t := range list {
		if err := registry.Register(t); err != nil {
			return nil, nil, err
		}
	}
	closeTools := func() {}
	for _, name := range skill.Tools {
		if strings.HasPrefix(name, "mcp_") {
			closeFn, err := mcp.Discover(ctx, os.Getenv("STANDER_ASSISTANT_MCP_URL"), os.Getenv("STANDER_ASSISTANT_MCP_KEY"), os.Getenv("STANDER_ASSISTANT_MCP_TOOLS"), registry)
			if err != nil {
				return nil, nil, tools.ErrDenied
			}
			closeTools = closeFn
			break
		}
	}
	for _, n := range skill.Tools {
		if _, ok := registry[n]; !ok {
			closeTools()
			return nil, nil, tools.ErrDenied
		}
	}
	return registry, closeTools, nil
}

// Reviews are dispatched only via the runner's isolated specialist path.
func reviewOnly(context.Context, int) (string, error) { return "", tools.ErrDenied }
