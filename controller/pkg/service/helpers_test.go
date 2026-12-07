package service

import (
	"testing"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/model/entity"
)

func TestPageOf(t *testing.T) {
	cases := []struct{ no, size, offset, limit int32 }{
		{0, 0, 0, 10},
		{2, 20, 20, 20},
		{-1, 10, -2000, 1000}, // 与历史行为一致：PageNo=-1 时 offset 为负，gorm 视为不设 offset
	}
	for _, c := range cases {
		offset, limit := pageOf(c.no, c.size)
		if offset != int(c.offset) || limit != int(c.limit) {
			t.Errorf("pageOf(%d, %d) = (%d, %d), want (%d, %d)", c.no, c.size, offset, limit, c.offset, c.limit)
		}
	}
}

func TestAddPeriod(t *testing.T) {
	base := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		period  entity.PlanPeriod
		n, days int
		want    time.Time
	}{
		{entity.Month, 1, 0, base.AddDate(0, 1, 0)},
		{entity.Quarter, 1, 0, base.AddDate(0, 3, 0)},
		{entity.HalfYear, -1, -1, base.AddDate(0, -6, -1)},
		{entity.Year, -1, -1, base.AddDate(-1, 0, -1)},
		{entity.PlanPeriod(99), -1, -1, base},
	}
	for _, c := range cases {
		if got := addPeriod(base, c.period, c.n, c.days); !got.Equal(c.want) {
			t.Errorf("addPeriod(%v, %d, %d) = %v, want %v", c.period, c.n, c.days, got, c.want)
		}
	}
}
