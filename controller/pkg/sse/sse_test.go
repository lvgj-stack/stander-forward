package sse

import (
	"bytes"
	"errors"
	"testing"
)

func TestWriter(t *testing.T) {
	var buf bytes.Buffer
	flushes := 0
	w := New(&buf, func() error { flushes++; return nil })
	if err := w.Comment("ok"); err != nil {
		t.Fatal(err)
	}
	if err := w.Event("status", map[string]any{"NodeId": 1, "Text": "a\nb"}); err != nil {
		t.Fatal(err)
	}
	want := ": ok\n\nevent: status\ndata: {\"NodeId\":1,\"Text\":\"a\\nb\"}\n\n"
	if buf.String() != want || flushes != 2 {
		t.Fatalf("got %q (flushes %d), want %q", buf.String(), flushes, want)
	}

	boom := errors.New("closed")
	w = New(&buf, func() error { return boom })
	if err := w.Comment("x"); !errors.Is(err, boom) {
		t.Fatalf("flush error not returned: %v", err)
	}
}
