package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// pingFrom 让 node 上的 agent 对 destination 做 TCP ping，返回毫秒。
func pingFrom(node *entity.Node, ruleID int64, destination string) (int, error) {
	res, err := callAgent[resp.TestRuleResp](node, "rule", "TestRule", req.TestRuleReq{ID: ruleID, Destination: destination})
	if err != nil {
		return 0, err
	}
	return res.Ping, nil
}

func testRule(ctx context.Context, _ *app.RequestContext, r *req.TestRuleReq) (*resp.TestRuleResp, error) {
	rule, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(r.ID)).Preload(dal.Rule.Chain, dal.Rule.Node).First()
	if err != nil {
		return nil, err
	}
	res := &resp.TestRuleResp{OutboundTo: *rule.RemoteAddr}

	// 无中转：入口节点直接 ping 目标。
	if rule.Chain.IP == nil {
		res.OutboundName = *rule.Node.NodeName
		if res.OutboundPing, err = pingFrom(&rule.Node, rule.ID, res.OutboundTo); err != nil {
			return nil, err
		}
		return res, nil
	}

	// 有中转：入口节点 ping 中转链入口，中转节点 ping 目标。
	res.InboundName = *rule.Node.NodeName
	res.InboundTo = chainAddrOf(&rule.Chain)
	if res.InboundPing, err = pingFrom(&rule.Node, rule.ID, res.InboundTo); err != nil {
		return nil, err
	}
	chainNode, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(rule.Chain.NodeID)).First()
	if err != nil {
		return nil, err
	}
	res.OutboundName = *chainNode.NodeName
	if res.OutboundPing, err = pingFrom(chainNode, rule.ID, res.OutboundTo); err != nil {
		return nil, err
	}
	return res, nil
}

func addRule(ctx context.Context, c *app.RequestContext, r *req.AddRuleReq) (*resp.CreatedRuleResp, error) {
	if r.ChainType == "" {
		r.ChainType = string(common.TCPConnector)
	}
	who := callerOf(c)
	// 非超级管理员只能用自己可见的节点和可用的中转链（spec 0022）
	if err := checkNodeUsable(ctx, who, r.NodeId); err != nil {
		return nil, err
	}
	node, err := dal.Node.WithContext(ctx).Where(dal.Node.ID.Eq(r.NodeId)).First()
	if err != nil {
		return nil, err
	}
	chain, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(r.ChainId)).First()
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if chain != nil {
		if err := checkChainUsable(ctx, who, chain.ID); err != nil {
			return nil, err
		}
		if err := checkChainExit(ctx, node, chain); err != nil {
			return nil, err
		}
		r.ChainAddr = chainAddrOf(chain)
	}
	if err := checkPortFree(ctx, r.NodeId, r.ListenPort, 0); err != nil {
		return nil, err
	}
	hlog.Infof("add rule, listen port: %d, raddr: %s", r.ListenPort, r.RemoteAddr)
	if _, err := callAgent[resp.AddRuleResp](node, "rule", "AddRule", r); err != nil {
		return nil, err
	}

	uid := who.UserID
	created := &entity.Rule{
		RuleName:   &r.RuleName,
		ListenPort: &r.ListenPort,
		RemoteAddr: &r.RemoteAddr,
		NodeID:     &r.NodeId,
		ChainID:    &r.ChainId,
		Protocol:   &r.ChainType,
		UserID:     &uid,
	}
	if err := dal.Rule.WithContext(ctx).Create(created); err != nil {
		if isDuplicate(err) {
			return nil, errors.New("the specified rule already exist")
		}
		return nil, err
	}
	return &resp.CreatedRuleResp{RuleId: created.ID}, nil
}

// ownRule 取当前用户可操作的规则（非超级管理员只能取到自己的），预加载入口节点与隧道。
func ownRule(ctx context.Context, c *app.RequestContext, id int64) (*entity.Rule, error) {
	who := callerOf(c)
	q := []gen.Condition{dal.Rule.ID.Eq(id)}
	if !who.superAdmin() {
		q = append(q, dal.Rule.UserID.Eq(who.UserID))
	}
	return dal.Rule.WithContext(ctx).Where(q...).Preload(dal.Rule.Node, dal.Rule.Chain).First()
}

// checkPortFree 检查节点上的 port 是否已被除 exceptID 以外的规则（含已暂停的）占用。
// 已暂停的规则在 agent 上不监听，不能再靠 agent 的端口冲突来拒绝重复端口（spec 0021）。
func checkPortFree(ctx context.Context, nodeID int64, port int32, exceptID int64) error {
	used, err := dal.Rule.WithContext(ctx).
		Where(dal.Rule.NodeID.Eq(nodeID), dal.Rule.ListenPort.Eq(port), dal.Rule.ID.Neq(exceptID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return portTakenError(port, used)
}

func portTakenError(port int32, by *entity.Rule) error {
	name := fmt.Sprintf("#%d", by.ID)
	if by.RuleName != nil && *by.RuleName != "" {
		name = *by.RuleName
	}
	state := ""
	if by.Paused {
		state = "（已暂停）"
	}
	return fmt.Errorf("端口 %d 已被规则「%s」%s占用", port, name, state)
}

// portClosedOnAgent 判断下发 agent 关闭端口（rule/DeleteRule）的结果是否可以视为端口已不在监听：
// 成功；agent 进程不在（connection refused，监听随进程一起消失）；或 agent 上本就没有该服务。
func portClosedOnAgent(err error) bool {
	return err == nil || strings.Contains(err.Error(), "connection refused") || agentAlreadyRemoved(err)
}

func delRule(ctx context.Context, c *app.RequestContext, r *req.DelRuleReq) (*resp.DelRuleResp, error) {
	ctx, cancel := context.WithTimeout(ctx, ruleMutationTimeout)
	defer cancel()
	lock, lockErr := lockRules(ctx, r.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer lock.release()
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	rule, err := ownRule(ctx, c, r.ID)
	if err != nil {
		return nil, err
	}
	if err := rejectBound(ctx, "rule_id = ?", r.ID); err != nil {
		return nil, err
	}

	// 节点已不存在时直接删记录；agent 不可达、或 agent 上已没有该端口的服务时同样只删记录。
	// 已暂停的规则 agent 上没有监听，端口可能已被别的服务使用，不下发（spec 0021）。
	if rule.Node.Key != nil && !rule.Paused {
		r.Port = *rule.ListenPort
		if err := lock.check(ctx, rule.ID); err != nil {
			return nil, err
		}
		_, err := callAgentContext[resp.DelRuleResp](ctx, &rule.Node, "rule", "DeleteRule", r)
		if !portClosedOnAgent(err) {
			return nil, err
		}
		if err != nil {
			hlog.Infof("del rule on agent failed, err: %s", err.Error())
		}
	}
	if err := lock.row(ctx, r.ID).Delete(&entity.Rule{}).Error; err != nil {
		return nil, err
	}
	return &resp.DelRuleResp{RuleId: r.ID}, nil
}

func listRule(ctx context.Context, c *app.RequestContext, r *req.ListRuleReq) (*resp.ListRuleResp, error) {
	who := callerOf(c)
	var q []gen.Condition
	if !who.superAdmin() {
		q = append(q, dal.Rule.UserID.Eq(who.UserID))
	} else if r.UserId != 0 {
		q = append(q, dal.Rule.UserID.Eq(r.UserId))
	}
	if r.RuleId != 0 {
		q = append(q, dal.Rule.ID.Eq(r.RuleId))
	}
	if r.RuleName != "" {
		q = append(q, dal.Rule.RuleName.Like(likeContains(r.RuleName)))
	}
	if r.NodeId != 0 {
		q = append(q, dal.Rule.NodeID.Eq(r.NodeId))
	}
	switch {
	case r.ChainId > 0:
		q = append(q, dal.Rule.ChainID.Eq(r.ChainId))
	case r.ChainId == req.ListRuleDirect: // field.Or 有多个子条件时 gorm 会加括号，不会与其他 AND 条件混在一起
		q = append(q, field.Or(dal.Rule.ChainID.Eq(0), dal.Rule.ChainID.IsNull()))
	}
	if r.ListenPort != 0 {
		q = append(q, dal.Rule.ListenPort.Eq(r.ListenPort))
	}
	if r.RemoteAddr != "" {
		q = append(q, dal.Rule.RemoteAddr.Like(likeContains(r.RemoteAddr)))
	}
	switch r.Status {
	case req.ListRuleRunning:
		q = append(q, dal.Rule.Paused.Is(false))
	case req.ListRulePaused:
		q = append(q, dal.Rule.Paused.Is(true))
	}
	if r.OrderBy == req.ListRuleOrderRangeTraffic {
		return listRuleByRangeTraffic(ctx, q, r)
	}
	order := dal.Rule.UpdatedAt.Desc()
	if r.Asc {
		order = dal.Rule.UpdatedAt.Asc()
	}
	if field, ok := dal.Rule.GetFieldByName(r.OrderBy); ok && r.OrderBy != "" {
		order = field.Desc()
		if r.Asc {
			order = field.Asc()
		}
	}
	offset, limit := pageOf(r.PageNo, r.PageSize)
	rules, cnt, err := dal.Rule.WithContext(ctx).Where(q...).Preload(dal.Rule.Node, dal.Rule.Chain).
		Order(order).FindByPage(offset, limit)
	if err != nil {
		return nil, err
	}
	return &resp.ListRuleResp{Rules: rules, TotalCount: cnt}, nil
}

// listRuleByRangeTraffic 按 [From, To) 时间段内的计费流量排序分页（spec 0018）：
// 先按筛选条件取全部 ID，用 queryRuleSums（与 stats/ListRuleStats 同源）聚合，内存排序后只查当前页。
func listRuleByRangeTraffic(ctx context.Context, conds []gen.Condition, r *req.ListRuleReq) (*resp.ListRuleResp, error) {
	start, n, err := seriesRange(0, r.From, r.To, time.Now())
	if err != nil {
		return nil, err
	}
	var ids []int64
	if err := dal.Rule.WithContext(ctx).Where(conds...).Select(dal.Rule.ID).Scan(&ids); err != nil {
		return nil, err
	}
	billed := make(map[int64]int64, len(ids))
	if n > 0 && len(ids) > 0 {
		sums, err := queryRuleSums(ctx, ids, start, start.Add(time.Duration(n)*time.Hour))
		if err != nil {
			return nil, err
		}
		for id, s := range sums {
			billed[id] = s.Billed
		}
	}
	offset, limit := pageOf(r.PageNo, r.PageSize)
	page := pageByBilled(ids, billed, r.Asc, offset, limit)
	out := &resp.ListRuleResp{Rules: []*entity.Rule{}, TotalCount: int64(len(ids))}
	if len(page) == 0 {
		return out, nil
	}
	rules, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.In(page...)).Preload(dal.Rule.Node, dal.Rule.Chain).Find()
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*entity.Rule, len(rules))
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	for _, id := range page {
		if rule, ok := byID[id]; ok { // 两次查询之间被删除的规则跳过
			out.Rules = append(out.Rules, rule)
		}
	}
	return out, nil
}

// pageByBilled 把 ids 按（计费流量, ID）排序（asc 为升序，否则降序；没有流量的记 0）后截取 [offset, offset+limit)。
// offset < 0 视为 0（pageOf(-1, …) 给出负 offset，与 gorm 忽略负 offset 一致）。会原地排序 ids。
func pageByBilled(ids []int64, billed map[int64]int64, asc bool, offset, limit int) []int64 {
	slices.SortFunc(ids, func(a, b int64) int {
		c := cmp.Or(cmp.Compare(billed[a], billed[b]), cmp.Compare(a, b))
		if asc {
			return c
		}
		return -c
	})
	offset = max(offset, 0)
	if offset >= len(ids) {
		return []int64{}
	}
	return ids[offset:min(offset+limit, len(ids))]
}

// agentRuleOf 用规则当前配置构造下发给 agent 的 ModifyRule 请求。
func agentRuleOf(rule *entity.Rule) req.ModifyRuleReq {
	return req.ModifyRuleReq{
		ListenPort:    *rule.ListenPort,
		OldListenPort: *rule.ListenPort,
		RemoteAddr:    *rule.RemoteAddr,
		ChainType:     *rule.Protocol,
		ChainAddr:     chainAddrOf(&rule.Chain),
	}
}

func modifyRule(ctx context.Context, c *app.RequestContext, r *req.ModifyRuleReq) (*resp.ModifyRuleResp, error) {
	ctx, cancel := context.WithTimeout(ctx, ruleMutationTimeout)
	defer cancel()
	lock, lockErr := lockRules(ctx, r.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer lock.release()
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	rule, err := ownRule(ctx, c, r.ID)
	if err != nil {
		return nil, err
	}

	agentReq := agentRuleOf(rule)
	update := entity.Rule{}
	changed := false // 是否需要重新下发到 agent
	if r.ChainId != 0 && r.ChainId != rule.Chain.ID {
		chain, err := dal.Chain.WithContext(ctx).Where(dal.Chain.ID.Eq(r.ChainId)).First()
		if err != nil {
			return nil, err
		}
		if err := checkChainUsable(ctx, callerOf(c), chain.ID); err != nil {
			return nil, err
		}
		if err := checkChainExit(ctx, &rule.Node, chain); err != nil {
			return nil, err
		}
		agentReq.ChainAddr = chainAddrOf(chain)
		agentReq.ChainType = *chain.Protocol
		update.ChainID = &r.ChainId
		changed = true
	}
	if r.ListenPort != 0 && r.ListenPort != *rule.ListenPort {
		if err := rejectBound(ctx, "rule_id = ?", r.ID); err != nil {
			return nil, err
		}
		if err := checkPortFree(ctx, *rule.NodeID, r.ListenPort, rule.ID); err != nil {
			return nil, err
		}
		agentReq.ListenPort = r.ListenPort
		update.ListenPort = &r.ListenPort
		changed = true
	}
	if r.RemoteAddr != "" && r.RemoteAddr != *rule.RemoteAddr {
		agentReq.RemoteAddr = r.RemoteAddr
		update.RemoteAddr = &r.RemoteAddr
		changed = true
	}
	if r.RuleName != "" {
		update.RuleName = &r.RuleName
	}
	if changed && !callerOf(c).superAdmin() {
		if err := rejectBound(ctx, "rule_id = ?", r.ID); err != nil {
			return nil, err
		}
	}

	if changed && !rule.Paused { // 已暂停的规则只改记录，启动时按新配置下发（spec 0021）
		if err := lock.check(ctx, rule.ID); err != nil {
			return nil, err
		}
		if _, err := callAgentContext[resp.ModifyRuleResp](ctx, &rule.Node, "rule", "ModifyRule", agentReq); err != nil {
			return nil, err
		}
	}
	if err := lock.row(ctx, r.ID).Updates(update).Error; err != nil {
		return nil, err
	}
	return &resp.ModifyRuleResp{}, nil
}

func modifyRules(ctx context.Context, _ *app.RequestContext, r *req.ModifyRulesReq) (*resp.EmptyResp, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	lock, lockErr := lockRules(ctx, r.RuleIDs...)
	if lockErr != nil {
		return nil, lockErr
	}
	defer lock.release()
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	rules, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.In(r.RuleIDs...)).Preload(dal.Rule.Node, dal.Rule.Chain).Find()
	if err != nil {
		return nil, err
	}
	for _, rule := range rules {
		agentReq := agentRuleOf(rule)
		update := entity.Rule{}
		if r.RemoteIp != "" {
			port := agentReq.RemoteAddr[strings.LastIndex(agentReq.RemoteAddr, ":")+1:]
			agentReq.RemoteAddr = r.RemoteIp + ":" + port
			update.RemoteAddr = &agentReq.RemoteAddr
		}
		if !rule.Paused { // 已暂停的规则只改记录（spec 0021）
			if err := lock.check(ctx, rule.ID); err != nil {
				return nil, err
			}
			callCtx, stop := context.WithTimeout(ctx, ruleMutationTimeout)
			_, err := callAgentContext[resp.ModifyRuleResp](callCtx, &rule.Node, "rule", "ModifyRule", agentReq)
			stop()
			if err != nil {
				return nil, err
			}
		}
		if err := lock.row(ctx, rule.ID).Updates(update).Error; err != nil {
			return nil, err
		}
	}
	return &resp.EmptyResp{}, nil
}

// agentAddRuleOf 用规则当前配置构造下发给 agent 的 AddRule 请求（启动已暂停的规则时使用）。
func agentAddRuleOf(rule *entity.Rule) req.AddRuleReq {
	return req.AddRuleReq{
		RuleName:   deref(rule.RuleName),
		ListenPort: *rule.ListenPort,
		RemoteAddr: *rule.RemoteAddr,
		ChainAddr:  chainAddrOf(&rule.Chain),
		ChainType:  deref(rule.Protocol),
		NodeId:     deref(rule.NodeID),
		ChainId:    deref(rule.ChainID),
	}
}

// agentRuleVOs 把节点上的规则转成注册时下发给 agent 的列表，跳过已暂停的规则（spec 0021）。
// 在内存里按 Paused 过滤而不是写进 SQL：paused 列补列失败时读出 false，agent 注册照常。
func agentRuleVOs(rules []*entity.Rule) []*resp.RuleVO {
	out := []*resp.RuleVO{}
	for _, rule := range rules {
		if rule.Paused {
			continue
		}
		out = append(out, &resp.RuleVO{
			ListenPort: *rule.ListenPort,
			RemoteAddr: *rule.RemoteAddr,
			ChainType:  *rule.Protocol,
			ChainAddr:  chainAddrOf(&rule.Chain),
		})
	}
	return out
}

func (lock *ruleLock) setRulePaused(ctx context.Context, id int64, paused bool) error {
	result := lock.row(ctx, id).Update("paused", paused)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errLockLost
	}
	return nil
}

// pauseRule 暂停规则（spec 0021）：先让 agent 关闭监听端口，确认端口已不在监听后再标记为已暂停。
func pauseRule(ctx context.Context, c *app.RequestContext, r *req.PauseRuleReq) (*resp.EmptyResp, error) {
	ctx, cancel := context.WithTimeout(ctx, ruleMutationTimeout)
	defer cancel()
	lock, lockErr := lockRules(ctx, r.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer lock.release()
	return lock.pauseRuleLocked(ctx, c, r)
}

func (lock *ruleLock) pauseRuleLocked(ctx context.Context, c *app.RequestContext, r *req.PauseRuleReq) (*resp.EmptyResp, error) {
	bindingMu.RLock()
	defer bindingMu.RUnlock()
	rule, err := ownRule(ctx, c, r.ID)
	if err != nil {
		return nil, err
	}
	if rule.Paused {
		return &resp.EmptyResp{}, nil
	}
	// 节点已不存在时直接标记。其他下发错误（超时等）不改状态，避免记录显示已暂停而 agent 仍在转发。
	if rule.Node.Key != nil {
		if err := lock.check(ctx, rule.ID); err != nil {
			return nil, err
		}
		_, err := callAgentContext[resp.DelRuleResp](ctx, &rule.Node, "rule", "DeleteRule", req.DelRuleReq{ID: rule.ID, Port: *rule.ListenPort})
		if !portClosedOnAgent(err) {
			return nil, err
		}
		if err != nil {
			hlog.Infof("pause rule %d: agent port already closed: %s", rule.ID, err.Error())
		}
	}
	if err := lock.setRulePaused(ctx, rule.ID, true); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}

// resumeRule 启动已暂停的规则（spec 0021）：按当前配置下发 agent AddRule，成功后清除暂停标记。
// 不用 agent 的 ModifyRule：它会先关闭该端口上的任何服务，暂停期间端口可能已被隧道占用。
func resumeRule(ctx context.Context, c *app.RequestContext, r *req.ResumeRuleReq) (*resp.EmptyResp, error) {
	ctx, cancel := context.WithTimeout(ctx, ruleMutationTimeout)
	defer cancel()
	lock, lockErr := lockRules(ctx, r.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer lock.release()
	return lock.resumeRuleLocked(ctx, c, r)
}

func (lock *ruleLock) resumeRuleLocked(ctx context.Context, c *app.RequestContext, r *req.ResumeRuleReq) (*resp.EmptyResp, error) {
	rule, err := ownRule(ctx, c, r.ID)
	if err != nil {
		return nil, err
	}
	if !rule.Paused {
		return &resp.EmptyResp{}, nil
	}
	if rule.Node.Key == nil {
		return nil, errors.New("规则所在节点已不存在，无法启动")
	}
	if err := checkPortFree(ctx, *rule.NodeID, *rule.ListenPort, rule.ID); err != nil {
		return nil, err
	}
	if err := lock.check(ctx, rule.ID); err != nil {
		return nil, err
	}
	if _, err := callAgentContext[resp.AddRuleResp](ctx, &rule.Node, "rule", "AddRule", agentAddRuleOf(rule)); err != nil {
		return nil, err
	}
	if err := lock.setRulePaused(ctx, rule.ID, false); err != nil {
		return nil, err
	}
	return &resp.EmptyResp{}, nil
}
