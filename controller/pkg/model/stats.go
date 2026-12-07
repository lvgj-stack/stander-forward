package model

import (
	"fmt"

	"gorm.io/gorm"
)

// statsTablesSQL 是流量统计与运行指标表（spec 0011）。不经 gorm gen，存取代码在 service/stats_store.go。
// 控制面启动时 CREATE TABLE IF NOT EXISTS；此处 DDL 须与 scripts/db_init.sql 保持一致。
var statsTablesSQL = []string{
	// 规则按小时的流量 / 连接统计。raw_bytes 为上下行合计；旧版 agent 上报的数据只有 raw_bytes。
	// node_id 为入口节点，exit_node_id 为出口节点（隧道所在节点，直连为 0，spec 0017）。
	`CREATE TABLE IF NOT EXISTS rule_traffic_hourly (
  rule_id      BIGINT   NOT NULL,
  hour         DATETIME NOT NULL,
  node_id      BIGINT   NOT NULL,
  exit_node_id BIGINT   NOT NULL DEFAULT 0 COMMENT '出口节点（隧道所在节点），直连为 0',
  user_id      INT      NOT NULL DEFAULT 0,
  up_bytes     BIGINT   NOT NULL DEFAULT 0,
  down_bytes   BIGINT   NOT NULL DEFAULT 0,
  raw_bytes    BIGINT   NOT NULL DEFAULT 0,
  billed_bytes BIGINT   NOT NULL DEFAULT 0,
  conns        BIGINT   NOT NULL DEFAULT 0,
  dial_ok      BIGINT   NOT NULL DEFAULT 0,
  dial_fails   BIGINT   NOT NULL DEFAULT 0,
  dial_millis  BIGINT   NOT NULL DEFAULT 0,
  peak_conns   BIGINT   NOT NULL DEFAULT 0,
  PRIMARY KEY (rule_id, hour),
  KEY idx_rth_hour (hour),
  KEY idx_rth_user_hour (user_id, hour),
  KEY idx_rth_node_hour (node_id, hour),
  KEY idx_rth_exit_hour (exit_node_id, hour)
) DEFAULT CHARSET = utf8mb4`,
	// 规则实时状态（最近一次完整上报）
	`CREATE TABLE IF NOT EXISTS rule_status (
  rule_id      BIGINT      NOT NULL PRIMARY KEY,
  node_id      BIGINT      NOT NULL,
  active_conns BIGINT      NOT NULL DEFAULT 0,
  udp_sessions BIGINT      NOT NULL DEFAULT 0,
  up_rate      BIGINT      NOT NULL DEFAULT 0,
  down_rate    BIGINT      NOT NULL DEFAULT 0,
  updated_at   DATETIME(3) NOT NULL
) DEFAULT CHARSET = utf8mb4`,
	// 节点在线状态与运行指标。last_full_at 只由 ReportStats 更新（旧版 agent 只更新 last_report_at）。
	`CREATE TABLE IF NOT EXISTS node_status (
  node_id        BIGINT      NOT NULL PRIMARY KEY,
  last_report_at DATETIME(3) NULL,
  last_full_at   DATETIME(3) NULL,
  agent_uptime   BIGINT      NOT NULL DEFAULT 0,
  cpus           INT         NOT NULL DEFAULT 0,
  cpu_percent    DOUBLE      NOT NULL DEFAULT 0,
  load1          DOUBLE      NOT NULL DEFAULT 0,
  mem_total      BIGINT      NOT NULL DEFAULT 0,
  mem_used       BIGINT      NOT NULL DEFAULT 0,
  net_rx         BIGINT      NOT NULL DEFAULT 0,
  net_tx         BIGINT      NOT NULL DEFAULT 0,
  rx_rate        BIGINT      NOT NULL DEFAULT 0,
  tx_rate        BIGINT      NOT NULL DEFAULT 0,
  active_conns   BIGINT      NOT NULL DEFAULT 0,
  udp_sessions   BIGINT      NOT NULL DEFAULT 0,
  goroutines     INT         NOT NULL DEFAULT 0
) DEFAULT CHARSET = utf8mb4`,
	// 已处理的上报批次，用于去重（保留 2 天）
	`CREATE TABLE IF NOT EXISTS stats_batches (
  node_id    BIGINT      NOT NULL,
  batch_id   VARCHAR(64) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (node_id, batch_id),
  KEY idx_sb_created_at (created_at)
) DEFAULT CHARSET = utf8mb4`,
}

// 出口节点列（spec 0017）。已有库分两步：启动时 INSTANT 加列（只改元数据，与表大小无关），
// 索引由 EnsureExitNodeIndex 在后台在线建立——两者写在同一条 ALTER 里会让 MySQL 放弃 INSTANT 而重建整张表，
// 表大时启动超时被 liveness 探测杀掉。不支持 INSTANT 的 MySQL 会直接报错（按缺列降级），不会退化成重建表。
const (
	hourlyTable       = "rule_traffic_hourly"
	exitNodeColumn    = "exit_node_id"
	addExitNodeColumn = "ALTER TABLE rule_traffic_hourly ADD COLUMN exit_node_id BIGINT NOT NULL DEFAULT 0 " +
		"COMMENT '出口节点（隧道所在节点），直连为 0', ALGORITHM = INSTANT"
	addExitNodeIndex = "ALTER TABLE rule_traffic_hourly ADD KEY idx_rth_exit_hour (exit_node_id, hour)"
)

// erDupKeyName 是 MySQL 的 Duplicate key name 错误码。
const erDupKeyName = 1061

// StatsSchema 是统计表增量列的状态。
type StatsSchema struct {
	ExitNodeReady bool // rule_traffic_hourly.exit_node_id 可用
	ExitNodeAdded bool // 该列是本副本刚加上的：需要建索引并回填历史数据
}

// EnsureStatsTables 创建统计表并补齐增量列。不用 AutoMigrate：多副本并发会冲突；IF NOT EXISTS 可重复执行。
// 建表失败时返回错误；补列失败时 ExitNodeReady 为 false 并返回错误（统计照常落库，只是不记出口）。
func EnsureStatsTables(db *gorm.DB) (StatsSchema, error) {
	var schema StatsSchema
	for _, ddl := range statsTablesSQL {
		if err := db.Exec(ddl).Error; err != nil {
			return schema, fmt.Errorf("create stats table: %w", err)
		}
	}
	if db.Migrator().HasColumn(hourlyTable, exitNodeColumn) {
		schema.ExitNodeReady = true
		return schema, nil
	}
	if err := db.Exec(addExitNodeColumn).Error; err != nil {
		if !isMySQLError(err, erDupFieldName) { // 多副本并发加列：后到者视为成功，但不算本副本新加
			return schema, fmt.Errorf("add column %s.%s: %w", hourlyTable, exitNodeColumn, err)
		}
		schema.ExitNodeReady = true
		return schema, nil
	}
	schema.ExitNodeReady, schema.ExitNodeAdded = true, true
	return schema, nil
}

// EnsureExitNodeIndex 在线建立出口节点索引（已存在视为成功）。只在本副本新加了 exit_node_id 列时调用，耗时与表大小相关。
func EnsureExitNodeIndex(db *gorm.DB) error {
	if err := db.Exec(addExitNodeIndex).Error; err != nil && !isMySQLError(err, erDupKeyName) {
		return fmt.Errorf("add index idx_rth_exit_hour: %w", err)
	}
	return nil
}
