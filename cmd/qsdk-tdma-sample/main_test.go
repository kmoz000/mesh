package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSamplingBounds(t *testing.T) {
	for _, args := range [][]string{
		{"--interval=10ms"},
		{"--duration=61s"},
		{"--duration=1s", "--interval=2s"},
		{"--duration=60s", "--interval=99ms"},
		{"unexpected"},
	} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted unbounded or invalid sample: %v", args)
		}
	}
}

func TestReadOnlySampleOutput(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "wifi2")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := "tdma switch[0/1]: 1\ngroup policy[0-1]: 0\nlimit speed[1~10240]: 5000 Mbps\ntime slot[1~64]: 10 ms\nguard[0~10]: 0 ms\ntime slot cnt[1~1000]: 10\n"
	stats := "vap count: 0\nround ms: 0\ngroup id map: 0x0\n"
	for name, text := range map[string]string{"cfg": cfg, "stats": stats} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(text), 0400); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := run([]string{"--root=" + root, "--radio=wifi2", "--duration=100ms", "--interval=100ms"}, &out); err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(rows) != 2 {
		t.Fatalf("expected config and one delta, got %d: %s", len(rows), out.String())
	}
	for i, row := range rows {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(row), &doc); err != nil {
			t.Fatal(err)
		}
		var kind string
		if err := json.Unmarshal(doc["kind"], &kind); err != nil {
			t.Fatal(err)
		}
		if (i == 0 && kind != "config") || (i == 1 && kind != "delta") {
			t.Fatalf("unexpected row %d: %s", i, row)
		}
	}
	for name, want := range map[string]string{"cfg": cfg, "stats": stats} {
		got, err := os.ReadFile(filepath.Join(base, name))
		if err != nil || string(got) != want {
			t.Fatalf("sampler altered %s: %q %v", name, got, err)
		}
	}
}
