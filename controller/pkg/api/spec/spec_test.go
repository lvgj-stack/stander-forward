package spec

import (
	"encoding/json"
	"os"
	"testing"
)

func TestActionsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Actions {
		id := string(a.Server()) + ":" + a.Key()
		if seen[id] {
			t.Errorf("duplicate action %s", id)
		}
		seen[id] = true
		if a.Group == "" || a.Name == "" || a.From == "" || a.Doc == "" || a.Req == nil || a.Resp == nil {
			t.Errorf("%s: Group/Name/From/Doc/Req/Resp are all required", id)
		}
		if a.From != Web && a.View != (View{}) {
			t.Errorf("%s: View only applies to From == Web", id)
		}
	}
}

// 生成物由 spec 派生，修改 spec 后执行 `make gen`（或 go generate ./pkg/api/spec）。
func TestGeneratedUpToDate(t *testing.T) {
	for path, want := range map[string]string{
		"../../../../docs/api.md":                Markdown(),
		"../../../../web/src/api/actions.gen.ts": TypeScript(),
	} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v（执行 make gen 生成）", path, err)
		}
		if string(got) != want {
			t.Errorf("%s 已过期，执行 make gen 重新生成", path)
		}
	}
}

func TestViewApply(t *testing.T) {
	result := json.RawMessage(`{"Nodes":[{"id":9007199254740993}],"TotalCount":2,"Key":"k"}`)
	cases := []struct {
		view View
		in   json.RawMessage
		want string
	}{
		{View{}, result, string(result)},
		{View{}, nil, "null"},
		{Empty(), result, "null"},
		{Field("Key"), result, `"k"`},
		{Field("Missing"), result, "null"},
		{Page("Nodes", "TotalCount"), result, `{"pageData":[{"id":9007199254740993}],"total":2}`},
		{Page("Nodes", ""), result, `{"pageData":[{"id":9007199254740993}],"total":0}`},
		{Page("Nodes", "TotalCount"), json.RawMessage(`{"Nodes":null,"TotalCount":0}`), `{"pageData":null,"total":0}`},
	}
	for _, c := range cases {
		v, err := c.view.Apply(c.in)
		if err != nil {
			t.Fatalf("%v: %v", c.view, err)
		}
		bs, _ := json.Marshal(v)
		if string(bs) != c.want {
			t.Errorf("%v.Apply(%s) = %s, want %s", c.view, c.in, bs, c.want)
		}
	}
	if _, err := Page("a", "b").Apply(json.RawMessage(`[1]`)); err == nil {
		t.Error("expected error for non-object result")
	}
}
