//go:build linux

package routedclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// FileStore should live in a root-owned persistent directory, since an intent
// must survive a daemon restart. A power cut is handled by cleanup on startup.
type FileStore struct{ Path string }

func (s FileStore) Load() (Intent, bool, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Intent{}, false, nil
	}
	if err != nil {
		return Intent{}, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || info.Mode().Perm()&0077 != 0 {
		return Intent{}, false, fmt.Errorf("routedclient: unsafe intent file: %v", err)
	}
	var intent Intent
	dec := json.NewDecoder(io.LimitReader(f, 4097))
	if err := dec.Decode(&intent); err != nil {
		return Intent{}, false, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Intent{}, false, errors.New("routedclient: trailing intent data")
	}
	return intent, true, nil
}

func (s FileStore) Save(intent Intent) error {
	dir := filepath.Dir(s.Path)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("routedclient: unsafe intent directory: %v", err)
	}
	if _, exists, err := s.Load(); err != nil || exists {
		return fmt.Errorf("routedclient: intent already exists or unreadable: %v", err)
	}
	f, err := os.CreateTemp(dir, ".routedclient-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(intent); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Link creates the final name only if it is still absent. Rename would
	// silently replace another daemon's ownership intent after our Load.
	if err := os.Link(f.Name(), s.Path); err != nil {
		return err
	}
	return syncDir(dir)
}

func (s FileStore) Clear() error {
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(s.Path))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
