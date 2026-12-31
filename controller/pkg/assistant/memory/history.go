// Package memory turns prior verified observations into short, non-authoritative context.
package memory

import (
	"fmt"
	"time"

	ctxbuild "github.com/Mr-LvGJ/stander/pkg/assistant/context"
)

type Observation struct {
	Kind, Text string
	CreatedAt  time.Time
}

func Summarize(rows []Observation) []string {
	seen := map[string]bool{}
	var out []string
	for _, row := range rows {
		switch row.Kind {
		case "rule", "node", "traffic":
		default:
			continue
		}
		if seen[row.Kind] {
			continue
		}
		seen[row.Kind] = true
		out = append(out, fmt.Sprintf("历史 %s %s", row.CreatedAt.Format(time.RFC3339), ctxbuild.Clip(row.Text, 100)))
	}
	return out
}
