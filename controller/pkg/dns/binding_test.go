package dns

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBindingRecords(t *testing.T) {
	zone := strings.Repeat("a", 32)
	id := strings.Repeat("b", 32)
	cf := NewCloudflare("test")
	record := Record{Name: "files.example.org", Type: "A", Content: "192.0.2.1", TTL: 1, Comment: "stander:owner"}
	cf.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/client/v4/zones/"+zone+"/dns_records" {
			t.Fatal(r.URL.Path)
		}
		want := record
		want.ID = id
		var result any = want
		switch r.Method {
		case http.MethodGet:
			if r.URL.RawQuery != "name=files.example.org&per_page=100" {
				t.Fatal(r.URL.RawQuery)
			}
			result = []Record{want}
		case http.MethodPost:
			var got Record
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != record {
				t.Fatal(got, err)
			}
		default:
			t.Fatal(r.Method)
		}
		raw, _ := json.Marshal(map[string]any{"result": result, "success": true})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	if got, err := cf.CreateBinding(t.Context(), zone, record); err != nil || got != id {
		t.Fatal(got, err)
	}
	if got, err := cf.Exact(t.Context(), zone, record.Name); err != nil || len(got) != 1 || got[0].Comment != record.Comment {
		t.Fatal(got, err)
	}
}
