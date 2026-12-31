package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStage(t *testing.T) {
	dir := t.TempDir()
	if err := scratch(dir); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"edge.conf": "# core", "headers.inc": "# headers", "zz-old.conf": "# old"}
	if err := stage(dir, files); err != nil {
		t.Fatal(err)
	}
	delete(files, "zz-old.conf")
	if err := stage(dir, files); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "zz-old.conf")); !os.IsNotExist(err) {
		t.Fatal("stale file")
	}
	if err := stage(dir, map[string]string{"../edge.conf": "# unsafe"}); err == nil {
		t.Fatal("unsafe file")
	}
	if err := scratch(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, marker)); err != nil {
		t.Fatal(err)
	}
	if err := scratch(dir); err == nil {
		t.Fatal("accepted an existing configuration directory")
	}
}
