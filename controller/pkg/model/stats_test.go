package model

import (
	"os"
	"strings"
	"testing"
)

// db_init.sql 里的统计表 DDL 须与启动时执行的一致。
func TestStatsTablesInDBInit(t *testing.T) {
	b, err := os.ReadFile("../../scripts/db_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range statsTablesSQL {
		if !strings.Contains(string(b), ddl) {
			t.Fatalf("scripts/db_init.sql missing or differs:\n%s", ddl)
		}
	}
}

// 启动时的加列必须是纯 INSTANT 语句：混入加索引会让 MySQL 重建整张表，大表启动超时（spec 0017）。
func TestAddExitNodeColumnIsInstant(t *testing.T) {
	if !strings.HasSuffix(addExitNodeColumn, "ALGORITHM = INSTANT") || strings.Contains(addExitNodeColumn, "KEY") {
		t.Fatalf("addExitNodeColumn must be a single INSTANT ADD COLUMN: %s", addExitNodeColumn)
	}
	if !strings.Contains(statsTablesSQL[0], "exit_node_id BIGINT") || !strings.Contains(statsTablesSQL[0], "idx_rth_exit_hour (exit_node_id, hour)") {
		t.Fatal("new databases must create exit_node_id and its index directly")
	}
}
