package nginx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestConfigLifecycle(t *testing.T) {
	var checks, patches atomic.Int32
	var raced, invalid atomic.Bool
	const name = "zz-files.conf"
	cm := configMap{Data: map[string]string{"edge.conf": "# core", "proxy_headers.inc": "# shared", name: site}}
	cm.Metadata.Version = "123"
	cm.Metadata.Annotations = map[string]string{"unrelated": "keep"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" || r.URL.Path != "/fixed" {
			t.Error("unexpected credentials/path")
		}
		if r.Method == http.MethodPatch {
			patches.Add(1)
			if r.Header.Get("Content-Type") != "application/merge-patch+json" {
				t.Error("expected merge patch")
			}
			var patch struct {
				Metadata struct {
					Version     string `json:"resourceVersion"`
					Annotations map[string]string
				}
				Data map[string]*string
			}
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				t.Error(err)
			}
			content, ok := patch.Data[name]
			if !ok || len(patch.Data) != 1 || len(patch.Metadata.Annotations) != 1 || patch.Metadata.Version != cm.Metadata.Version {
				t.Error("unexpected patch")
			}
			if raced.Load() {
				w.WriteHeader(http.StatusConflict)
				return
			}
			if content == nil {
				delete(cm.Data, name)
			} else {
				cm.Data[name] = *content
			}
			cm.Metadata.Annotations[backupKey] = patch.Metadata.Annotations[backupKey]
			cm.Metadata.Version += "1"
		}
		_ = json.NewEncoder(w).Encode(cm)
	}))
	defer srv.Close()
	c := Client{api: srv.URL + "/fixed", http: srv.Client(), token: "test", policy: policy, check: func(_ context.Context, files map[string]string) error {
		checks.Add(1)
		if files["edge.conf"] != "# core" || files["proxy_headers.inc"] != "# shared" {
			t.Error("partial validation")
		}
		if invalid.Load() {
			return errors.New("nginx -t failed")
		}
		return nil
	}}
	ctx := t.Context()
	s, err := c.List(ctx)
	if err != nil || len(s.Files) != 3 || !s.Files[0].Editable || s.Files[1].Editable || s.Files[0].Content != site ||
		!reflect.DeepEqual(s.Files[0].Hosts, []string{"files.example.org", "more.example.org"}) {
		t.Fatalf("bad snapshot: %+v %v", s, err)
	}
	change := Change{Name: name, Content: site + "# changed\n", Version: s.Version}
	for _, badName := range []string{"../zz-test.conf", "zz-a/b.conf", "zz-aXconf", "edge.conf", "proxy_headers.inc", "zz-foo.inc"} {
		bad := change
		bad.Name = badName
		if _, err := c.Apply(ctx, bad, 1, true); err == nil {
			t.Error(badName)
		}
	}
	stale := change
	stale.Version = "old"
	if _, err = c.Apply(ctx, stale, 1, true); err != conflict || checks.Load() != 0 {
		t.Fatal("stale client")
	}
	if _, err = c.Apply(ctx, change, 1, false); err != nil || checks.Load() != 1 {
		t.Fatal("preview", err)
	}
	invalid.Store(true)
	if _, err = c.Apply(ctx, change, 1, true); err == nil || patches.Load() != 0 {
		t.Fatal("failed preview wrote config")
	}
	invalid.Store(false)
	raced.Store(true)
	if _, err = c.Apply(ctx, change, 1, true); err != conflict {
		t.Fatal("stale patch")
	}
	raced.Store(false)
	s, err = c.Apply(ctx, change, 7, true)
	if err != nil || s.Files[0].Content != change.Content || s.Previous.Content != site || !s.Previous.Existed || s.Previous.UserID != 7 {
		t.Fatalf("publish %+v %v", s, err)
	}
	s, err = c.Apply(ctx, Change{Name: name, Version: s.Version, Delete: true}, 7, true)
	if err != nil || len(s.Files) != 2 || s.Previous.Content != change.Content {
		t.Fatalf("delete %+v %v", s, err)
	}
	s, err = c.Apply(ctx, Change{Name: name, Version: s.Version, Content: s.Previous.Content}, 7, true)
	if err != nil || s.Previous.Existed || s.Files[0].Content != change.Content || checks.Load() != 6 {
		t.Fatalf("restore %+v %v", s, err)
	}
}

func TestDisabled(t *testing.T) {
	t.Setenv("STANDER_NGINX_CONFIGMAP", "")
	c, err := InCluster()
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.List(t.Context())
	if err != nil || s.Writable || s.Version != "" {
		t.Fatal("not disabled")
	}
	if _, err = c.Apply(t.Context(), Change{Name: "zz-test.conf", Content: site}, 1, true); err == nil {
		t.Fatal("write enabled")
	}
	t.Setenv("STANDER_NGINX_CONFIGMAP", "edge/nginx")
	t.Setenv("STANDER_INTERNAL_TOKEN", "")
	if _, err = InCluster(); err == nil {
		t.Fatal("ingress enabled without internal authentication")
	}
}
