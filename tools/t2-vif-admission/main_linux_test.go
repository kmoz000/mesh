package main

import (
	"os"
	"testing"
)

func TestRestore(t *testing.T) {
	wanted := identity{"csta0102030405", 37, 4, "02:01:02:03:04:05"}
	for _, same := range []bool{true, false} {
		deleted := false
		err := restore(wanted, func(name string) (identity, error) {
			if deleted {
				return identity{}, os.ErrNotExist
			}
			seen := wanted
			if !same {
				seen.Ifindex++
			}
			return seen, nil
		}, func(i int) error { deleted = true; return nil }, "")
		if deleted != same || (err == nil) != same {
			t.Fatalf("same=%t deleted=%t err=%v", same, deleted, err)
		}
	}
}

func TestRestoreAfterMACChange(t *testing.T) {
	old := identity{"cstaexample1", 67, 4, "00:03:7f:12:0a:0a"}
	const permitted = "02:00:00:00:01:03"
	for _, test := range []struct {
		mac   string
		index int
		want  bool
	}{{permitted, 67, true}, {old.MAC, 67, true}, {permitted, 68, false}, {"02:00:00:00:00:ff", 67, false}} {
		deleted := false
		err := restore(old, func(name string) (identity, error) {
			if deleted {
				return identity{}, os.ErrNotExist
			}
			live := old
			live.MAC = test.mac
			live.Ifindex = test.index
			return live, nil
		}, func(_ int) error { deleted = true; return nil }, permitted)
		if deleted != test.want || (err == nil) != test.want {
			t.Fatalf("case %+v, deleted %v, err %v", test, deleted, err)
		}
	}
}
