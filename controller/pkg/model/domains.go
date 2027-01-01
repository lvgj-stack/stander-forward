package model

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

var ruleDomainColumns = []struct {
	column string
	ddl    string
}{
	{"edge_id", "ALTER TABLE rule_domains ADD COLUMN edge_id VARCHAR(32) NOT NULL DEFAULT ''"},
	{"preset", "ALTER TABLE rule_domains ADD COLUMN preset VARCHAR(24) NOT NULL DEFAULT ''"},
	{"origin_cert", "ALTER TABLE rule_domains ADD COLUMN origin_cert VARCHAR(64) NOT NULL DEFAULT ''"},
}

// EnsureRuleDomains 为老库补齐绑定表及 spec 0033 增量列。先落库再提交外部变更，重启后可继续。
func EnsureRuleDomains(db *gorm.DB) error {
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS rule_domains (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  rule_id     BIGINT UNSIGNED NOT NULL,
  domain_id   BIGINT UNSIGNED NOT NULL,
  node_id     BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(253) CHARACTER SET ascii NOT NULL,
  mode        VARCHAR(8) NOT NULL,
  address     VARCHAR(45) NOT NULL,
  target      VARCHAR(64) NOT NULL,
  record_id   VARCHAR(32) NOT NULL DEFAULT '',
  owner       VARCHAR(36) NOT NULL DEFAULT '',
  state       VARCHAR(16) NOT NULL,
  edge_id     VARCHAR(32) NOT NULL DEFAULT '',
  preset      VARCHAR(24) NOT NULL DEFAULT '',
  origin_cert VARCHAR(64) NOT NULL DEFAULT '',
  created_at  DATETIME(3) NOT NULL,
  UNIQUE KEY uk_rule_domains_name (name),
  KEY idx_rule_domains_rule (rule_id),
  KEY idx_rule_domains_node (node_id),
  KEY idx_rule_domains_domain (domain_id)
) DEFAULT CHARSET = utf8mb4`).Error; err != nil {
		return err
	}
	var errs []error
	for _, col := range ruleDomainColumns {
		if db.Migrator().HasColumn(&entity.RuleDomain{}, col.column) {
			continue
		}
		if err := db.Exec(col.ddl).Error; err != nil && !isDuplicateColumn(err) {
			errs = append(errs, fmt.Errorf("add column rule_domains.%s: %w", col.column, err))
		}
	}
	return errors.Join(errs...)
}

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
