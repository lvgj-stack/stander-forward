package model

import (
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

// 增量列的标识（"表.列"），Migrate 返回本次新加的列时使用。
const (
	ColAgentVersion = "nodes.agent_version" // spec 0008
	ColPeriodUsed   = "user.period_used"    // spec 0013
	ColRulePaused   = "rules.paused"        // spec 0021
)

// columnMigration 是一个增量列：model 对应的表上没有 column 列时执行 ddl。
type columnMigration struct {
	name   string
	model  any
	column string
	ddl    string
}

var columnMigrations = []columnMigration{
	{ColAgentVersion, &entity.Node{}, "agent_version", "ALTER TABLE nodes ADD COLUMN agent_version VARCHAR(64) NULL"},
	{ColPeriodUsed, &entity.User{}, "period_used",
		"ALTER TABLE `user` ADD COLUMN period_used BIGINT NOT NULL DEFAULT 0 COMMENT '当前流量周期已用计费流量（字节）'"},
	{ColRulePaused, &entity.Rule{}, "paused",
		"ALTER TABLE rules ADD COLUMN paused TINYINT(1) NOT NULL DEFAULT 0 COMMENT '已暂停：agent 上不监听，注册时不下发'"},
}

// erDupFieldName 是 MySQL 的 Duplicate column name 错误码。
const erDupFieldName = 1060

// Migrate 补齐控制面依赖的增量列，返回本副本新加的列（见 Col* 常量）。不用 AutoMigrate：多副本并发会冲突，而且它会去改其他列。
// 多个副本同时加列时，后到的会收到 Duplicate column，视为成功但不算本副本新加的。某一列失败不影响其他列，错误合并返回。
func Migrate(db *gorm.DB) (added []string, err error) {
	var errs []error
	for _, m := range columnMigrations {
		if db.Migrator().HasColumn(m.model, m.column) {
			continue
		}
		if err := db.Exec(m.ddl).Error; err != nil {
			if !isDuplicateColumn(err) {
				errs = append(errs, fmt.Errorf("add column %s: %w", m.name, err))
			}
			continue
		}
		added = append(added, m.name)
	}
	return added, errors.Join(errs...)
}

// HasPeriodUsed 报告 user.period_used 列是否存在（套餐用量计量依赖它，spec 0013）。
func HasPeriodUsed(db *gorm.DB) bool {
	return db.Migrator().HasColumn(&entity.User{}, "period_used")
}

func isDuplicateColumn(err error) bool {
	return isMySQLError(err, erDupFieldName)
}

func isMySQLError(err error, number uint16) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == number
}
