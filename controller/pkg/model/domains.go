package model

import "gorm.io/gorm"

// EnsureDomainTable 为老库补齐域名登记表，DDL 与 scripts/db_init.sql 同步。
func EnsureDomainTable(db *gorm.DB) error {
	return db.Exec(`CREATE TABLE IF NOT EXISTS domains (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  name       VARCHAR(253) CHARACTER SET ascii NOT NULL,
  remark     VARCHAR(255) NOT NULL DEFAULT '',
  zone_id    VARCHAR(32) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL,
  UNIQUE KEY uk_domains_name (name)
) DEFAULT CHARSET = utf8mb4`).Error
}
