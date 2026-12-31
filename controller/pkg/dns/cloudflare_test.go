package dns

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCloudflareRecords(t *testing.T) {
	ctx := context.Background()
	const zone = "1234567890abcdef1234567890abcdef"
	const id = "abcdabcdabcdabcdabcdabcdabcdabcd"
	const records = "/client/v4/zones/" + zone + "/dns_records"
	steps := []struct{ method, path, response string }{
		{"GET", "/client/v4/zones?name=example.com", `{"success":true,"result":[{"id":"` + zone + `","name":"example.com"}]}`},
		{"GET", records + "?name.contains=www&order=name&page=2&per_page=10",
			`{"success":true,"result":[{"id":"` + id + `","type":"A","name":"www.example.com","ttl":1,"content":"192.0.2.1"}],"result_info":{"total_count":11}}`},
		{"POST", records, `{"success":true,"result":{"id":"` + id + `"}}`},
		{"PATCH", records + "/" + id, `{"success":true,"result":{"id":"` + id + `"}}`},
		{"DELETE", records + "/" + id, `{"success":true,"result":{"id":"` + id + `"}}`},
	}
	cf := NewCloudflare("unit-test")
	cf.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme != "https" || req.URL.Host != "api.cloudflare.com" || req.Header.Get("Authorization") != "Bearer unit-test" {
			t.Fatal("unexpected endpoint or authorization")
		}
		if len(steps) == 0 || req.Method != steps[0].method || req.URL.RequestURI() != steps[0].path {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		}
		if req.Method == "PATCH" || req.Method == "POST" {
			body, err := io.ReadAll(req.Body)
			if err != nil || string(body) != `{"name":"www.example.com","type":"A","content":"192.0.2.2","ttl":1,"proxied":false}` {
				t.Fatalf("unexpected body %s, %v", body, err)
			}
		}
		response := steps[0].response
		steps = steps[1:]
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	if got, err := cf.ZoneID(ctx, "example.com"); err != nil || got != zone {
		t.Fatalf("zone %q, %v", got, err)
	}
	rows, total, err := cf.List(ctx, zone, "www", 2, 10)
	if err != nil || total != 11 || len(rows) != 1 || rows[0].ID != id || rows[0].Content != "192.0.2.1" {
		t.Fatalf("list %+v total %d, %v", rows, total, err)
	}
	r := Record{Name: "www.example.com", Type: "A", Content: "192.0.2.2", TTL: 1}
	if err := cf.Add(ctx, zone, r); err != nil {
		t.Fatal(err)
	}
	r.ID = id
	if err := cf.Edit(ctx, zone, r); err != nil {
		t.Fatal(err)
	}
	if err := cf.Delete(ctx, zone, id); err != nil {
		t.Fatal(err)
	}
	if len(steps) > 0 {
		t.Fatal("missing requests")
	}
}

func TestCloudflareFailures(t *testing.T) {
	ctx := context.Background()
	cf := NewCloudflare("private-test")
	count := 0
	cf.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		count++
		body := `{"success":false,"errors":[{"code":81057,"message":"private-test"}]}`
		if r.URL.Query().Get("name") == "example.com" {
			body = fmt.Sprintf(`{"success":true,"result":[{"id":"%032d","name":"other.com"}]}`, 1)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if err := cf.Delete(ctx, strings.Repeat("1", 32), "../other"); err == nil || count != 0 {
		t.Fatalf("invalid ID: %v, count %d", err, count)
	}
	if _, err := cf.ZoneID(ctx, "example.com"); err == nil {
		t.Fatal("accepted wrong zone")
	}
	if _, err := cf.ZoneID(ctx, "error.com"); err == nil || strings.Contains(err.Error(), "private-test") || !strings.Contains(err.Error(), "81057") {
		t.Fatalf("provider failure: %v", err)
	}
	cf.token = ""
	if _, err := cf.ZoneID(ctx, "example.com"); err == nil || count != 2 {
		t.Fatal("sent request without token")
	}
}
