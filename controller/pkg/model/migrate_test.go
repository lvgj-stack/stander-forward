package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestIsDuplicateColumn(t *testing.T) {
	dup := &mysql.MySQLError{Number: 1060, Message: "Duplicate column name 'agent_version'"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"duplicate column", dup, true},
		{"wrapped duplicate column", fmt.Errorf("exec: %w", dup), true},
		{"other mysql error", &mysql.MySQLError{Number: 1142, Message: "ALTER command denied"}, false},
		{"plain error", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		if got := isDuplicateColumn(c.err); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
