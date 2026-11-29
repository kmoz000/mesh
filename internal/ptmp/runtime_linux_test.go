//go:build linux

package ptmp

import (
	"errors"
	"reflect"
	"testing"

	"wantasticmesh/internal/nlwifi"
)

func TestWeightEpochRollbackUsesLiveWeights(t *testing.T) {
	a := Allocation{Interface: "ath4", IfIndex: 4, MAC: [6]byte{1}, OldWeight: 300, Weight: 256, HaveOldWeight: true}
	b := Allocation{Interface: "ath4", IfIndex: 4, MAC: [6]byte{2}, OldWeight: 400, Weight: 448, HaveOldWeight: true}
	live := map[[6]byte]uint16{a.MAC: 300, b.MAC: 400}
	var writes []uint16
	ops := weightOps{
		get: func(_ int, mac [6]byte) (nlwifi.Station, bool, error) {
			return nlwifi.Station{HaveAirtimeWeight: true, AirtimeWeight: live[mac]}, true, nil
		},
		set: func(_ int, mac [6]byte, weight uint16) error {
			live[mac] = weight
			writes = append(writes, weight)
			if weight == 448 {
				return errors.New("driver changed value then returned error")
			}
			return nil
		},
	}
	changes, err := ops.apply([]Allocation{a, b})
	if err == nil || len(changes) != 0 || !reflect.DeepEqual(writes, []uint16{256, 448, 400, 300}) {
		t.Fatalf("changes=%v error=%v writes=%v", changes, err, writes)
	}
	writes = nil
	unknown := b
	unknown.HaveOldWeight = false
	if _, err := ops.apply([]Allocation{a, unknown}); !errors.Is(err, ErrNoReadback) || len(writes) != 0 {
		t.Fatalf("unknown weight: %v writes %v", err, writes)
	}
	live[a.MAC] = 222
	if _, err := ops.apply([]Allocation{a}); err == nil || len(writes) != 0 {
		t.Fatalf("stale weight: %v writes %v", err, writes)
	}
	if err := ops.restore(a); err != nil || len(writes) != 0 {
		t.Fatalf("external writer: %v writes %v", err, writes)
	}
}
