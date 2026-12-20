//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

func TestInstallCommissionedBindings(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a root-owned directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "admin-stations.json")
	mapping := []byte("{\"stations\":[]}\n")
	mask := syscall.Umask(0777)
	err := installCommissionedBindings(path, mapping)
	syscall.Umask(mask)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil || before.Mode() != 0600 || before.Sys().(*syscall.Stat_t).Uid != 0 {
		t.Fatalf("published mode/owner: %v, %v", before, err)
	}
	if err := installCommissionedBindings(path, mapping); err != nil {
		t.Fatal(err)
	}
	if err := installCommissionedBindings(path, bytes.TrimSpace(mapping)); err == nil {
		t.Fatal("accepted different bytes")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("original mapping replaced: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, mapping) {
		t.Fatalf("mapping %q, err %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected directory entries: %v, %v", entries, err)
	}
}

func TestInstallCommissionedBindingsRefusesUnsafePaths(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires uid 0")
	}
	for _, kind := range []string{"parent mode", "parent owner", "parent symlink", "ancestor symlink", "mapping mode", "mapping owner", "mapping symlink", "dangling symlink", "FIFO"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "private")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "admin-stations.json")
			mapping := []byte("same bytes")
			var err error
			switch kind {
			case "parent mode":
				err = os.Chmod(dir, 0750)
			case "parent owner":
				err = os.Chown(dir, 65534, 65534)
			case "parent symlink":
				link := filepath.Join(root, "dir-link")
				err = os.Symlink(dir, link)
				path = filepath.Join(link, "admin-stations.json")
			case "ancestor symlink":
				link := filepath.Join(root, "self")
				err = os.Symlink(root, link)
				path = filepath.Join(link, "private", "admin-stations.json")
			case "mapping mode", "mapping owner":
				if err = os.WriteFile(path, mapping, 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "mapping mode" {
					err = os.Chmod(path, 0640)
				} else {
					err = os.Chown(path, 65534, 65534)
				}
			case "mapping symlink", "dangling symlink":
				other := filepath.Join(root, "other")
				if kind == "mapping symlink" {
					if err = os.WriteFile(other, mapping, 0600); err != nil {
						t.Fatal(err)
					}
				}
				err = os.Symlink(other, path)
			case "FIFO":
				err = syscall.Mkfifo(path, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := installCommissionedBindings(path, mapping); err == nil {
				t.Fatal("unsafe mapping accepted")
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.Name() != "admin-stations.json" {
					t.Fatalf("leaked %s", e.Name())
				}
			}
		})
	}
}

func TestInstallCommissionedBindingsConcurrent(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a root-owned directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "admin-stations.json")
	var results [24]error
	var writers sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			<-start
			results[i] = installCommissionedBindings(path, []byte{byte(i % 2)})
		}(i)
	}
	close(start)
	writers.Wait()
	winner, err := os.ReadFile(path)
	if err != nil || len(winner) != 1 || winner[0] > 1 {
		t.Fatalf("invalid published bytes: %v, %v", winner, err)
	}
	for i, err := range results {
		if (err == nil) != (winner[0] == byte(i%2)) {
			t.Fatalf("writer %d (winner %d): %v", i, winner[0], err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected directory entries: %v, %v", entries, err)
	}
}
