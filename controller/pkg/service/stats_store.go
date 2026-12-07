package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 统计表（spec 0011，DDL 见 model/stats.go）的读写。这些表不经 gorm gen，用原生 SQL。

const (
	hourlyRetention = 90 * 24 * time.Hour
	batchRetention  = 2 * 24 * time.Hour
)

// saveStats 在一个事务里落库一批统计。batchID 非空时先登记批次，已处理过则返回 dup = true 且不再写入。
// sys 为 nil 表示旧接口上报：只刷新节点的 last_report_at。
func saveStats(ctx context.Context, nodeID int64, batchID string, w statsWrites, day time.Time, sys *req.NodeSysStats, now time.Time) (dup bool, err error) {
	err = model.GetDb().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if batchID != "" {
			res := tx.Exec("INSERT IGNORE INTO stats_batches (node_id, batch_id, created_at) VALUES (?, ?, ?)", nodeID, batchID, now)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				dup = true
				return nil
			}
		}
		for id, billed := range w.RuleTraffic {
			if err := tx.Exec("UPDATE rules SET traffic = traffic + ? WHERE id = ?", billed, id).Error; err != nil {
				return err
			}
		}
		if err := upsertHourly(tx, w.Hourly); err != nil {
			return err
		}
		if err := upsertUserDaily(tx, w.UserDaily, day, now); err != nil {
			return err
		}
		if planUsageReady.Load() {
			if err := addPeriodUsed(tx, w.UserDaily); err != nil {
				return err
			}
		}
		if err := upsertRuleStatus(tx, w.Status, now); err != nil {
			return err
		}
		return upsertNodeStatus(tx, nodeID, w, sys, now)
	})
	return dup, err
}

// placeholders 生成 n 行、每行 cols 个占位符的 VALUES 列表。
func placeholders(n, cols int) string {
	row := "(" + strings.TrimSuffix(strings.Repeat("?, ", cols), ", ") + ")"
	return strings.TrimSuffix(strings.Repeat(row+", ", n), ", ")
}

func upsertHourly(tx *gorm.DB, rows []hourlyRow) error {
	if len(rows) == 0 {
		return nil
	}
	exit := exitNodeReady.Load()
	return tx.Exec(hourlyUpsertSQL(len(rows), exit), hourlyArgs(rows, exit)...).Error
}

// hourlyUpsertSQL 生成 n 行小时统计的 upsert。exit 为 false（exit_node_id 列缺失，spec 0017 R5）时不写出口列，计费照常；
// 同一规则同一小时内改了隧道时，出口取最后一次上报的值（整小时归到新出口）。列顺序须与 hourlyArgs 一致。
func hourlyUpsertSQL(n int, exit bool) string {
	cols, exitCol, exitUpdate, nCols := "rule_id, hour, node_id, ", "", "", 13
	if exit {
		exitCol, exitUpdate, nCols = "exit_node_id, ", " exit_node_id = VALUES(exit_node_id),", 14
	}
	return `INSERT INTO rule_traffic_hourly
  (` + cols + exitCol + `user_id, up_bytes, down_bytes, raw_bytes, billed_bytes, conns, dial_ok, dial_fails, dial_millis, peak_conns)
VALUES ` + placeholders(n, nCols) + `
ON DUPLICATE KEY UPDATE
  node_id = VALUES(node_id),` + exitUpdate + ` user_id = VALUES(user_id),
  up_bytes = up_bytes + VALUES(up_bytes), down_bytes = down_bytes + VALUES(down_bytes),
  raw_bytes = raw_bytes + VALUES(raw_bytes), billed_bytes = billed_bytes + VALUES(billed_bytes),
  conns = conns + VALUES(conns), dial_ok = dial_ok + VALUES(dial_ok), dial_fails = dial_fails + VALUES(dial_fails),
  dial_millis = dial_millis + VALUES(dial_millis), peak_conns = GREATEST(peak_conns, VALUES(peak_conns))`
}

func hourlyArgs(rows []hourlyRow, exit bool) []any {
	args := make([]any, 0, len(rows)*14)
	for _, r := range rows {
		args = append(args, r.RuleID, r.Hour, r.NodeID)
		if exit {
			args = append(args, r.ExitNodeID)
		}
		args = append(args, r.UserID, r.Up, r.Down, r.Raw, r.Billed, r.Conns, r.DialOK, r.DialFails, r.DialMillis, r.PeakConns)
	}
	return args
}

// upsertUserDaily 累加用户当天的计费流量。插入与累加用的都是计费值（修复旧实现首次插入写原始流量的问题）。
func upsertUserDaily(tx *gorm.DB, daily map[int32]int64, day, now time.Time) error {
	if len(daily) == 0 {
		return nil
	}
	args := make([]any, 0, len(daily)*5)
	for _, uid := range slices.Sorted(maps.Keys(daily)) { // 固定加锁顺序，避免不同节点的并发批次死锁
		args = append(args, day, uid, daily[uid], now, now)
	}
	sql := `INSERT INTO user_daily_traffic (date, user_id, total_traffic, created_at, updated_at)
VALUES ` + placeholders(len(daily), 5) + `
ON DUPLICATE KEY UPDATE total_traffic = total_traffic + VALUES(total_traffic), updated_at = VALUES(updated_at)`
	return tx.Exec(sql, args...).Error
}

// addPeriodUsed 把用户的计费流量累加到当前套餐周期的已用（spec 0013）。按用户 ID 顺序更新，避免并发批次死锁。
func addPeriodUsed(tx *gorm.DB, daily map[int32]int64) error {
	for _, uid := range slices.Sorted(maps.Keys(daily)) {
		if err := tx.Exec("UPDATE `user` SET period_used = period_used + ? WHERE id = ?", daily[uid], uid).Error; err != nil {
			return err
		}
	}
	return nil
}

func upsertRuleStatus(tx *gorm.DB, rows []ruleStatusRow, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	args := make([]any, 0, len(rows)*7)
	for _, r := range rows {
		args = append(args, r.RuleID, r.NodeID, r.ActiveConns, r.UDPSessions, r.UpRate, r.DownRate, now)
	}
	sql := `INSERT INTO rule_status (rule_id, node_id, active_conns, udp_sessions, up_rate, down_rate, updated_at)
VALUES ` + placeholders(len(rows), 7) + `
ON DUPLICATE KEY UPDATE node_id = VALUES(node_id), active_conns = VALUES(active_conns), udp_sessions = VALUES(udp_sessions),
  up_rate = VALUES(up_rate), down_rate = VALUES(down_rate), updated_at = VALUES(updated_at)`
	return tx.Exec(sql, args...).Error
}

type nodeStatusRow struct {
	NodeID       int64
	LastReportAt *time.Time
	LastFullAt   *time.Time
	AgentUptime  int64
	Cpus         int
	CpuPercent   float64
	Load1        float64
	MemTotal     int64
	MemUsed      int64
	NetRx        int64
	NetTx        int64
	RxRate       int64
	TxRate       int64
	ActiveConns  int64
	UdpSessions  int64
	Goroutines   int
}

func (s nodeStatusRow) vo(now time.Time) resp.NodeStatusVO {
	return resp.NodeStatusVO{
		NodeId: s.NodeID, Status: nodeStatusOf(s.LastFullAt, now), LastReportAt: s.LastReportAt,
		AgentUptime: s.AgentUptime, CPUs: s.Cpus, CPUPercent: s.CpuPercent, Load1: s.Load1,
		MemTotal: s.MemTotal, MemUsed: s.MemUsed, RxRate: s.RxRate, TxRate: s.TxRate,
		ActiveConns: s.ActiveConns, UDPSessions: s.UdpSessions, Goroutines: s.Goroutines, Source: sourceReport,
	}
}

func upsertNodeStatus(tx *gorm.DB, nodeID int64, w statsWrites, sys *req.NodeSysStats, now time.Time) error {
	if sys == nil {
		return tx.Exec(`INSERT INTO node_status (node_id, last_report_at) VALUES (?, ?)
ON DUPLICATE KEY UPDATE last_report_at = VALUES(last_report_at)`, nodeID, now).Error
	}
	var prev nodeStatusRow
	if err := tx.Raw("SELECT * FROM node_status WHERE node_id = ? FOR UPDATE", nodeID).Scan(&prev).Error; err != nil {
		return err
	}
	rxRate, txRate := nodeRates(prev.NetRx, prev.NetTx, prev.LastFullAt, sys.NetRx, sys.NetTx, now)
	return tx.Exec(`INSERT INTO node_status (node_id, last_report_at, last_full_at, agent_uptime, cpus, cpu_percent, load1,
  mem_total, mem_used, net_rx, net_tx, rx_rate, tx_rate, active_conns, udp_sessions, goroutines)
VALUES `+placeholders(1, 16)+`
ON DUPLICATE KEY UPDATE last_report_at = VALUES(last_report_at), last_full_at = VALUES(last_full_at),
  agent_uptime = VALUES(agent_uptime), cpus = VALUES(cpus), cpu_percent = VALUES(cpu_percent), load1 = VALUES(load1),
  mem_total = VALUES(mem_total), mem_used = VALUES(mem_used), net_rx = VALUES(net_rx), net_tx = VALUES(net_tx),
  rx_rate = VALUES(rx_rate), tx_rate = VALUES(tx_rate), active_conns = VALUES(active_conns),
  udp_sessions = VALUES(udp_sessions), goroutines = VALUES(goroutines)`,
		nodeID, now, now, sys.Uptime, sys.CPUs, sys.CPUPercent, sys.Load1, sys.MemTotal, sys.MemUsed,
		sys.NetRx, sys.NetTx, rxRate, txRate, w.ActiveConns, w.UDPSessions, sys.Goroutines).Error
}

// ---- 查询 ----

type seriesFilter struct {
	From      time.Time
	To        time.Time // 不含；零值表示不限
	RuleID    int64
	NodeID    int64 // 入口节点
	MachineID int64 // 入口或出口为该节点（spec 0017）
	UserID    int32 // 非 0 时只看该用户的规则
}

// where 生成过滤条件（不含 WHERE 关键字）与参数。
func (f seriesFilter) where() (string, []any) {
	where, args := []string{"hour >= ?"}, []any{f.From}
	if !f.To.IsZero() {
		where, args = append(where, "hour < ?"), append(args, f.To)
	}
	if f.RuleID != 0 {
		where, args = append(where, "rule_id = ?"), append(args, f.RuleID)
	}
	if f.NodeID != 0 {
		where, args = append(where, "node_id = ?"), append(args, f.NodeID)
	}
	if f.MachineID != 0 {
		where, args = append(where, "(node_id = ? OR exit_node_id = ?)"), append(args, f.MachineID, f.MachineID)
	}
	if f.UserID != 0 {
		where, args = append(where, "user_id = ?"), append(args, f.UserID)
	}
	return strings.Join(where, " AND "), args
}

type sumRow struct {
	Hour       time.Time
	RuleID     int64
	Up         int64
	Down       int64
	Raw        int64
	Billed     int64
	Conns      int64
	DialOK     int64 `gorm:"column:dial_ok"`
	DialFails  int64
	DialMillis int64
	PeakConns  int64
}

const sumColumns = `SUM(up_bytes) AS up, SUM(down_bytes) AS down, SUM(raw_bytes) AS raw, SUM(billed_bytes) AS billed,
  SUM(conns) AS conns, SUM(dial_ok) AS dial_ok, SUM(dial_fails) AS dial_fails, SUM(dial_millis) AS dial_millis,
  MAX(peak_conns) AS peak_conns`

func querySeries(ctx context.Context, f seriesFilter) ([]resp.TrafficPoint, error) {
	where, args := f.where()
	var rows []sumRow
	sql := fmt.Sprintf("SELECT hour, %s FROM rule_traffic_hourly WHERE %s GROUP BY hour", sumColumns, where)
	if err := model.GetDb().WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]resp.TrafficPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, resp.TrafficPoint{
			Time: r.Hour, Up: r.Up, Down: r.Down, Raw: r.Raw, Billed: r.Billed, Conns: r.Conns,
			DialFails: r.DialFails, AvgDialMs: avgDialMs(r.DialOK, r.DialMillis),
		})
	}
	return out, nil
}

// queryRuleSums 汇总各规则在 [from, to) 的小时数据；to 为零值表示不限。
func queryRuleSums(ctx context.Context, ruleIDs []int64, from, to time.Time) (map[int64]resp.RuleStatsVO, error) {
	where, args := "hour >= ?", []any{from}
	if !to.IsZero() {
		where, args = where+" AND hour < ?", append(args, to)
	}
	var rows []sumRow
	sql := fmt.Sprintf("SELECT rule_id, %s FROM rule_traffic_hourly WHERE %s AND rule_id IN ? GROUP BY rule_id", sumColumns, where)
	if err := model.GetDb().WithContext(ctx).Raw(sql, append(args, ruleIDs)...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]resp.RuleStatsVO, len(rows))
	for _, r := range rows {
		out[r.RuleID] = resp.RuleStatsVO{
			RuleId: r.RuleID, Up: r.Up, Down: r.Down, Raw: r.Raw, Billed: r.Billed, Conns: r.Conns,
			DialFails: r.DialFails, AvgDialMs: avgDialMs(r.DialOK, r.DialMillis), PeakConns: r.PeakConns,
		}
	}
	return out, nil
}

type ruleStatusRec struct {
	RuleID      int64
	ActiveConns int64
	UdpSessions int64
	UpRate      int64
	DownRate    int64
	UpdatedAt   time.Time
}

type ruleStatus struct {
	ActiveConns, UDPSessions, UpRate, DownRate int64
	UpdatedAt                                  time.Time
}

func queryRuleStatus(ctx context.Context, ruleIDs []int64) (map[int64]ruleStatus, error) {
	var rows []ruleStatusRec
	if err := model.GetDb().WithContext(ctx).Raw("SELECT * FROM rule_status WHERE rule_id IN ?", ruleIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]ruleStatus, len(rows))
	for _, r := range rows {
		out[r.RuleID] = ruleStatus{ActiveConns: r.ActiveConns, UDPSessions: r.UdpSessions, UpRate: r.UpRate, DownRate: r.DownRate, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}

func queryNodeStatus(ctx context.Context, nodeIDs []int64) (map[int64]nodeStatusRow, error) {
	var rows []nodeStatusRow
	if err := model.GetDb().WithContext(ctx).Raw("SELECT * FROM node_status WHERE node_id IN ?", nodeIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]nodeStatusRow, len(rows))
	for _, r := range rows {
		out[r.NodeID] = r
	}
	return out, nil
}

// cleanupStats 删除过期的小时统计与去重批次，以及已删除规则的实时状态。分批删除，避免长事务锁表。
func cleanupStats(ctx context.Context, now time.Time) error {
	db := model.GetDb().WithContext(ctx)
	batches := []struct {
		sql string
		arg any
	}{
		{"DELETE FROM rule_traffic_hourly WHERE hour < ? LIMIT 5000", now.Add(-hourlyRetention)},
		{"DELETE FROM stats_batches WHERE created_at < ? LIMIT 5000", now.Add(-batchRetention)},
	}
	for _, b := range batches {
		for {
			res := db.Exec(b.sql, b.arg)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected < 5000 {
				break
			}
		}
	}
	return db.Exec(`DELETE FROM rule_status WHERE rule_id NOT IN (SELECT id FROM rules WHERE deleted_at IS NULL)`).Error
}
