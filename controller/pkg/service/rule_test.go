package service

import (
	"slices"
	"testing"
)

func TestPageByBilled(t *testing.T) {
	ids := []int64{1, 2, 3, 4, 5}
	billed := map[int64]int64{2: 300, 4: 100, 5: 300} // 1、3 没有流量
	cases := []struct {
		name          string
		asc           bool
		offset, limit int
		want          []int64
	}{
		{name: "desc, ties by id desc", limit: 10, want: []int64{5, 2, 4, 3, 1}},
		{name: "asc, ties by id asc", asc: true, limit: 10, want: []int64{1, 3, 4, 2, 5}},
		{name: "first page", limit: 2, want: []int64{5, 2}},
		{name: "second page", offset: 2, limit: 2, want: []int64{4, 3}},
		{name: "last partial page", offset: 4, limit: 2, want: []int64{1}},
		{name: "past the end", offset: 6, limit: 2, want: []int64{}},
		{name: "negative offset (PageNo=-1)", offset: -2000, limit: 1000, want: []int64{5, 2, 4, 3, 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := slices.Clone(ids)
			got := pageByBilled(in, billed, c.asc, c.offset, c.limit)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	if got := pageByBilled(nil, nil, false, 0, 10); len(got) != 0 {
		t.Fatalf("empty: got %v", got)
	}
}
