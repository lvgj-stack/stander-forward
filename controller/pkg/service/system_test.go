package service

import (
	"context"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/buildinfo"
	"github.com/Mr-LvGJ/stander/pkg/service/req"
)

func TestGetVersion(t *testing.T) {
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })

	for _, v := range []string{"dev", "v1.2.0", "sha-8681142"} {
		buildinfo.Version = v
		got, err := getVersion(context.Background(), nil, &req.EmptyReq{})
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != v {
			t.Errorf("Version = %q, want %q", got.Version, v)
		}
	}
}
