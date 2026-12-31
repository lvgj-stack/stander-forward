package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/assistant/hooks"
	amodel "github.com/Mr-LvGJ/stander/pkg/assistant/model"
	ar "github.com/Mr-LvGJ/stander/pkg/assistant/runtime"
	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

func StartAssistant() {
	db := model.GetDb()
	if !db.Migrator().HasTable(&run{}) || !db.Migrator().HasTable(&entity.AssistantEvent{}) {
		if !assistantEnabled() {
			return
		}
		log.Print("assistant: apply scripts/0027_assistant.sql before enabling")
		return
	}
	if err := invalidateProposals(db); err != nil {
		log.Print("assistant: failed to validate pending proposals")
		return
	}
	if !assistantEnabled() {
		return
	}
	go func() {
		tick := time.NewTicker(time.Second)
		cleanup := time.NewTicker(time.Hour)
		slots := make(chan struct{}, 4)
		var inflight sync.Map
		for {
			select {
			case <-tick.C:
				if len(slots) == cap(slots) {
					continue
				}
				var rows []run
				if db.Where("state IN ? OR (state IN ? AND lease_until <= ?) OR (state='waiting' AND expires_at<=?)", []string{"queued", "approved"}, []string{"running", "executing", "verifying"}, time.Now(), time.Now()).Order("updated_at").Limit(cap(slots)-len(slots)).Find(&rows).Error != nil {
					continue
				}
				for _, r := range rows {
					if _, busy := inflight.LoadOrStore(r.ID, struct{}{}); busy {
						continue
					}
					slots <- struct{}{}
					go func(row run) {
						defer func() {
							inflight.Delete(row.ID)
							<-slots
							if rec := recover(); rec != nil {
								log.Printf("assistant: worker interrupted run=%s panic=%v", row.ID, rec)
							}
						}()
						work(&row)
					}(r)
				}
			case <-cleanup.C:
				purgeAssistant(db)
			}
		}
	}()
}

func proposalAllowed(r *run) bool {
	var cp checkpoint
	return assistantEnabled() && canWrite(r.UID) && json.Unmarshal([]byte(r.Checkpoint), &cp) == nil && cp.Policy != "" && cp.Policy == policyVersion()
}

func invalidateProposals(db *gorm.DB) error {
	var rows []run
	return db.Where("state IN ?", []string{"waiting", "approved"}).FindInBatches(&rows, 100, func(_ *gorm.DB, _ int) error {
		for i := range rows {
			r := &rows[i]
			if !proposalAllowed(r) {
				if err := transitionDB(db, r, "expired", "worker", "expired", "权限或策略已变化"); err != nil && err != stale {
					return err
				}
			}
		}
		return nil
	}).Error
}

func heartbeat(ctx context.Context, cancel context.CancelFunc, id, owner string, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(assistantRunLeaseTTL / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			result := model.GetDb().WithContext(ctx).Model(&run{}).Where("id=? AND state='running' AND lease_owner=? AND lease_until>?", id, owner, now).UpdateColumn("lease_until", now.Add(assistantRunLeaseTTL))
			if result.Error != nil || result.RowsAffected != 1 {
				cancel()
				return
			}
		}
	}
}

func retentionDays(key string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(key))
	if err != nil || n < 1 || n > 3650 {
		return fallback
	}
	return n
}

func purgeAssistant(db *gorm.DB) {
	audit := retentionDays("STANDER_ASSISTANT_AUDIT_DAYS", 90)
	questions := min(audit, retentionDays("STANDER_ASSISTANT_QUESTION_DAYS", 7))
	now := time.Now()
	if err := db.Model(&run{}).Where("state NOT IN ? AND updated_at<? AND JSON_EXTRACT(checkpoint,'$.Task') IS NOT NULL", active, now.AddDate(0, 0, -questions)).UpdateColumn("checkpoint", gorm.Expr("IF(rule_id=0,JSON_OBJECT('Digest',JSON_UNQUOTE(JSON_EXTRACT(checkpoint,'$.Digest'))),JSON_OBJECT())")).Error; err != nil {
		log.Printf("assistant: purge questions failed: %v", err)
	}
	if err := db.Exec("DELETE e,r FROM assistant_run r LEFT JOIN assistant_event e ON e.run_id=r.id WHERE r.state NOT IN ? AND r.updated_at<?", active, now.AddDate(0, 0, -audit)).Error; err != nil {
		log.Printf("assistant: purge audit failed: %v", err)
	}
}

func work(r *run) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := app.NewContext(0)
	c.Set(common.HeaderUserKey, int32(r.UID))
	c.Set(common.HeaderRoleKey, r.RoleCode)
	var cp checkpoint
	if json.Unmarshal([]byte(r.Checkpoint), &cp) != nil || r.RuleID == 0 && (cp.Task.Mode != "fleet" || r.State == "approved" || r.State == "executing" || r.State == "verifying") {
		transition(r, "uncertain", "worker", "uncertain", "检查点异常，请人工核查")
		return
	}
	switch r.State {
	case "waiting":
		if !proposalAllowed(r) || r.ExpiresAt != nil && !time.Now().Before(*r.ExpiresAt) {
			transition(r, "expired", "worker", "expired", "提案已过期")
		}
	case "executing", "verifying":
		// The remote side may have accepted the call even if the response was lost.
		verifyChange(ctx, c, r, nil, false)
	case "approved":
		executeChange(ctx, c, r, cp)
	case "queued", "running":
		worker := uuid.NewString()
		now := time.Now()
		if r.State == "queued" {
			cp.Task.Deadline = now.Unix() + 90
		} else {
			if r.LeaseUntil == nil || r.LeaseUntil.After(now) {
				return
			}
			// Charge active time through the last renewal, excluding downtime.
			remaining := cp.Task.Deadline - r.LeaseUntil.Add(-assistantRunLeaseTTL).Unix()
			cp.Task.Deadline = now.Unix() + min(90, remaining)
		}
		r.Checkpoint = encode(cp)
		r.LeaseOwner = &worker
		if transition(r, "running", "worker", "running", "开始核对规则与上报数据") != nil {
			return
		}
		done := make(chan struct{})
		go heartbeat(ctx, cancel, r.ID, worker, done)
		defer func() { cancel(); <-done }()
		diagnose(ctx, c, r, &cp)
	}
}

func snapshot(rule *entity.Rule) string {
	return digest([]any{agentAddRuleOf(rule), rule.UserID, rule.Paused, rule.Node.ManagerIP, rule.Node.Port, rule.Node.Key, rule.UpdatedAt})
}

func nodeEvidence(ctx context.Context, c *app.RequestContext, id int64) string {
	ids, err := visibleNodeIDs(ctx, callerOf(c))
	if err != nil || !slices.Contains(ids, id) {
		return "入口节点状态不可用"
	}
	status, err := queryNodeStatus(ctx, []int64{id})
	if err != nil || status[id].LastFullAt == nil {
		return "入口节点无完整上报，在线状态未知"
	}
	n := status[id]
	return fmt.Sprintf("入口节点 %s，最近完整上报距今 %d 秒", nodeStatusOf(n.LastFullAt, time.Now()), max(0, int(time.Since(*n.LastFullAt).Seconds())))
}

func trafficEvidence(ctx context.Context, id int64, hours int) string {
	end := hourOf(time.Now()).Add(time.Hour)
	rows, err := queryRuleSums(ctx, []int64{id}, end.Add(-time.Duration(hours)*time.Hour), end)
	label := fmt.Sprintf("最近 %d 个小时桶（含本小时）", hours)
	if err != nil {
		return label + "统计不可用"
	}
	v, ok := rows[id]
	if !ok {
		return label + "无流量样本"
	}
	return fmt.Sprintf("%s原始流量 %d 字节，连接 %d 次，拨号失败 %d 次", label, v.Raw, v.Conns, v.DialFails)
}

func stopRun(r *run, text string) { transition(r, "failed", "worker", "failed", text) }

func diagnose(ctx context.Context, c *app.RequestContext, r *run, cp *checkpoint) {
	if time.Now().Unix() >= cp.Task.Deadline {
		stopRun(r, amodel.ErrBudget.Error())
		return
	}
	ctx, cancel := context.WithDeadline(ctx, time.Unix(cp.Task.Deadline, 0))
	defer cancel()
	rule, err := authorized(ctx, c, r.RuleID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			stopRun(r, amodel.ErrBudget.Error())
			return
		}
		stopRun(r, "权限或策略已变化")
		return
	}
	if cp.Policy == "" || cp.Policy != policyVersion() {
		stopRun(r, "权限或策略已变化")
		return
	}
	var scope fleetScope
	if r.RuleID == 0 {
		scope, err = visibleFleet(ctx, c)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				stopRun(r, amodel.ErrBudget.Error())
				return
			}
			stopRun(r, "巡检范围已变化")
			return
		}
		if digest(scope) != cp.Digest {
			stopRun(r, "巡检范围已变化")
			return
		}
	} else if cp.Digest == "" {
		cp.Digest = snapshot(rule)
	}
	skill, err := selectedSkill(cp.Task.Mode, cp.Skill, cp.Task.Question)
	if err != nil {
		stopRun(r, "技能不可用")
		return
	}
	if len(cp.Plan.Pending) == 0 && len(cp.Plan.Completed) == 0 {
		cp.Task.History, err = recall(ctx, r)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				stopRun(r, amodel.ErrBudget.Error())
				return
			}
			stopRun(r, "读取历史失败")
			return
		}
	}
	before := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, err := authorized(ctx, c, r.RuleID)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return ctx.Err()
			}
			return unavailable
		}
		if cp.Policy != policyVersion() {
			return unavailable
		}
		if current != nil {
			if snapshot(current) != cp.Digest {
				return stale
			}
		} else {
			now, err := visibleFleet(ctx, c)
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
					return ctx.Err()
				}
				return stale
			}
			if digest(now) != cp.Digest {
				return stale
			}
		}
		var count int64
		if model.GetDb().WithContext(ctx).Model(&run{}).Where("id=? AND version=? AND state='running'", r.ID, r.Version).Count(&count).Error != nil || count != 1 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return stale
		}
		return nil
	}
	if err := before(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			stopRun(r, amodel.ErrBudget.Error())
			return
		}
		stopRun(r, "任务或配置已变化")
		return
	}
	registry, release, err := assistantTools(ctx, c, rule, scope, skill, hourOf(r.CreatedAt))
	if err != nil {
		stopRun(r, "技能工具不可用，请检查部署配置")
		return
	}
	defer release()
	runner := ar.Runner{State: cp, Registry: registry, Skill: skill, Hooks: hooks.Hooks{
		Before: before,
		Commit: func(e hooks.Event) (int64, error) {
			ar.Attach(cp, r.Version+1, e)
			r.Checkpoint = encode(cp)
			actor := "worker"
			if e.Kind == "analysis" || e.Kind == "review" {
				actor = "model"
			}
			err := transition(r, "running", actor, e.Kind, e.Text, e.Refs...)
			return r.Version, err
		},
	}}
	step, err := runner.Run(ctx)
	if err != nil {
		stopRun(r, ar.Failure(err))
		return
	}
	if step.Action == "finish" {
		transition(r, "done", "worker", "done", "诊断完成，未执行变更")
		return
	}
	if rule == nil || !canWrite(r.UID) {
		stopRun(r, "变更功能已关闭")
		return
	}
	if rule.Paused == (step.Action == "pause") {
		transition(r, "done", "worker", "done", "已处于目标状态，无需变更")
		return
	}
	until := time.Now().Add(5 * time.Minute).Truncate(time.Second)
	p := resp.ChangeProposal{ProposalID: uuid.NewString(), RuleID: r.RuleID, Action: step.Action, OwnerID: deref(rule.UserID), Port: *rule.ListenPort, Before: "运行中", After: "已暂停", Impact: "将关闭监听端口，现有连接可能中断", ExpiresUnix: until.Unix()}
	if rule.Paused {
		p.Before, p.After = p.After, p.Before
		p.Impact = "将重新开放监听端口，可能产生计费流量"
	}
	raw := encode(p)
	r.Proposal = &raw
	r.ExpiresAt = &until
	transition(r, "waiting", "worker", "waiting", fmt.Sprintf("等待确认 · %s → %s · 端口 %d", p.Before, p.After, p.Port))
}

func executeChange(ctx context.Context, c *app.RequestContext, r *run, cp checkpoint) {
	lock, err := lockRules(ctx, r.RuleID)
	if err != nil {
		stopRun(r, "规则忙，请重新诊断")
		return
	}
	defer lock.release()
	rule, err := authorized(ctx, c, r.RuleID)
	var p resp.ChangeProposal
	if err != nil || (rule.Node.Key != nil && rule.Node.Port == nil) ||
		snapshot(rule) != cp.Digest || !canWrite(r.UID) || cp.Policy != policyVersion() ||
		r.Proposal == nil || json.Unmarshal([]byte(*r.Proposal), &p) != nil ||
		p.RuleID != r.RuleID || p.Action != cp.Task.Mode || (p.Action != "pause" && p.Action != "resume") ||
		p.ExpiresUnix <= time.Now().Unix() {
		transition(r, "expired", "worker", "expired", "提案失效，规则、权限、策略或有效期已变化")
		return
	}
	op := uuid.NewString()
	until := time.Now().Add(100 * time.Second)
	r.OperationID = &op
	r.LeaseUntil = &until
	if transition(r, "executing", "worker", "executing", "开始执行 "+p.Action+" · "+op) != nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, ruleMutationTimeout)
	defer cancel()
	if p.Action == "pause" {
		_, err = lock.pauseRuleLocked(callCtx, c, &req.PauseRuleReq{ID: r.RuleID})
	} else {
		_, err = lock.resumeRuleLocked(callCtx, c, &req.ResumeRuleReq{ID: r.RuleID})
	}
	text := "控制面调用成功，正在复核"
	if err != nil {
		text = "调用未确认，请核查节点与端口占用"
	}
	if transition(r, "verifying", "worker", "verifying", text) != nil {
		return
	}
	verifyChange(ctx, c, r, lock, err == nil)
}

func verifyChange(ctx context.Context, c *app.RequestContext, r *run, lock *ruleLock, ack bool) {
	rule, err := authorized(ctx, c, r.RuleID)
	if err != nil {
		transition(r, "uncertain", "worker", "uncertain", "无法读回，请人工核查")
		return
	}
	text := "控制面显示运行中，端到端连通性待验证"
	if rule.Paused {
		text = "已记录暂停，节点监听状态未独立验证"
	}
	state := "done"
	var p resp.ChangeProposal
	if !ack || lock == nil || lock.check(ctx, r.RuleID) != nil || r.Proposal == nil || json.Unmarshal([]byte(*r.Proposal), &p) != nil || rule.Paused != (p.Action == "pause") {
		state = "uncertain"
		text += "。执行结果未知，请人工检查监听端口，系统不会重发"
	}
	text += " · " + nodeEvidence(ctx, c, *rule.NodeID)
	if state == "done" {
		if transitionDB(lock.session(ctx), r, state, "worker", state, text) == nil {
			return
		}
		state = "uncertain"
		text = "无法确认锁连接和最终提交，请人工核查，系统不会重发"
	}
	transition(r, state, "worker", state, text)
}
