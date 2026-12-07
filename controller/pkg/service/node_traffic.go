package service

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/hlog"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/model/dal"
	"github.com/Mr-LvGJ/stander/pkg/model/entity"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 按机器的流量分布（spec 0017）：小时表 rule_traffic_hourly 的 node_id 是入口节点、exit_node_id 是出口节点
// （隧道所在节点，直连为 0）。一台机器的流量 = 作为入口 + 作为出口的规则原始流量，不乘倍率。

var (
	// exitNodeReady 表示 rule_traffic_hourly.exit_node_id 列可用：不可用时落库不写出口、按机器的查询返回错误。
	exitNodeReady atomic.Bool
	// exitNodeBackfill 表示该列是本副本刚加上的：Setup 时在后台建索引并按规则当前隧道回填历史出口。
	exitNodeBackfill bool
)

// ConfigureNodeTraffic 在 Setup 之前由控制面启动流程调用（见 pkg.RunController）。
func ConfigureNodeTraffic(ready, added bool) {
	exitNodeReady.Store(ready)
	exitNodeBackfill = ready && added
	if !ready {
		hlog.Errorf("[stats] column rule_traffic_hourly.exit_node_id is missing, traffic by node is unavailable")
	}
}

// setupNodeTraffic 在本副本新加了 exit_node_id 列时，后台先建索引、再回填历史出口，不阻塞启动。
func setupNodeTraffic(ctx context.Context) {
	if !exitNodeBackfill {
		return
	}
	go func() {
		start := time.Now()
		if err := model.EnsureExitNodeIndex(model.GetDb().WithContext(ctx)); err != nil {
			// 没有索引查询照常可用，只是按出口过滤时走 idx_rth_hour 扫描窗口内的行
			hlog.Errorf("[stats] %v", err)
		} else {
			hlog.Infof("[stats] index idx_rth_exit_hour ready in %s", time.Since(start).Round(time.Millisecond))
		}
		n, err := backfillExitNodes(ctx, time.Now())
		if err != nil {
			hlog.Errorf("[stats] backfill exit node failed after %d rows: %v", n, err)
			return
		}
		hlog.Infof("[stats] backfilled exit node for %d hourly rows in %s", n, time.Since(start).Round(time.Millisecond))
	}()
}

// backfillExitNodeSQL 按规则当前隧道补填出口。原生 SQL 不带 deleted_at 条件：已软删除的规则 / 隧道照样回填；
// 直连规则（chain_id 为 0 / NULL）join 不到隧道，保持 0。
const backfillExitNodeSQL = `UPDATE rule_traffic_hourly h
JOIN rules r ON r.id = h.rule_id
JOIN chains c ON c.id = r.chain_id
SET h.exit_node_id = c.node_id
WHERE h.exit_node_id = 0 AND h.hour >= ? AND h.hour < ?`

// backfillExitNodes 把 exit_node_id = 0 的历史小时行按规则当前隧道补填出口，返回更新的行数。
// 只在本副本新加列时执行一次：中途退出时剩余的行保持 0，不重跑——否则会把「当时直连、后来才挂隧道」的行错算到出口。
// 按自然日分批，避免长时间锁住小时表、与并发的 ReportStats 冲突。
func backfillExitNodes(ctx context.Context, now time.Time) (int64, error) {
	db := model.GetDb().WithContext(ctx)
	var first sql.NullTime
	if err := db.Raw("SELECT MIN(hour) FROM rule_traffic_hourly WHERE exit_node_id = 0").Row().Scan(&first); err != nil {
		return 0, err
	}
	if !first.Valid {
		return 0, nil
	}
	var total int64
	end := hourOf(now).Add(time.Hour)
	for from := dayOf(first.Time); from.Before(end); from = from.AddDate(0, 0, 1) {
		res := db.Exec(backfillExitNodeSQL, from, from.AddDate(0, 0, 1))
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
	}
	return total, nil
}

// ---- 查询 ----

const (
	roleEntry = "entry"
	roleExit  = "exit"
)

var errNodeTrafficUnavailable = errors.New("traffic by node is unavailable: column rule_traffic_hourly.exit_node_id is missing")

// seriesFrom 返回最近 hours 个小时（含当前小时）的起点。列表与详情用同一窗口，节点页的合计与详情一致。
func seriesFrom(now time.Time, hours int) time.Time {
	return hourOf(now).Add(-time.Duration(hours-1) * time.Hour)
}

// nodeTrafficRow 是一台机器作为入口或出口的流量汇总。
type nodeTrafficRow struct {
	NodeID int64
	Role   string
	Up     int64
	Down   int64
	Raw    int64
}

func queryNodeTraffic(ctx context.Context, from time.Time, userID int32) ([]nodeTrafficRow, error) {
	cond, args := "hour >= ?", []any{from}
	if userID != 0 {
		cond, args = cond+" AND user_id = ?", append(args, userID)
	}
	q := fmt.Sprintf(`SELECT node_id, '%[2]s' AS role, SUM(up_bytes) AS up, SUM(down_bytes) AS down, SUM(raw_bytes) AS raw
FROM rule_traffic_hourly WHERE %[1]s GROUP BY node_id
UNION ALL
SELECT exit_node_id, '%[3]s', SUM(up_bytes), SUM(down_bytes), SUM(raw_bytes)
FROM rule_traffic_hourly WHERE %[1]s AND exit_node_id <> 0 GROUP BY exit_node_id`, cond, roleEntry, roleExit)
	var rows []nodeTrafficRow
	err := model.GetDb().WithContext(ctx).Raw(q, append(slices.Clone(args), args...)...).Scan(&rows).Error
	return rows, err
}

// mergeNodeTraffic 把入口 / 出口汇总合并为每台机器一行：只保留可见节点，没有流量的补 0，按 visible 的顺序输出。
func mergeNodeTraffic(rows []nodeTrafficRow, visible []int64) []resp.NodeTrafficVO {
	idx := make(map[int64]int, len(visible))
	out := make([]resp.NodeTrafficVO, len(visible))
	for i, id := range visible {
		idx[id], out[i] = i, resp.NodeTrafficVO{NodeId: id}
	}
	for _, r := range rows {
		i, ok := idx[r.NodeID]
		if !ok {
			continue
		}
		vo := &out[i]
		vo.Up, vo.Down, vo.Raw = vo.Up+r.Up, vo.Down+r.Down, vo.Raw+r.Raw
		if r.Role == roleExit {
			vo.ExitRaw += r.Raw
		} else {
			vo.EntryRaw += r.Raw
		}
	}
	return out
}

func listNodeTraffic(ctx context.Context, c *app.RequestContext, r *req.ListNodeTrafficReq) (*resp.ListNodeTrafficResp, error) {
	if !exitNodeReady.Load() {
		return nil, errNodeTrafficUnavailable
	}
	who := callerOf(c)
	ids, err := visibleNodeIDs(ctx, who)
	if err != nil {
		return nil, err
	}
	out := &resp.ListNodeTrafficResp{Nodes: []resp.NodeTrafficVO{}}
	if len(ids) == 0 {
		return out, nil
	}
	var uid int32
	if !who.superAdmin() {
		uid = who.UserID
	}
	rows, err := queryNodeTraffic(ctx, seriesFrom(time.Now(), hoursOf(r.Hours)), uid)
	if err != nil {
		return nil, err
	}
	out.Nodes = mergeNodeTraffic(rows, ids)
	return out, nil
}

// nodeRuleRow 是某台机器上一条规则的流量汇总。入口节点不可修改，同一规则的 node_id 恒定。
type nodeRuleRow struct {
	RuleID int64
	NodeID int64
	UserID int32
	Up     int64
	Down   int64
	Raw    int64
}

func queryNodeRuleTraffic(ctx context.Context, f seriesFilter) ([]nodeRuleRow, error) {
	where, args := f.where()
	q := `SELECT rule_id, MAX(node_id) AS node_id, MAX(user_id) AS user_id,
  SUM(up_bytes) AS up, SUM(down_bytes) AS down, SUM(raw_bytes) AS raw
FROM rule_traffic_hourly WHERE ` + where + ` GROUP BY rule_id`
	var rows []nodeRuleRow
	err := model.GetDb().WithContext(ctx).Raw(q, args...).Scan(&rows).Error
	return rows, err
}

// nodeRuleBreakdown 组装某台机器的规则拆分：入口为该机器的记 entry，否则 exit；规则 / 用户查不到时名字为空。
// 按 Raw 降序，相同时按规则 ID 升序。
func nodeRuleBreakdown(rows []nodeRuleRow, machineID int64, rules map[int64]*entity.Rule, users map[int32]string) []resp.NodeRuleTrafficVO {
	out := make([]resp.NodeRuleTrafficVO, 0, len(rows))
	for _, r := range rows {
		vo := resp.NodeRuleTrafficVO{RuleId: r.RuleID, UserId: r.UserID, Username: users[r.UserID], Role: roleExit,
			Up: r.Up, Down: r.Down, Raw: r.Raw}
		if r.NodeID == machineID {
			vo.Role = roleEntry
		}
		if rule := rules[r.RuleID]; rule != nil {
			if rule.RuleName != nil {
				vo.RuleName = *rule.RuleName
			}
			vo.Deleted = rule.DeletedAt.Valid
		}
		out = append(out, vo)
	}
	slices.SortFunc(out, func(a, b resp.NodeRuleTrafficVO) int {
		if c := cmp.Compare(b.Raw, a.Raw); c != 0 {
			return c
		}
		return cmp.Compare(a.RuleId, b.RuleId)
	})
	return out
}

func getNodeTraffic(ctx context.Context, c *app.RequestContext, r *req.GetNodeTrafficReq) (*resp.GetNodeTrafficResp, error) {
	if !exitNodeReady.Load() {
		return nil, errNodeTrafficUnavailable
	}
	who := callerOf(c)
	ids, err := visibleNodeIDs(ctx, who)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(ids, r.NodeId) {
		return nil, permissionDenyError
	}
	hours := hoursOf(r.Hours)
	// 入口与出口是同一台机器（隧道建在入口节点上）时，OR 条件下该行只算一次，而 ListNodeTraffic 里入口、出口各算一次；
	// 这种配置不常见，接受两处不一致（spec 0017）。
	f := seriesFilter{From: seriesFrom(time.Now(), hours), MachineID: r.NodeId}
	if !who.superAdmin() {
		f.UserID = who.UserID
	}
	series, err := querySeries(ctx, f)
	if err != nil {
		return nil, err
	}
	points := fillSeries(series, f.From, hours)
	for i := range points {
		points[i].Billed = 0
	}
	rows, err := queryNodeRuleTraffic(ctx, f)
	if err != nil {
		return nil, err
	}
	rules, users, err := ruleAndUserNames(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &resp.GetNodeTrafficResp{Points: points, Rules: nodeRuleBreakdown(rows, r.NodeId, rules, users)}, nil
}

// ruleAndUserNames 取规则（含已删除）与用户名。
func ruleAndUserNames(ctx context.Context, rows []nodeRuleRow) (map[int64]*entity.Rule, map[int32]string, error) {
	rules, users := map[int64]*entity.Rule{}, map[int32]string{}
	if len(rows) == 0 {
		return rules, users, nil
	}
	ruleIDs, userIDs := make([]int64, 0, len(rows)), make([]int32, 0, len(rows))
	for _, r := range rows {
		ruleIDs = append(ruleIDs, r.RuleID)
		if r.UserID != 0 {
			userIDs = append(userIDs, r.UserID)
		}
	}
	list, err := dal.Rule.WithContext(ctx).Unscoped().Where(dal.Rule.ID.In(ruleIDs...)).Find()
	if err != nil {
		return nil, nil, err
	}
	for _, r := range list {
		rules[r.ID] = r
	}
	if len(userIDs) > 0 {
		us, err := dal.User.WithContext(ctx).Where(dal.User.ID.In(slices.Compact(slices.Sorted(slices.Values(userIDs)))...)).Find()
		if err != nil {
			return nil, nil, err
		}
		for _, u := range us {
			if u.ID != nil && u.Username != nil {
				users[*u.ID] = *u.Username
			}
		}
	}
	return rules, users, nil
}
