package model

import (
	"fmt"

	"gorm.io/gorm"
)

// NodeAllowedExitsTable 是入口可选出口表（spec 0020）。不经 gorm gen，存取代码在 service/node_exits.go。
const NodeAllowedExitsTable = "node_allowed_exits"

// nodeAllowedExitsSQL：某个节点（规则所在的入口）没有行表示不限制，可选全部出口。
// 控制面启动时 CREATE TABLE IF NOT EXISTS；此处 DDL 须与 scripts/db_init.sql 保持一致。
const nodeAllowedExitsSQL = `CREATE TABLE IF NOT EXISTS node_allowed_exits (
  node_id      BIGINT      NOT NULL COMMENT '规则所在节点（入口）',
  exit_node_id BIGINT      NOT NULL COMMENT '允许使用其隧道的出口节点',
  created_at   DATETIME(3) NOT NULL,
  PRIMARY KEY (node_id, exit_node_id),
  KEY idx_nae_exit (exit_node_id)
) DEFAULT CHARSET = utf8mb4`

// EnsureNodeExitTables 创建入口可选出口表（可重复执行）。
func EnsureNodeExitTables(db *gorm.DB) error {
	if err := db.Exec(nodeAllowedExitsSQL).Error; err != nil {
		return fmt.Errorf("create table %s: %w", NodeAllowedExitsTable, err)
	}
	return nil
}

// erNoSuchTable 是 MySQL 的 Table doesn't exist 错误码。
const erNoSuchTable = 1146

// IsTableMissing 报告 err 是否因为表不存在。入口可选出口表建表失败时不可能有任何配置，读取方据此视为不限制。
func IsTableMissing(err error) bool {
	return isMySQLError(err, erNoSuchTable)
}
