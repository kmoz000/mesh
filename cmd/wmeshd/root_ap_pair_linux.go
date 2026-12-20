//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/nl80211"
)

type apHoldPair struct {
	station nl80211.Interface
	bssid   string
	freq    int
}

func parseAPHoldPair(spec string, ttl time.Duration, phy int) (*apHoldPair, error) {
	if spec == "" && ttl == 0 {
		return nil, nil
	}
	fields := strings.Split(spec, ",")
	if len(fields) != 4 || ttl < time.Second || ttl > 60*time.Second || !rootAPToken.MatchString(fields[0]) || len(fields[0]) >= 16 {
		return nil, errors.New("pair requires a station name, ifindex, local MAC, BSSID and a 1s..60s lifetime")
	}
	index, err := strconv.Atoi(fields[1])
	if err != nil || index <= 0 || strconv.Itoa(index) != fields[1] {
		return nil, errors.New("invalid pair station index")
	}
	unicast := func(value string) (net.HardwareAddr, bool) {
		m, e := net.ParseMAC(value)
		return m, e == nil && len(m) == 6 && m.String() == value && value != "00:00:00:00:00:00" && m[0]&1 == 0
	}
	local, ok := unicast(fields[2])
	_, peerOK := unicast(fields[3])
	if !ok || !peerOK || fields[2] == fields[3] {
		return nil, errors.New("invalid or identical pair station/AP MAC")
	}
	return &apHoldPair{station: nl80211.Interface{Name: fields[0], Ifindex: index, Wiphy: phy, Type: nl80211.InterfaceTypeStation, MAC: [6]byte(local), HaveMAC: true}, bssid: fields[3]}, nil
}

// The private station is owned by another independent guard. Never touch it.
// Pin both kernel reports and the 5 GHz association before either VIF and
// throughout the lease. A re-association/retune ends the pair together.
func (p *apHoldPair) check(ctx context.Context) error {
	it, err := nl80211.ReadCreatedStation(p.station)
	if err != nil {
		return err
	}
	dev, err := net.InterfaceByIndex(p.station.Ifindex)
	if err != nil || dev.Name != it.Name || dev.Flags&net.FlagUp == 0 || !it.HaveFourAddr || it.InvalidFourAddr || !it.FourAddr {
		return errors.New("pair station changed identity, link state or four-address mode")
	}
	read, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	raw, err := exec.CommandContext(read, "iw", "dev", it.Name, "link").Output()
	if err != nil {
		return fmt.Errorf("read pair association: %w", err)
	}
	rows := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(rows) == 0 || rows[0] != "Connected to "+p.bssid+" (on "+it.Name+")" {
		return errors.New("pair station lost its selected BSSID")
	}
	freq := 0
	for _, line := range rows[1:] {
		v := strings.Fields(line)
		if len(v) > 0 && v[0] == "freq:" {
			if len(v) != 2 || freq != 0 {
				return errors.New("ambiguous pair station frequency")
			}
			mhz, fraction, decimal := strings.Cut(v[1], ".")
			if decimal && (fraction == "" || strings.Trim(fraction, "0") != "") {
				return errors.New("non-integral pair station channel")
			}
			n, e := strconv.Atoi(mhz)
			if e != nil || n < 5150 || n > 5895 {
				return errors.New("pair requires a live 5 GHz upstream")
			}
			freq = n
		}
	}
	if freq == 0 || (p.freq != 0 && p.freq != freq) {
		return errors.New("pair station frequency changed or absent")
	}
	p.freq = freq
	return nil
}

// Pair admission is an ephemeral fixture. Never overwrite an old or foreign
// readiness file, even when its bytes happen to contain the desired names.
func publishAPPair(ready string, names []string) (func(), error) {
	path := filepath.Join(ready, "interfaces")
	file, err := os.CreateTemp(ready, ".pair-*")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	defer os.Remove(file.Name())
	if _, err = io.WriteString(file, strings.Join(names, "\n")+"\n"); err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if err := os.Link(file.Name(), path); err != nil {
		return nil, err
	}
	return func() {
		if st, e := os.Lstat(path); e == nil && os.SameFile(info, st) {
			_ = os.Remove(path)
		}
	}, nil
}
