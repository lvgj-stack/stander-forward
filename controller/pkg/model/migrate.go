package model

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

// addAgentVersionSQL 给 nodes 加 agent 版本列（spec 0008）。
const addAgentVersionSQL = "ALTER TABLE nodes ADD COLUMN agent_version VARCHAR(64) NULL"

// erDupFieldName 是 MySQL 的 Duplicate column name 错误码。
const erDupFieldName = 1060

// Migrate 补齐控制面依赖的增量列。不用 AutoMigrate：多副本并发会冲突，而且它会去改其他列。
// 多个副本同时加列时，后到的会收到 Duplicate column，视为成功。
func Migrate(db *gorm.DB) error {
	if db.Migrator().HasColumn(&entity.Node{}, "agent_version") {
		return nil
	}
	if err := db.Exec(addAgentVersionSQL).Error; err != nil && !isDuplicateColumn(err) {
		return err
	}
	return nil
}

func isDuplicateColumn(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == erDupFieldName
}
