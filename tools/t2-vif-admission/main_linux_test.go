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
		}, func(i int) error { deleted = true; return nil })
		if deleted != same || (err == nil) != same {
			t.Fatalf("same=%t deleted=%t err=%v", same, deleted, err)
		}
	}
}
