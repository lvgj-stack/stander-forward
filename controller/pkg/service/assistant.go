package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Mr-LvGJ/stander/pkg/assistant"
	cpstore "github.com/Mr-LvGJ/stander/pkg/assistant/checkpoint"
	"github.com/Mr-LvGJ/stander/pkg/assistant/skills"
	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

type run = entity.AssistantRun
type checkpoint = cpstore.State

var stale = errors.New("任务状态已变化，请刷新")
var unavailable = errors.New("任务或规则不可用")
var active = []string{"queued", "running", "waiting", "approved", "executing", "verifying"}

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }

func digest(v any) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(encode(v)))) }

func assistantEnabled() bool { return os.Getenv("STANDER_ASSISTANT") == "1" }

func canWrite(uid int64) bool {
	return assistant.Access(uid) == "propose"
}

func policyVersion() string {
	all, err := skills.Load(os.Getenv("STANDER_ASSISTANT_SKILLS"))
	if err != nil {
		return ""
	}
	config := []string{"v2", digest(all)}
	for _, k := range []string{"WRITERS", "MODEL", "URL", "FALLBACK_MODEL", "FALLBACK_URL", "SPECIALIST_MODEL", "SPECIALIST_URL", "MCP_URL", "MCP_TOOLS", "FORMAT", "MEMORY"} {
		config = append(config, os.Getenv("STANDER_ASSISTANT_"+k))
	}
	return digest(config)
}

func selectedSkill(mode, name, question string) (skills.Skill, error) {
	all, err := skills.Load(os.Getenv("STANDER_ASSISTANT_SKILLS"))
	if err != nil {
		return skills.Skill{}, err
	}
	scope := "rule"
	if mode == "fleet" {
		scope = "fleet"
	}
	return skills.Select(all, scope, name, question)
}

func consoleOnly(c *app.RequestContext) error {
	if !c.GetBool("assistant.console") {
		return permissionDenyError
	}
	if !assistantEnabled() {
		return errors.New("运维助手未启用")
	}
	return nil
}

func authorized(ctx context.Context, c *app.RequestContext, id int64) (*entity.Rule, error) {
	who := callerOf(c)
	var count int64
	err := model.GetDb().WithContext(ctx).Raw(`SELECT count(*) FROM user u JOIN user_roles_role m ON m.userId=u.id JOIN role r ON r.id=m.roleId WHERE u.id=? AND u.enable=1 AND r.enable=1 AND BINARY r.code=?`, who.UserID, who.Role).Scan(&count).Error
	if err != nil || count == 0 {
		return nil, unavailable
	}
	if id == 0 {
		return nil, nil
	}
	rule, err := ownRule(ctx, c, id)
	if err != nil || rule.NodeID == nil || rule.ListenPort == nil || rule.RemoteAddr == nil {
		return nil, unavailable
	}
	return rule, nil
}

func loadRun(ctx context.Context, c *app.RequestContext, id string) (*run, error) {
	if err := consoleOnly(c); err != nil {
		return nil, err
	}
	who := callerOf(c)
	var r run
	if uuid.Validate(id) != nil || model.GetDb().WithContext(ctx).Where("id=? AND uid=? AND BINARY role_code=?", id, who.UserID, who.Role).Take(&r).Error != nil {
		return nil, unavailable
	}
	if _, err := authorized(ctx, c, r.RuleID); err != nil {
		return nil, err
	}
	if r.RuleID == 0 {
		var cp checkpoint
		if json.Unmarshal([]byte(r.Checkpoint), &cp) != nil {
			return nil, unavailable
		}
		scope, err := visibleFleet(ctx, c)
		if err != nil || cp.Digest != digest(scope) {
			return nil, unavailable
		}
	}
	return &r, nil
}

func record(db *gorm.DB, r *run, actor, kind, text string, refs []int64) error {
	event := resp.RunEvent{Seq: r.Version, AtUnix: time.Now().Unix(), Kind: kind, Text: text, Evidence: refs}
	return db.Create(&entity.AssistantEvent{RunID: r.ID, Seq: r.Version, Kind: kind, Actor: actor, Payload: encode(event)}).Error
}

// One transaction per transition. A lost lease, cancellation or competing
// decision invalidates the old version before any side effect can start.
func transition(r *run, state, actor, kind, text string, refs ...int64) error {
	return transitionDB(model.GetDb(), r, state, actor, kind, text, refs...)
}

const assistantRunLeaseTTL = 15 * time.Second

func transitionDB(db *gorm.DB, r *run, state, actor, kind, text string, refs ...int64) error {
	next := *r
	next.State = state
	next.Version++
	if state != "running" && state != "executing" && state != "verifying" {
		next.LeaseOwner = nil
		next.LeaseUntil = nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&run{}).Where("id=? AND version=?", r.ID, r.Version)
		now := time.Now()
		if state == "running" {
			until := now.Add(assistantRunLeaseTTL)
			next.LeaseUntil = &until
		}
		if r.State == "running" && state != "cancelled" {
			if kind == "running" {
				// A heartbeat may have renewed the lease since the worker scan.
				q = q.Where("lease_until <= ?", now)
			} else {
				q = q.Where("lease_owner=? AND lease_until>?", r.LeaseOwner, now)
			}
		}
		res := q.Select("*").Updates(&next)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return stale
		}
		return record(tx, &next, actor, kind, text, refs)
	})
	if err == nil {
		*r = next
		log.Printf("assistant event=%s state=%s", kind, state)
	}
	return err
}

func listAssistantSkills(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.AssistantSkillsResp, error) {
	if err := consoleOnly(c); err != nil {
		return nil, err
	}
	if _, err := authorized(ctx, c, 0); err != nil {
		return nil, err
	}
	all, err := skills.Load(os.Getenv("STANDER_ASSISTANT_SKILLS"))
	if err != nil {
		return nil, err
	}
	out := &resp.AssistantSkillsResp{}
	for _, s := range all {
		if s.Scope == "rule" {
			out.Rules = append(out.Rules, s.Name)
		} else {
			out.Fleet = append(out.Fleet, s.Name)
		}
	}
	return out, nil
}

func startRun(ctx context.Context, c *app.RequestContext, q *req.StartRunReq) (*resp.RunResp, error) {
	if err := consoleOnly(c); err != nil {
		return nil, err
	}
	if uuid.Validate(q.RequestID) != nil || len(q.RequestID) != 36 || q.RuleID < 0 || (q.RuleID == 0) != (q.Mode == "fleet") || !assistant.Safe(q.Question) {
		return nil, errors.New("请填写有效问题，移除地址、凭据等敏感信息")
	}
	who := callerOf(c)
	if q.Mode != "diagnose" && q.Mode != "fleet" && ((q.Mode != "pause" && q.Mode != "resume") || !canWrite(int64(who.UserID))) {
		return nil, errors.New("当前账号仅可诊断")
	}
	if _, err := authorized(ctx, c, q.RuleID); err != nil {
		return nil, err
	}
	skill, err := selectedSkill(q.Mode, q.Skill, q.Question)
	if err != nil {
		return nil, err
	}
	cp := checkpoint{Skill: skill.Name, Policy: policyVersion(), Task: assistant.Task{Question: q.Question, Mode: q.Mode}}
	if cp.Policy == "" {
		return nil, skills.ErrSkill
	}
	if q.Mode == "fleet" {
		scope, err := visibleFleet(ctx, c)
		if err != nil {
			return nil, unavailable
		}
		cp.Digest = digest(scope)
	}
	r := run{ID: uuid.NewString(), RequestID: q.RequestID, UID: int64(who.UserID), RoleCode: who.Role, RuleID: q.RuleID, RequestDigest: digest(q), State: "queued", Version: 1, Checkpoint: encode(cp)}
	err = model.GetDb().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var uid int32
		if err := tx.Table("user").Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", who.UserID).Take(&uid).Error; err != nil {
			return unavailable
		}
		var prev []run
		if tx.Where("uid=? AND request_id=?", uid, q.RequestID).Find(&prev).Error != nil {
			return unavailable
		}
		if len(prev) > 0 {
			if prev[0].RequestDigest != r.RequestDigest || prev[0].RoleCode != who.Role {
				return stale
			}
			r = prev[0]
			return nil
		}
		var count int64
		if tx.Model(&run{}).Where("uid=? AND state IN ?", uid, active).Count(&count).Error != nil || count >= 2 {
			return errors.New("任务已达并发上限或服务不可用")
		}
		if tx.Create(&r).Error != nil {
			return unavailable
		}
		mode := map[string]string{"fleet": "全局巡检", "diagnose": "仅诊断", "pause": "申请暂停", "resume": "申请恢复"}
		return record(tx, &r, fmt.Sprint(uid), "queued", "已提交规则诊断 · "+mode[q.Mode], nil)
	})
	if err != nil {
		return nil, err
	}
	return getRun(ctx, c, &req.GetRunReq{RunID: r.ID})
}

func getRun(ctx context.Context, c *app.RequestContext, q *req.GetRunReq) (*resp.RunResp, error) {
	r, err := loadRun(ctx, c, q.RunID)
	if err != nil {
		return nil, err
	}
	out := &resp.RunResp{RunID: r.ID, RuleID: r.RuleID, State: r.State, Version: r.Version, Events: []resp.RunEvent{}}
	if r.State == "waiting" && r.Proposal != nil {
		if json.Unmarshal([]byte(*r.Proposal), &out.Proposal) != nil {
			return nil, unavailable
		}
	}
	var rows []entity.AssistantEvent
	if model.GetDb().WithContext(ctx).Where("run_id=? AND seq>? AND seq<=?", r.ID, q.After, r.Version).Order("seq").Limit(51).Find(&rows).Error != nil {
		return nil, unavailable
	}
	for i, row := range rows {
		if i == 50 {
			out.HasMore = true
			break
		}
		var e resp.RunEvent
		if json.Unmarshal([]byte(row.Payload), &e) != nil {
			return nil, unavailable
		}
		out.Events = append(out.Events, e)
	}
	return out, nil
}

func decideRun(ctx context.Context, c *app.RequestContext, q *req.DecideRunReq) (*resp.RunResp, error) {
	r, err := loadRun(ctx, c, q.RunID)
	if err != nil {
		return nil, err
	}
	var p resp.ChangeProposal
	if r.Proposal == nil || json.Unmarshal([]byte(*r.Proposal), &p) != nil || p.ProposalID != q.ProposalID {
		return nil, stale
	}
	if r.State == "waiting" {
		if r.Version != q.Version {
			return nil, stale
		}
		state, text := "rejected", "已拒绝变更"
		if q.Decision == "approve" {
			state, text = "approved", "用户已确认 · "+p.Before+" → "+p.After
			if !proposalAllowed(r) || time.Now().Unix() >= p.ExpiresUnix {
				state, text = "expired", "审批已过期或写入已关闭"
			}
		} else if q.Decision != "reject" {
			return nil, stale
		}
		if err = transition(r, state, fmt.Sprint(r.UID), state, text); err != nil && err != stale {
			return nil, unavailable
		}
	}
	return getRun(ctx, c, &req.GetRunReq{RunID: r.ID})
}

func cancelRun(ctx context.Context, c *app.RequestContext, q *req.CancelRunReq) (*resp.RunResp, error) {
	r, err := loadRun(ctx, c, q.RunID)
	if err != nil {
		return nil, err
	}
	switch r.State {
	case "queued", "running", "waiting", "approved":
		if transition(r, "cancelled", fmt.Sprint(r.UID), "cancelled", "用户已取消任务") != nil {
			return nil, stale
		}
	default:
		return nil, stale
	}
	return getRun(ctx, c, &req.GetRunReq{RunID: r.ID})
}
