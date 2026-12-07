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
