package predict

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifiedModelBundle(t *testing.T) {
	var original MLP
	original.W1[0][0] = 256
	original.W2[7][15] = -123
	original.B3[2] = 42
	dir := t.TempDir()
	rawPath := filepath.Join(dir, "weights.bin")
	if err := saveWeights(rawPath, &original); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := BundleWeights(raw)
	if err != nil || len(bundle) != bundleFileLen {
		t.Fatalf("bundle: len=%d err=%v", len(bundle), err)
	}
	path := filepath.Join(dir, "model.wmesh")
	if err := os.WriteFile(path, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadVerifiedWeights(path)
	if err != nil || loaded == nil {
		t.Fatalf("load bundle: %v", err)
	}
	if loaded.W1[0][0] != 256 || loaded.W2[7][15] != -123 || loaded.B3[2] != 42 {
		t.Fatal("decoded weights differ")
	}
	if _, err := LoadVerifiedWeights(rawPath); err == nil || !strings.Contains(err.Error(), "raw weights") {
		t.Fatalf("raw weights accepted for deployment: %v", err)
	}
	for _, tc := range []struct {
		name string
		off  int
	}{
		{"magic", 0}, {"version", 8}, {"feature count", 10},
		{"weight count", 12}, {"reserved", 14}, {"digest", 16},
		{"payload", bundleHeaderLen},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := append([]byte(nil), bundle...)
			bad[tc.off] ^= 1
			if err := os.WriteFile(path, bad, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadVerifiedWeights(path); err == nil {
				t.Fatal("corrupted bundle accepted")
			}
		})
	}
	if err := os.WriteFile(path, bundle, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVerifiedWeights(path); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Fatalf("writable bundle accepted: %v", err)
	}
}

func TestBundleRejectsWrongSize(t *testing.T) {
	if _, err := BundleWeights(make([]byte, weightsFileLen-1)); err == nil {
		t.Fatal("truncated weights accepted")
	}
}
