package model

import (
	"fmt"

	"gorm.io/gorm"
)

// statsTablesSQL 是流量统计与运行指标表（spec 0011）。不经 gorm gen，存取代码在 service/stats_store.go。
// 控制面启动时 CREATE TABLE IF NOT EXISTS；此处 DDL 须与 scripts/db_init.sql 保持一致。
var statsTablesSQL = []string{
	// 规则按小时的流量 / 连接统计。raw_bytes 为上下行合计；旧版 agent 上报的数据只有 raw_bytes。
	`CREATE TABLE IF NOT EXISTS rule_traffic_hourly (
  rule_id      BIGINT   NOT NULL,
  hour         DATETIME NOT NULL,
  node_id      BIGINT   NOT NULL,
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
  KEY idx_rth_node_hour (node_id, hour)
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

// EnsureStatsTables 创建统计表。不用 AutoMigrate：多副本并发会冲突；IF NOT EXISTS 可重复执行。
func EnsureStatsTables(db *gorm.DB) error {
	for _, ddl := range statsTablesSQL {
		if err := db.Exec(ddl).Error; err != nil {
			return fmt.Errorf("create stats table: %w", err)
		}
	}
	return nil
}
