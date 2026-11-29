// Controlled test handoffs between two specifically named isolated SAE BSSes.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

var errRoamService = errors.New("handoff service continuity unverified")

type arpSample struct {
	received time.Time
	sent     bool
}

func arpStream(ctx context.Context, name, station, bridge string, out chan<- arpSample) error {
	nic, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	src, _ := net.ParseMAC(station)
	dst, _ := net.ParseMAC(bridge)
	arpNetworkEndian := int(binary.NativeEndian.Uint16([]byte{0x08, 0x06}))
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, arpNetworkEndian)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	addr := &syscall.SockaddrLinklayer{Ifindex: nic.Index, Protocol: uint16(arpNetworkEndian), Halen: 6}
	if err = syscall.Bind(fd, addr); err != nil {
		return err
	}
	// Unicast to the isolated endpoint learned independently on the root bridge.
	copy(addr.Addr[:], dst)
	timeout := syscall.NsecToTimeval((33 * time.Millisecond).Nanoseconds())
	if err = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}
	request := []byte{0, 1, 8, 0, 6, 4, 0, 1, 0, 0, 0, 0, 0, 0, 198, 18, 88, 2, 0, 0, 0, 0, 0, 0, 198, 18, 88, 1}
	copy(request[8:14], src)
	ticks := time.NewTicker(50 * time.Millisecond)
	defer ticks.Stop()
	buf := make([]byte, 512)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks.C:
		}
		s := arpSample{}
		if err = syscall.Sendto(fd, request, 0, addr); err == nil {
			s.sent = true
			for end := time.Now().Add(33 * time.Millisecond); time.Now().Before(end); {
				n, _, e := syscall.Recvfrom(fd, buf, 0)
				if e != nil {
					break
				}
				if n >= 28 && binary.BigEndian.Uint16(buf[6:8]) == 2 && bytes.Equal(buf[8:14], dst) && bytes.Equal(buf[14:18], request[24:28]) && bytes.Equal(buf[18:24], src) && bytes.Equal(buf[24:28], request[14:18]) {
					s.received = time.Now()
					break
				}
			}
		}
		select {
		case out <- s:
		case <-ctx.Done():
			return nil
		}
	}
}

func roamLeg(name, source, destination, station, bridge, id, suite, mdid string, clean bool, cli func(...string) (string, error), check func() error) error {
	if err := check(); err != nil {
		return err
	}
	status := func(expected string) bool {
		raw, e := cli("status")
		return e == nil && verifyCompletedStation(apFields(raw), expected, station, "2417", suite) == nil
	}
	if !status(source) {
		return errors.New("initial roam BSSID mismatch")
	}
	route, err := apRead("ip", "-4", "route", "get", "198.18.88.1", "from", "198.18.88.2")
	if err != nil || !strings.Contains(route+" ", "198.18.88.1 from 198.18.88.2 dev "+name+" ") {
		return errors.New("test route mismatch")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	samples := make(chan arpSample, 360)
	probeDone := make(chan error, 1)
	go func() { probeDone <- arpStream(ctx, name, station, bridge, samples) }()
	// Start with four answered probes, before making a change.
	startDeadline := time.After(2 * time.Second)
	var previous time.Time
	baselineService := true
waitBaseline:
	for replies := 0; replies < 4; {
		select {
		case e := <-probeDone:
			return fmt.Errorf("ARP probe ended: %v", e)
		case <-startDeadline:
			baselineService = false
			break waitBaseline
		case s := <-samples:
			if !s.received.IsZero() {
				previous = s.received
				replies++
			}
		}
	}
	tcpctx, stopTCP := context.WithTimeout(ctx, 15*time.Second)
	defer stopTCP()
	cmd := exec.CommandContext(tcpctx, "iperf3", "-c", "198.18.88.1", "-B", "198.18.88.2", "-t", "11", "-b", "2M", "-i", "0.25", "-J")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var data bytes.Buffer
	cmd.Stdout = &data
	done := make(chan error, 1)
	if baselineService {
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { done <- cmd.Wait() }()
		time.Sleep(time.Second)
		select {
		case e := <-done:
			fmt.Printf("TCP_BASELINE_UNAVAILABLE result=%v\n", e)
			baselineService = false
		default:
		}
	} else {
		fmt.Println("ARP_BASELINE_UNAVAILABLE window_ms=2000")
	}
	start := time.Now()
	if clean {
		answer, e := cli("disconnect")
		if e != nil || strings.TrimSpace(answer) != "OK" {
			return errors.New("clean disconnect rejected")
		}
		disconnected := false
		for end := start.Add(time.Second); time.Now().Before(end); {
			raw, e := cli("status")
			if e == nil && apFields(raw)["wpa_state"] == "DISCONNECTED" {
				disconnected = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !disconnected {
			return errors.New("disconnect was not confirmed")
		}
	}
	answer, err := cli("bssid", id, destination)
	if err != nil || strings.TrimSpace(answer) != "OK" {
		return fmt.Errorf("target BSSID pin rejected")
	}
	if clean {
		answer, err = cli("reconnect")
	} else {
		if mdid != "" {
			answer, err = cli("ft_ds", destination)
		} else {
			answer, err = cli("roam", destination)
		}
	}
	if err != nil || strings.TrimSpace(answer) != "OK" {
		return fmt.Errorf("ROAM %s rejected", destination)
	}
	fmt.Printf("TRANSITION_REQUEST from=%s to=%s clean_reconnect=%t over_ds=%t\n", source, destination, clean, mdid != "")
	var confirmed time.Time
	for time.Since(start) < 9*time.Second {
		if status(destination) {
			confirmed = time.Now()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if confirmed.IsZero() {
		raw, _ := cli("status")
		m := apFields(raw)
		return fmt.Errorf("target %s did not reach COMPLETED in 9s, last_state=%q last_bssid=%q", destination, m["wpa_state"], m["bssid"])
	}
	if err := check(); err != nil {
		return err
	}
	fmt.Printf("ASSOCIATION_HANDOFF from=%s to=%s completion_ms=%.1f\n", source, destination, confirmed.Sub(start).Seconds()*1000)
	if !baselineService {
		return errRoamService
	}
	err = <-done
	cancel()
	<-probeDone
	close(samples)
	maxGap := time.Duration(0)
	sent, received := 0, 0
	var after time.Time
	before := previous
	for s := range samples {
		if s.sent {
			sent++
		}
		if s.received.IsZero() {
			continue
		}
		received++
		if d := s.received.Sub(previous); d > maxGap {
			maxGap = d
		}
		previous = s.received
		if s.received.Before(start) {
			before = s.received
		} else if after.IsZero() {
			after = s.received
		}
	}
	if after.IsZero() || previous.Before(confirmed) || !status(destination) {
		return errors.New("missing post-handoff evidence")
	}
	fmt.Printf("ARP_CONTINUITY from=%s to=%s probes_sent=%d replies_received=%d max_interreply_ms=%.1f\n", source, destination, sent, received, maxGap.Seconds()*1000)
	if err != nil {
		var failed struct{ Error string }
		_ = json.Unmarshal(data.Bytes(), &failed)
		fmt.Printf("TCP_INCOMPLETE from=%s to=%s iperf_error=%q\n", source, destination, failed.Error)
		return errRoamService
	}
	var r struct {
		Intervals []struct {
			Sum struct {
				Bytes   int64
				Seconds float64
			}
		}
		End struct {
			Received struct {
				Bytes int64
				Rate  float64 `json:"bits_per_second"`
			} `json:"sum_received"`
		}
	}
	if e := json.Unmarshal(data.Bytes(), &r); e != nil || r.End.Received.Bytes < 1 {
		return errors.New("no TCP receiver count")
	}
	full, empty := 0, 0
	for _, i := range r.Intervals {
		if i.Sum.Seconds >= 0.20 {
			full++
			if i.Sum.Bytes == 0 {
				empty++
			}
		}
	}
	fmt.Printf("HANDOFF from=%s to=%s completion_ms=%.1f arp_poll_ms=50 arp_sent=%d arp_received=%d max_interreply_ms=%.1f command_bracketing_replies_ms=%.1f tcp_receiver_bytes=%d tcp_receiver_mbps=%.3f tcp_sender_intervals=%d tcp_zero_intervals=%d\n", source, destination, confirmed.Sub(start).Seconds()*1000, sent, received, maxGap.Seconds()*1000, after.Sub(before).Seconds()*1000, r.End.Received.Bytes, r.End.Received.Rate/1e6, full, empty)
	return nil
}

func roamTrial(name, ctrl, first, second, bridge, station, id, suite, mdid string, clean bool, stock func() error) error {
	if e := apEndpointFree(); e != nil {
		return e
	}
	if _, e := apRead("ip", "-4", "addr", "add", "198.18.88.2/30", "dev", name); e != nil {
		return e
	}
	cli := func(args ...string) (string, error) {
		return apRead("wpa_cli", append([]string{"-p", ctrl, "-i", name}, args...)...)
	}
	// Only the isolated in-memory network is changed. Both targets must have the same SAE profile.
	cache := func(bssid string) bool {
		raw, e := cli("bss", bssid)
		m := apFields(raw)
		return e == nil && m["bssid"] == bssid && m["ssid"] == testSSID && m["freq"] == "2417" && strings.Contains(m["flags"], "SAE") && (mdid == "" || dsMobilityDomain(m["ie"], mdid))
	}
	if !cache(second) {
		answer, e := cli("scan", "freq=2417")
		if e != nil || strings.TrimSpace(answer) != "OK" {
			return errors.New("target scan rejected")
		}
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end) && !cache(second); {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !cache(first) || !cache(second) {
		return errors.New("both isolated BSSes must be in station cache")
	}
	if mdid != "" {
		fmt.Printf("MDIE both_bssids=true mobility_domain=%s over_ds=true\n", mdid)
	}
	answer, e := cli("bssid", id, "00:00:00:00:00:00")
	if e != nil || strings.TrimSpace(answer) != "OK" {
		return errors.New("unable to unpin isolated test network")
	}
	outward := roamLeg(name, first, second, station, bridge, id, suite, mdid, clean, cli, stock)
	if outward != nil && !errors.Is(outward, errRoamService) {
		return outward
	}
	return errors.Join(outward, roamLeg(name, second, first, station, bridge, id, suite, mdid, clean, cli, stock))
}

func dsMobilityDomain(encoded, domain string) bool {
	ies, err := hex.DecodeString(encoded)
	if err != nil {
		return false
	}
	for len(ies) >= 2 {
		n := int(ies[1])
		if n > len(ies)-2 {
			return false
		}
		if ies[0] == 54 {
			return n == 3 && hex.EncodeToString(ies[2:4]) == domain && ies[4]&1 == 1
		}
		ies = ies[2+n:]
	}
	return false
}
