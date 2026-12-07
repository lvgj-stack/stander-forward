package service

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/common"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 流量统计落库（spec 0011）。计算部分是不碰数据库的纯函数（buildStatsWrites 等），落库在 stats_store.go。

const (
	// 节点最近一次完整上报超过该时长视为离线（agent 每 60 秒上报一次）
	nodeOfflineAfter = 180 * time.Second
	// 上报批次的 Age 上限：更早的数据按该时长前归档，避免异常值写到很久以前
	maxReportAge = 7 * 24 * time.Hour
)

// ruleInfo 是计费需要的规则信息。
type ruleInfo struct {
	ID         int64
	NodeID     int64
	ExitNodeID int64 // 隧道所在节点，直连为 0（spec 0017）
	UserID     int32
	Rate       float64 // 入口节点倍率 + 中转节点倍率
}

type hourlyRow struct {
	RuleID, NodeID, ExitNodeID           int64
	UserID                               int32
	Hour                                 time.Time
	Up, Down, Raw, Billed                int64
	Conns, DialOK, DialFails, DialMillis int64
	PeakConns                            int64
}

type ruleStatusRow struct {
	RuleID, NodeID                             int64
	ActiveConns, UDPSessions, UpRate, DownRate int64
}

// statsWrites 是一批上报要写入的全部数据。
type statsWrites struct {
	RuleTraffic map[int64]int64 // 规则 ID -> 计费流量增量（累加到 rules.traffic）
	Hourly      []hourlyRow
	UserDaily   map[int32]int64 // 用户 ID -> 计费流量增量
	Status      []ruleStatusRow // 仅完整上报（ReportStats）
	ActiveConns int64           // 节点合计
	UDPSessions int64
}

// billedOf 计算计费流量：round(原始 × 倍率)。
func billedOf(raw int64, rate float64) int64 {
	return int64(math.Round(float64(raw) * rate))
}

// rateOf 把 float32 的倍率按四位小数转成 float64 再求和，避免 float32 的表示误差放大到 GB 级流量上。
func rateOf(rates ...float32) float64 {
	var sum float64
	for _, r := range rates {
		sum += math.Round(float64(r)*1e4) / 1e4
	}
	return sum
}

// hourOf / dayOf 截断到本地时区的整点 / 当天零点（time.Truncate 按 UTC 截断，遇到半小时时区会错位）。
func hourOf(t time.Time) time.Time {
	t = t.In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.Local)
}

func dayOf(t time.Time) time.Time {
	t = t.In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

// buildStatsWrites 把一批端口统计换算成要写入的数据。
//   - rules 是该节点全部规则（按监听端口索引），没有对应规则的端口直接丢弃（规则已删除 / 改端口）；
//   - legacy 为 true 表示来自旧接口 ReportNetworkTraffic：只有合计流量（放在 TCPUp），不拆上下行、不更新实时状态；
//   - 完整上报时，节点上本批次没有出现的规则（空闲）实时状态清零。
func buildStatsWrites(ports []req.RulePortStats, rules map[int32]ruleInfo, hour time.Time, period int64, legacy bool) statsWrites {
	w := statsWrites{RuleTraffic: map[int64]int64{}, UserDaily: map[int32]int64{}}
	if period <= 0 {
		period = 60
	}
	seen := map[int32]bool{}
	for _, p := range ports {
		rule, ok := rules[p.Port]
		if !ok {
			continue
		}
		seen[p.Port] = true
		up, down := p.TCPUp+p.UDPUp, p.TCPDown+p.UDPDown
		raw := up + down
		billed := billedOf(raw, rule.Rate)
		if billed != 0 {
			w.RuleTraffic[rule.ID] += billed
			if rule.UserID != 0 {
				w.UserDaily[rule.UserID] += billed
			}
		}
		row := hourlyRow{RuleID: rule.ID, NodeID: rule.NodeID, ExitNodeID: rule.ExitNodeID, UserID: rule.UserID, Hour: hour, Raw: raw, Billed: billed}
		if !legacy {
			row.Up, row.Down = up, down
			row.Conns, row.DialOK, row.DialFails, row.DialMillis = p.Conns, p.DialOK, p.DialFails, p.DialMillis
			row.PeakConns = p.ActiveConns
			w.ActiveConns += p.ActiveConns
			w.UDPSessions += p.UDPSessions
			w.Status = append(w.Status, ruleStatusRow{
				RuleID: rule.ID, NodeID: rule.NodeID, ActiveConns: p.ActiveConns, UDPSessions: p.UDPSessions,
				UpRate: up / period, DownRate: down / period,
			})
		}
		w.Hourly = append(w.Hourly, row)
	}
	if !legacy {
		for port, rule := range rules {
			if !seen[port] {
				w.Status = append(w.Status, ruleStatusRow{RuleID: rule.ID, NodeID: rule.NodeID})
			}
		}
	}
	return w
}

// nodeRates 由相邻两次网卡累计值计算速率（B/s）；计数回绕 / 节点重启 / 间隔异常时返回 0。
func nodeRates(prevRx, prevTx int64, prevAt *time.Time, rx, tx int64, now time.Time) (rxRate, txRate int64) {
	if prevAt == nil {
		return 0, 0
	}
	dt := now.Sub(*prevAt).Seconds()
	if dt < 1 || dt > 3*nodeOfflineAfter.Seconds() || rx < prevRx || tx < prevTx {
		return 0, 0
	}
	return int64(float64(rx-prevRx) / dt), int64(float64(tx-prevTx) / dt)
}

// nodeStatusOf 判断节点状态：从未完整上报为 unknown（旧版 agent），最近完整上报超过 nodeOfflineAfter 为 offline。
func nodeStatusOf(lastFullAt *time.Time, now time.Time) string {
	switch {
	case lastFullAt == nil:
		return "unknown"
	case now.Sub(*lastFullAt) > nodeOfflineAfter:
		return "offline"
	default:
		return "online"
	}
}

// reportAgeOf 把 agent 上报的 Age（秒）规范到 [0, maxReportAge]。
func reportAgeOf(age int64) time.Duration {
	switch {
	case age <= 0:
		return 0
	case age > int64(maxReportAge/time.Second): // 先比较秒数，避免乘法溢出
		return maxReportAge
	}
	return time.Duration(age) * time.Second
}

// nodeByKey 用请求头里的节点 key 找到节点。
func nodeByKey(ctx context.Context, c *app.RequestContext) (*entity.Node, error) {
	key := string(c.GetHeader(common.KeyHeader))
	if key == "" {
		return nil, errors.New("header key not found")
	}
	return dal.Node.WithContext(ctx).Where(dal.Node.Key.Eq(key)).First()
}

// nodeRules 返回节点上全部规则的计费信息，按监听端口索引。倍率 = 入口节点倍率 + 中转链所在节点倍率；
// 出口节点为中转链所在节点（spec 0017）。
func nodeRules(ctx context.Context, node *entity.Node) (map[int32]ruleInfo, error) {
	rules, err := dal.Rule.WithContext(ctx).Where(dal.Rule.NodeID.Eq(node.ID)).Find()
	if err != nil {
		return nil, err
	}
	var chainIDs []int64
	for _, r := range rules {
		if r.ChainID != nil && *r.ChainID != 0 {
			chainIDs = append(chainIDs, *r.ChainID)
		}
	}
	chainOf := map[int64]*entity.Chain{}
	if len(chainIDs) > 0 {
		chains, err := dal.Chain.WithContext(ctx).Preload(dal.Chain.Node).Where(dal.Chain.ID.In(chainIDs...)).Find()
		if err != nil {
			return nil, err
		}
		for _, ch := range chains {
			chainOf[ch.ID] = ch
		}
	}
	out := make(map[int32]ruleInfo, len(rules))
	for _, r := range rules {
		if r.ListenPort == nil {
			continue
		}
		info := ruleInfo{ID: r.ID, NodeID: node.ID, Rate: rateOf(node.Rate)}
		if r.UserID != nil {
			info.UserID = *r.UserID
		}
		if r.ChainID != nil && *r.ChainID != 0 {
			var chainRate float32
			if ch := chainOf[*r.ChainID]; ch != nil { // 隧道已删除：只按入口倍率计费、不记出口（与之前一致）
				chainRate, info.ExitNodeID = ch.Node.Rate, ch.NodeID
			}
			info.Rate = rateOf(node.Rate, chainRate)
		}
		out[*r.ListenPort] = info
	}
	return out, nil
}

func reportStats(ctx context.Context, c *app.RequestContext, r *req.ReportStatsReq) (*resp.EmptyResp, error) {
	node, err := nodeByKey(ctx, c)
	if err != nil {
		return nil, err
	}
	rules, err := nodeRules(ctx, node)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	at := now.Add(-reportAgeOf(r.Age))
	w := buildStatsWrites(r.Rules, rules, hourOf(at), r.Period, false)
	dup, err := saveStats(ctx, node.ID, r.BatchID, w, dayOf(at), r.Node, now)
	if err != nil {
		return nil, err
	}
	if dup {
		hlog.Infof("report stats: node %d batch %s already processed", node.ID, r.BatchID)
	}
	return &resp.EmptyResp{}, nil
}

func reportNetworkTraffic(ctx context.Context, c *app.RequestContext, r *req.ReportNetworkTrafficReq) (*resp.ReportNetworkTrafficResp, error) {
	node, err := nodeByKey(ctx, c)
	if err != nil {
		return nil, err
	}
	rules, err := nodeRules(ctx, node)
	if err != nil {
		return nil, err
	}
	if _, ok := rules[r.Port]; !ok {
		// 规则已删除 / 改了端口：丢弃这部分流量并返回成功，否则 agent 会无限重试
		hlog.Warnf("report traffic: node %d port %d has no rule, drop %d bytes", node.ID, r.Port, r.Traffic)
		return &resp.ReportNetworkTrafficResp{}, nil
	}
	now := time.Now()
	w := buildStatsWrites([]req.RulePortStats{{Port: r.Port, TCPUp: r.Traffic}}, rules, hourOf(now), 0, true)
	if _, err := saveStats(ctx, node.ID, "", w, dayOf(now), nil, now); err != nil {
		return nil, err
	}
	return &resp.ReportNetworkTrafficResp{}, nil
}

// ---- 查询 ----

// hoursOf 规范查询的小时数：默认 24，最多 744（31 天）。
func hoursOf(h int) int {
	switch {
	case h <= 0:
		return 24
	case h > 744:
		return 744
	}
	return h
}

// 指定时间段查询（spec 0015）的最大跨度，与小时表保留期一致。
const maxRangeHours = 90 * 24

var (
	errBadRange      = errors.New("查询时间段不合法")
	errRangeTooLarge = errors.New("查询范围不能超过 90 天")
)

// ceilHour 向上取整到本地时区的整点：已是整点则不变。
func ceilHour(t time.Time) time.Time {
	h := hourOf(t)
	if h.Before(t) {
		h = h.Add(time.Hour)
	}
	return h
}

// seriesRange 算出逐小时查询的起点整点与小时数，区间为 [start, start + n 小时)：
//   - from、to 都为 0：最近 hoursOf(hours) 个小时（含当前小时），与 spec 0015 之前一致；
//   - 否则为 [hourOf(from), ceilHour(to))，to 为 0 或晚于当前小时末尾时取当前小时末尾；from 缺失 / 为负或 to <= from 返回 errBadRange；
//     起点晚于当前小时末尾时 n = 0；跨度超过 maxRangeHours 返回 errRangeTooLarge。
func seriesRange(hours int, from, to int64, now time.Time) (start time.Time, n int, err error) {
	if from == 0 && to == 0 {
		n = hoursOf(hours)
		return hourOf(now).Add(-time.Duration(n-1) * time.Hour), n, nil
	}
	if from <= 0 || to < 0 || (to != 0 && to <= from) {
		return time.Time{}, 0, errBadRange
	}
	start = hourOf(time.Unix(from, 0))
	limit := hourOf(now).Add(time.Hour)
	end := limit
	if to != 0 {
		end = ceilHour(time.Unix(to, 0))
	}
	if end.After(limit) {
		end = limit
	}
	if !end.After(start) {
		return start, 0, nil
	}
	n = int(end.Sub(start) / time.Hour)
	if n > maxRangeHours {
		return time.Time{}, 0, errRangeTooLarge
	}
	return start, n, nil
}

// fillSeries 把按小时聚合的结果补齐为从 from 开始连续 hours 个小时的序列。
func fillSeries(rows []resp.TrafficPoint, from time.Time, hours int) []resp.TrafficPoint {
	byHour := make(map[int64]resp.TrafficPoint, len(rows))
	for _, r := range rows {
		byHour[hourOf(r.Time).Unix()] = r
	}
	out := make([]resp.TrafficPoint, 0, hours)
	for i := 0; i < hours; i++ {
		t := from.Add(time.Duration(i) * time.Hour)
		p := byHour[t.Unix()]
		p.Time = t
		out = append(out, p)
	}
	return out
}

func avgDialMs(ok, millis int64) float64 {
	if ok == 0 {
		return 0
	}
	return math.Round(float64(millis)/float64(ok)*10) / 10
}

func getTrafficSeries(ctx context.Context, c *app.RequestContext, r *req.GetTrafficSeriesReq) (*resp.GetTrafficSeriesResp, error) {
	who := callerOf(c)
	from, hours, err := seriesRange(r.Hours, r.From, r.To, time.Now())
	if err != nil {
		return nil, err
	}
	f := seriesFilter{From: from, To: from.Add(time.Duration(hours) * time.Hour), RuleID: r.RuleId, NodeID: r.NodeId}
	if !who.superAdmin() {
		f.UserID = who.UserID
		if r.RuleId != 0 {
			if err := checkRuleOwner(ctx, who, r.RuleId); err != nil {
				return nil, err
			}
		}
	}
	if hours == 0 {
		return &resp.GetTrafficSeriesResp{Points: []resp.TrafficPoint{}}, nil
	}
	rows, err := querySeries(ctx, f)
	if err != nil {
		return nil, err
	}
	return &resp.GetTrafficSeriesResp{Points: fillSeries(rows, from, hours)}, nil
}

func checkRuleOwner(ctx context.Context, who caller, ruleID int64) error {
	_, err := dal.Rule.WithContext(ctx).Where(dal.Rule.ID.Eq(ruleID), dal.Rule.UserID.Eq(who.UserID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return permissionDenyError
	}
	return err
}

func listRuleStats(ctx context.Context, c *app.RequestContext, r *req.ListRuleStatsReq) (*resp.ListRuleStatsResp, error) {
	who := callerOf(c)
	// 时间段：默认模式保持原起点算法（hourOf(now - hours)，不设上界）；From / To 模式同 GetTrafficSeries（spec 0015）
	now := time.Now()
	from, to := hourOf(now.Add(-time.Duration(hoursOf(r.Hours))*time.Hour)), time.Time{}
	if r.From != 0 || r.To != 0 {
		start, n, err := seriesRange(r.Hours, r.From, r.To, now)
		if err != nil {
			return nil, err
		}
		from, to = start, start.Add(time.Duration(n)*time.Hour)
	}
	q := dal.Rule.WithContext(ctx).Select(dal.Rule.ID)
	if !who.superAdmin() {
		q = q.Where(dal.Rule.UserID.Eq(who.UserID))
	}
	if r.NodeId != 0 {
		q = q.Where(dal.Rule.NodeID.Eq(r.NodeId))
	}
	var ids []int64
	if err := q.Scan(&ids); err != nil {
		return nil, err
	}
	out := &resp.ListRuleStatsResp{Rules: []resp.RuleStatsVO{}}
	if len(ids) == 0 {
		return out, nil
	}
	sums, err := queryRuleSums(ctx, ids, from, to)
	if err != nil {
		return nil, err
	}
	status, err := queryRuleStatus(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		vo := sums[id]
		vo.RuleId = id
		if s, ok := status[id]; ok {
			vo.ActiveConns, vo.UDPSessions, vo.UpRate, vo.DownRate = s.ActiveConns, s.UDPSessions, s.UpRate, s.DownRate
			at := s.UpdatedAt
			vo.UpdatedAt = &at
		}
		out.Rules = append(out.Rules, vo)
	}
	return out, nil
}

func listNodeStatus(ctx context.Context, c *app.RequestContext, _ *req.EmptyReq) (*resp.ListNodeStatusResp, error) {
	ids, err := visibleNodeIDs(ctx, callerOf(c))
	if err != nil {
		return nil, err
	}
	out := &resp.ListNodeStatusResp{Nodes: []resp.NodeStatusVO{}}
	reported, err := reportedNodeStatus(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out.Nodes = append(out.Nodes, reported[id])
	}
	return out, nil
}

// reportedNodeStatus 返回节点按上报数据（node_status）得出的状态；从未上报的节点为 unknown。
func reportedNodeStatus(ctx context.Context, ids []int64) (map[int64]resp.NodeStatusVO, error) {
	out := make(map[int64]resp.NodeStatusVO, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := queryNodeStatus(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, id := range ids {
		vo := resp.NodeStatusVO{NodeId: id, Status: nodeStatusOf(nil, now), Source: sourceReport}
		if s, ok := rows[id]; ok {
			vo = s.vo(now)
		}
		out[id] = vo
	}
	return out, nil
}

// visibleNodeIDs 返回调用者可见的节点（与 ListNodes 默认场景一致）：超管全部，其他人为本人或本角色被授权的节点。
func visibleNodeIDs(ctx context.Context, who caller) ([]int64, error) {
	var ids []int64
	if who.superAdmin() {
		err := dal.Node.WithContext(ctx).Select(dal.Node.ID).Scan(&ids)
		return ids, err
	}
	var mapped []int64
	if err := dal.UserRoleNodeMapping.WithContext(ctx).Select(dal.UserRoleNodeMapping.NodeID).
		Where(dal.UserRoleNodeMapping.UserID.Eq(who.UserID)).
		Or(dal.UserRoleNodeMapping.RoleCode.Eq(who.Role)).Scan(&mapped); err != nil {
		return nil, err
	}
	if len(mapped) == 0 {
		return nil, nil
	}
	// 去掉已删除的节点
	err := dal.Node.WithContext(ctx).Select(dal.Node.ID).Where(dal.Node.ID.In(mapped...)).Scan(&ids)
	return ids, err
}
