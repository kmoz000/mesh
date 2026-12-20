package steering

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// BeaconMeasurer is an attached hostapd control connection. Each request asks
// this client to measure a specific BSSID on its reported operating channel.
type BeaconMeasurer interface {
	Request(string, time.Duration) (string, error)
	WaitEvent(string, time.Duration) (string, error)
}

func MeasureClientRCPI(c BeaconMeasurer, sta [6]byte, bss Target) (uint8, error) {
	// Operating class, channel, random interval 0, duration 120 TU,
	// passive measurement mode, BSSID. A beacon-table result can be stale.
	payload := []byte{bss.OperClass, bss.Channel, 0, 0, 120, 0, 0}
	payload = append(payload, bss.BSSID[:]...)
	reply, err := c.Request("REQ_BEACON "+MACString(sta)+" "+hex.EncodeToString(payload), 500*time.Millisecond)
	if err != nil {
		return 0, err
	}
	token, err := strconv.ParseUint(strings.TrimSpace(reply), 10, 8)
	if err != nil || token == 0 {
		return 0, errors.New("hostapd could not start passive client beacon measurement")
	}
	prefix := "BEACON-RESP-RX " + MACString(sta) + " " + strconv.FormatUint(token, 10) + " "
	event, err := c.WaitEvent(prefix, 2*time.Second)
	if err != nil {
		return 0, err
	}
	// Ignore only the hostapd priority prefix, never unrelated event text.
	if strings.HasPrefix(event, "<") {
		_, rest, ok := strings.Cut(event, ">")
		if ok {
			event = rest
		}
	}
	body, ok := strings.CutPrefix(event, prefix)
	fields := strings.Fields(body)
	if !ok || len(fields) != 2 || fields[0] != "00" {
		return 0, errors.New("client refused or did not complete beacon measurement")
	}
	report, err := hex.DecodeString(fields[1])
	if err != nil || len(report) < 26 || report[0] != bss.OperClass || report[1] != bss.Channel ||
		binary.LittleEndian.Uint16(report[10:12]) == 0 || !bytes.Equal(report[15:21], bss.BSSID[:]) || report[13] > 220 {
		return 0, errors.New("missing or mismatched client RCPI measurement")
	}
	return report[13], nil
}
