// Package peerstats reads the QSDK per-station data rates. These are native
// driver observations and can differ from nl80211's last unicast rates.
package peerstats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrIdentity indicates that the sampled interface or peer differs from the request.
var ErrIdentity = errors.New("QSDK station identity mismatch")

type Rates struct {
	Interface  string    `json:"interface"`
	Peer       string    `json:"peer_mac"`
	LastTXKbps uint32    `json:"last_tx_kbps"`
	LastRXKbps uint32    `json:"last_rx_kbps"`
	SampledAt  time.Time `json:"sampled_at"`
}

func parse(data []byte, iface, peer string) (Rates, error) {
	header := fmt.Sprintf("Node Level Stats: %s (under VAP %s)", peer, iface)
	var r Rates
	var seenHeader, tx, rx bool
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Node Level Stats:") {
			if seenHeader || line != header {
				return Rates{}, ErrIdentity
			}
			seenHeader = true
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "Last tx rate" && key != "Last rx rate" {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil || !seenHeader {
			return Rates{}, errors.New("invalid QSDK station rate")
		}
		if key == "Last tx rate" {
			if tx {
				return Rates{}, errors.New("duplicate last TX rate")
			}
			r.LastTXKbps, tx = uint32(n), true
		} else {
			if rx {
				return Rates{}, errors.New("duplicate last RX rate")
			}
			r.LastRXKbps, rx = uint32(n), true
		}
	}
	if !seenHeader || !tx || !rx {
		return Rates{}, errors.New("missing QSDK station rates")
	}
	r.Interface, r.Peer = iface, peer
	return r, nil
}

// Read verifies the exact netdev before and after the bounded driver query.
func Read(ctx context.Context, iface string, idx int, mac [6]byte) (Rates, error) {
	if iface == "" || mac == [6]byte{} || mac[0]&1 != 0 {
		return Rates{}, errors.New("exact station interface and unicast peer required")
	}
	same := func() bool { i, e := net.InterfaceByName(iface); return e == nil && i.Index == idx }
	if !same() {
		return Rates{}, fmt.Errorf("%w: interface changed", ErrIdentity)
	}
	peer := net.HardwareAddr(mac[:]).String()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/apstats", "-s", "-m", peer)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Rates{}, err
	}
	if err = cmd.Start(); err != nil {
		return Rates{}, err
	}
	const limit = 64 << 10
	b, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	if err != nil || len(b) > limit {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil || waitErr != nil {
		return Rates{}, errors.Join(err, waitErr)
	}
	if len(b) > limit || bytes.IndexByte(b, 0) >= 0 {
		return Rates{}, errors.New("invalid QSDK station output")
	}
	r, err := parse(b, iface, peer)
	if err != nil {
		return Rates{}, err
	}
	if !same() {
		return Rates{}, fmt.Errorf("%w: interface changed while sampling", ErrIdentity)
	}
	r.SampledAt = time.Now().UTC()
	return r, nil
}
