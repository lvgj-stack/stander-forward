package model

import (
	"os"
	"strings"
	"testing"
)

// db_init.sql 里的入口可选出口表 DDL 须与启动时执行的一致（spec 0020）。
func TestNodeExitTablesInDBInit(t *testing.T) {
	b, err := os.ReadFile("../../scripts/db_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), nodeAllowedExitsSQL) {
		t.Fatalf("scripts/db_init.sql missing or differs:\n%s", nodeAllowedExitsSQL)
	}
}
