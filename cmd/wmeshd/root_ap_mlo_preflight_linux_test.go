//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMLOPreflightRejectsIncompleteAndUnknownSpec(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root-owned spec fixture")
	}
	path := filepath.Join(t.TempDir(), "trial.json")
	for _, body := range []string{`{}`, `{"unexpected":true}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := rootAPMLOPreflight([]string{"-spec", path}); err == nil {
			t.Fatalf("incomplete spec accepted: %s", body)
		}
	}
	if err := os.WriteFile(path, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := rootAPMLOPreflight([]string{"-spec", path}); err == nil ||
		!strings.Contains(err.Error(), "0600") {
		t.Fatalf("public spec accepted: %v", err)
	}
}
