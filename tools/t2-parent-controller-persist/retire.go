//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

func (p plan) bootHook() []byte {
	return []byte("#!/bin/sh\nexec " + p.path("persist") + " service-entry " + p.Token + " \"$@\"\n")
}

// Cleanup is an explicit, verified operation. Never unlink a current boot's
// active bridge. Leave a small manifest with the measured file identities.
func (p plan) retire() error {
	if exists(p.path("decision")) && !exists(p.path("committed")) {
		if err := p.complete(); err != nil {
			return err
		}
	}
	committed := exists(p.path("committed"))
	if committed == exists(p.path("rolled-back")) {
		return errors.New("transaction needs a unique terminal decision")
	}
	r, err := p.loadReg()
	if committed {
		if p.Boot == bootID() {
			return errors.New("current boot still needs compatibility launcher")
		}
		if err != nil {
			return err
		}
		if err = p.verifyFiles(true); err != nil {
			return err
		}
		actual, err := readInstance()
		if err != nil {
			return err
		}
		want := append([]string{binary}, r.Command[1:]...)
		want = append(want, "-protocol-v3-experimental", "-parent-admin-stations-file", mapping, "-auto-parent-experimental", "-remote-parent-proof-experimental")
		if !reflect.DeepEqual(actual.Command, want) || !reflect.DeepEqual(actual.Env, r.Env) || actual.Respawn != r.Respawn {
			return errors.New("new boot registration mismatch")
		}
		if _, err = identityPID(actual, binary, want); err != nil {
			return err
		}
		if !p.fresh(r, time.Now().Add(-12*time.Second)) {
			return errors.New("new boot status stale")
		}
	} else {
		if err := check(service, p.OldInit); err != nil {
			return err
		}
		if err := check(config, p.OldConfig); err != nil {
			return err
		}
		if _, err := os.Lstat(binary); !os.IsNotExist(err) {
			return errors.New("candidate path still exists")
		}
		if err == nil {
			if _, err = p.live(r, false, time.Now().Add(-12*time.Second)); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	for _, dst := range []string{legacy, p.temp("stock")} {
		if id, _, err := mounts(dst); err != nil || id != "" {
			return errors.New("mount remains")
		}
	}
	receipt := struct {
		Plan      plan
		Committed bool
	}{p, committed}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	name := "/etc/wmeshd/parent-controller-receipt-" + p.Token + ".json"
	if err = writeOnce(name, raw, 0600); err != nil {
		b, e := os.ReadFile(name)
		if !os.IsExist(err) || e != nil || !bytes.Equal(b, raw) {
			return err
		}
	}
	// An exclusively-created root-only transaction directory contains all
	// durable scratch. The live binary has its own hard link.
	if err = os.RemoveAll(base); err != nil {
		return err
	}
	if err = syncDir(filepath.Dir(base)); err != nil {
		return err
	}
	// This boot's temp tree has two fixed entries. Unknown entries survive.
	for _, n := range []string{"stock", "launcher"} {
		_ = os.Remove(p.temp(n))
	}
	_ = os.Remove(p.temp(""))
	return nil
}
