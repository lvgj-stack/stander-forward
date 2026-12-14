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

// 节点 / 中转链授权的纯函数与权限单测（spec 0022），不依赖数据库。

func TestNormalizeGrantRoles(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr string
	}{
		{"nil = clear", nil, []string{}, ""},
		{"empty = clear", []string{}, []string{}, ""},
		{"trim dedupe sort", []string{"VIP", " USER", "USER ", "VIP"}, []string{"USER", "VIP"}, ""},
		{"blank", []string{"USER", "  "}, nil, "不能为空"},
		{"super admin", []string{"USER", "SUPER_ADMIN"}, nil, "超级管理员"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := slices.Clone(c.in)
			got, err := normalizeGrantRoles(c.in)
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
				t.Fatalf("got %q, want %q", got, c.want)
			}
			if !slices.Equal(c.in, in) {
				t.Fatalf("input modified: %q -> %q", in, c.in)
			}
		})
	}
}

func TestGroupGrants(t *testing.T) {
	if got := groupGrants(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty rows must give an empty (non-nil) list, got %v", got)
	}
	got := groupGrants([]grantRow{{1, "TEST_ACCOUNT"}, {1, "USER"}, {3, "USER"}})
	want := []*resp.GrantVO{
		{ID: 1, RoleCodes: []string{"TEST_ACCOUNT", "USER"}},
		{ID: 3, RoleCodes: []string{"USER"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGrantPermissions(t *testing.T) {
	ctx := context.Background()
	set := &req.SetGrantsReq{ID: 1, RoleCodes: []string{"USER"}}
	for _, c := range []*app.RequestContext{callerCtx(3, "USER"), callerCtx(0, "")} {
		if _, err := listNodeGrants(ctx, c, &req.EmptyReq{}); err != permissionDenyError {
			t.Errorf("ListNodeGrants: %v", err)
		}
		if _, err := setNodeGrants(ctx, c, set); err != permissionDenyError {
			t.Errorf("SetNodeGrants: %v", err)
		}
		if _, err := listChainGrants(ctx, c, &req.EmptyReq{}); err != permissionDenyError {
			t.Errorf("ListChainGrants: %v", err)
		}
		if _, err := setChainGrants(ctx, c, set); err != permissionDenyError {
			t.Errorf("SetChainGrants: %v", err)
		}
	}
}
