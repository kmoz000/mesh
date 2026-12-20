package main

import "testing"

func TestDirectionalAirtimeLedger(t *testing.T) {
	for _, tc := range []struct {
		txPercent              int
		us, tx, rx, txUS, rxUS uint64
	}{
		{100, 8000, 10000, 0, 8000, 0},
		{0, 8000, 0, 20000, 0, 8000},
		{50, 6000, 5000, 5000, 4000, 2000},
	} {
		p := peer{phy: 100, rxPHY: 200, efficiency: 100, txPercent: tc.txPercent}
		tx, rx, txUS, rxUS := p.serve(tc.us)
		if tx != tc.tx || rx != tc.rx || txUS != tc.txUS || rxUS != tc.rxUS || txUS+rxUS > tc.us {
			t.Errorf("share %d%%: got %d/%d bytes over %d/%d us", tc.txPercent, tx, rx, txUS, rxUS)
		}
	}
}
