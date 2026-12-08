package service

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/Mr-LvGJ/stander/pkg/service/req"
	"github.com/Mr-LvGJ/stander/pkg/service/resp"
)

// 入口可选出口的纯函数与权限单测（spec 0020），不依赖数据库。

func TestNormalizeExitIDs(t *testing.T) {
	cases := []struct {
		name    string
		node    int64
		ids     []int64
		want    []int64
		wantErr string
	}{
		{"nil = no limit", 1, nil, []int64{}, ""},
		{"empty = no limit", 1, []int64{}, []int64{}, ""},
		{"dedupe and sort", 1, []int64{5, 3, 5, 4, 3}, []int64{3, 4, 5}, ""},
		{"self", 3, []int64{2, 3}, nil, "自身"},
		{"zero", 1, []int64{0}, nil, "无效"},
		{"negative", 1, []int64{2, -1}, nil, "无效"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := append([]int64(nil), c.ids...)
			got, err := normalizeExitIDs(c.node, c.ids)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			if !slices.Equal(c.ids, in) {
				t.Fatalf("input modified: %v -> %v", in, c.ids)
			}
		})
	}
}

func TestExitAllowed(t *testing.T) {
	if !exitAllowed(nil, 7) {
		t.Fatal("no config must allow every exit")
	}
	set := map[int64]bool{2: true, 3: true}
	if !exitAllowed(set, 2) || !exitAllowed(set, 3) {
		t.Fatal("configured exits must be allowed")
	}
	if exitAllowed(set, 4) || exitAllowed(set, 0) {
		t.Fatal("other exits must be rejected")
	}
}

func TestGroupNodeExits(t *testing.T) {
	if got := groupNodeExits(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty rows must give an empty (non-nil) list, got %v", got)
	}
	got := groupNodeExits([]nodeExitRow{{1, 5}, {1, 6}, {2, 5}, {4, 7}, {4, 8}})
	want := []*resp.NodeExitsVO{
		{NodeId: 1, ExitNodeIds: []int64{5, 6}},
		{NodeId: 2, ExitNodeIds: []int64{5}},
		{NodeId: 4, ExitNodeIds: []int64{7, 8}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestNodeExitsPermissions(t *testing.T) {
	ctx := context.Background()
	for _, c := range []*app.RequestContext{callerCtx(3, "USER"), callerCtx(0, "")} {
		if _, err := listNodeExits(ctx, c, &req.EmptyReq{}); err != permissionDenyError {
			t.Errorf("ListNodeExits: %v", err)
		}
		if _, err := setNodeExits(ctx, c, &req.SetNodeExitsReq{NodeId: 1, ExitNodeIds: []int64{2}}); err != permissionDenyError {
			t.Errorf("SetNodeExits: %v", err)
		}
	}
}
