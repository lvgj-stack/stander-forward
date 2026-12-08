package service

import (
	"cmp"
	"context"
	"errors"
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

func addRule(ctx context.Context, c *app.RequestContext, r *req.AddRuleReq) (*resp.AddRuleResp, error) {
	if r.ChainType == "" {
		r.ChainType = string(common.TCPConnector)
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
		if err := checkChainExit(ctx, node, chain); err != nil {
			return nil, err
		}
		r.ChainAddr = chainAddrOf(chain)
	}
	hlog.Infof("add rule, listen port: %d, raddr: %s", r.ListenPort, r.RemoteAddr)
	if _, err := callAgent[resp.AddRuleResp](node, "rule", "AddRule", r); err != nil {
		return nil, err
	}

	uid := callerOf(c).UserID
	if err := dal.Rule.WithContext(ctx).Create(&entity.Rule{
		RuleName:   &r.RuleName,
		ListenPort: &r.ListenPort,
		RemoteAddr: &r.RemoteAddr,
		NodeID:     &r.NodeId,
		ChainID:    &r.ChainId,
		Protocol:   &r.ChainType,
		UserID:     &uid,
	}); err != nil {
		if isDuplicate(err) {
			return nil, errors.New("the specified rule already exist")
		}
		return nil, err
	}
	return &resp.AddRuleResp{}, nil
}

func delRule(ctx context.Context, c *app.RequestContext, r *req.DelRuleReq) (*resp.DelRuleResp, error) {
	who := callerOf(c)
	q := []gen.Condition{dal.Rule.ID.Eq(r.ID)}
	if !who.superAdmin() {
		q = append(q, dal.Rule.UserID.Eq(who.UserID))
	}
	rule, err := dal.Rule.WithContext(ctx).Where(q...).Preload(dal.Rule.Node).First()
	if err != nil {
		return nil, err
	}

	// 节点已不存在时直接删记录；agent 不可达、或 agent 上已没有该端口的服务时同样只删记录。
	if rule.Node.Key != nil {
		r.Port = *rule.ListenPort
		_, err := callAgent[resp.DelRuleResp](&rule.Node, "rule", "DeleteRule", r)
		if err != nil && !strings.Contains(err.Error(), "connection refused") && !agentAlreadyRemoved(err) {
			return nil, err
		}
		if err != nil {
			hlog.Infof("del rule on agent failed, err: %s", err.Error())
		}
	}
	if _, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(r.ID)).Delete(&entity.Rule{}); err != nil {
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

func modifyRule(ctx context.Context, _ *app.RequestContext, r *req.ModifyRuleReq) (*resp.ModifyRuleResp, error) {
	rule, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(r.ID)).Preload(dal.Rule.Node, dal.Rule.Chain).First()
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
		if err := checkChainExit(ctx, &rule.Node, chain); err != nil {
			return nil, err
		}
		agentReq.ChainAddr = chainAddrOf(chain)
		agentReq.ChainType = *chain.Protocol
		update.ChainID = &r.ChainId
		changed = true
	}
	if r.ListenPort != 0 && r.ListenPort != *rule.ListenPort {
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

	if changed {
		if _, err := callAgent[resp.ModifyRuleResp](&rule.Node, "rule", "ModifyRule", agentReq); err != nil {
			return nil, err
		}
	}
	if _, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(r.ID)).Updates(update); err != nil {
		return nil, err
	}
	return &resp.ModifyRuleResp{}, nil
}

func modifyRules(ctx context.Context, _ *app.RequestContext, r *req.ModifyRulesReq) (*resp.EmptyResp, error) {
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
		if _, err := callAgent[resp.ModifyRuleResp](&rule.Node, "rule", "ModifyRule", agentReq); err != nil {
			return nil, err
		}
		if _, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(rule.ID)).Updates(update); err != nil {
			return nil, err
		}
	}
	return &resp.EmptyResp{}, nil
}
