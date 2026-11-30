package peerstats

import (
	"strings"
	"testing"
)

func TestNativeDataRateIdentityAndUnits(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	text := "Node Level Stats: " + mac + " (under VAP wmbh0)\nAverage Tx Rate (kbps) = 15\nLast tx rate = 4323600\nLast rx rate = 4804000\nLast mgmt rx rate = 6000\n"
	got, err := parse([]byte(text), "wmbh0", mac)
	if err != nil || got.LastTXKbps != 4323600 || got.LastRXKbps != 4804000 {
		t.Fatalf("decoded %+v, %v", got, err)
	}
	for _, bad := range []string{strings.Replace(text, "wmbh0", "wrong", 1), strings.Replace(text, mac, "02:00:00:00:00:02", 1), strings.Replace(text, "Last rx rate", "Avg rx rate", 1), text + text, text + "Last tx rate = 0\n", strings.Replace(text, "4323600", "-1", 1)} {
		if _, err := parse([]byte(bad), "wmbh0", mac); err == nil {
			t.Error("accepted ambiguous or incomplete station output")
		}
	}
}
