// Package contextbuilder builds a bounded projection. Full observations stay in the audit log.
package contextbuilder

import "strings"

type Evidence struct {
	Kind string `json:",omitempty"`
	Seq  int64
	Text string
}

func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Compact keeps every citation and prioritizes the initial snapshot and newest observations.
func Compact(in []Evidence) []Evidence {
	out := append([]Evidence(nil), in...)
	for i := range out {
		limit := min(420, 1600/max(1, len(out)))
		if i > 0 && i < len(out)-3 {
			limit = min(limit, 96)
		}
		out[i].Text = Clip(strings.Join(strings.Fields(out[i].Text), " "), limit)
	}
	return out
}
