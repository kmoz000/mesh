//go:build linux

// parent-service-probe runs one explicit, source-bound parent service sample.
// It is a field qualification tool, not an installed daemon or parent switch.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"wantasticmesh/internal/backhaul"
)

type result struct {
	At            time.Time                  `json:"at"`
	Source        string                     `json:"source"`
	Destination   string                     `json:"destination"`
	Interface     string                     `json:"interface"`
	Port          uint16                     `json:"port"`
	Bytes         uint32                     `json:"bytes"`
	Association   backhaul.ParentAssociation `json:"association"`
	UploadBps     uint64                     `json:"upload_bps,omitempty"`
	DownloadBps   uint64                     `json:"download_bps,omitempty"`
	ConnectRTT    int64                      `json:"connect_rtt_ns,omitempty"`
	UploadConnect int64                      `json:"upload_connect_ns,omitempty"`
	Error         string                     `json:"error,omitempty"`
}

func main() {
	source := flag.String("source", "", "existing backhaul source address")
	destination := flag.String("destination", "", "measurement endpoint address")
	ifname := flag.String("interface", "", "associated station interface")
	port := flag.Uint("port", 0, "measurement endpoint TCP port")
	path := flag.String("path", "/probe.bin", "endpoint resource")
	bytes := flag.Uint("bytes", 4<<20, "sample bytes in each direction")
	bssid := flag.String("expect-bssid", "", "required actual parent BSSID")
	ssid := flag.String("expect-ssid", "", "required actual parent SSID")
	frequency := flag.Uint("expect-frequency", 0, "required actual parent frequency MHz")
	flag.Parse()
	r := result{At: time.Now().UTC(), Source: *source, Destination: *destination,
		Interface: *ifname, Port: uint16(*port), Bytes: uint32(*bytes)}
	if *port == 0 || *port > 65535 || *bytes > uint(^uint32(0)) || *bssid == "" || *ssid == "" ||
		*frequency == 0 || *frequency > 65535 {
		fail(&r, "explicit valid endpoint and expected association required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	observe := func(ctx context.Context) (backhaul.ParentAssociation, error) { return association(ctx, *ifname) }
	a, err := observe(ctx)
	if err != nil {
		fail(&r, err.Error())
	}
	r.Association = a
	if fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", a.BSSID[0], a.BSSID[1], a.BSSID[2], a.BSSID[3], a.BSSID[4], a.BSSID[5]) != strings.ToLower(*bssid) ||
		a.SSID != *ssid || a.FrequencyMHz != uint16(*frequency) {
		fail(&r, "observed association differs from required parent")
	}
	sampler, err := backhaul.NewLinuxParentServiceSampler(*source, *destination, *ifname, uint16(*port), *path, uint32(*bytes), observe)
	if err != nil {
		fail(&r, err.Error())
	}
	sample, err := sampler.Sample(ctx, a)
	if err != nil {
		fail(&r, err.Error())
	}
	r.UploadBps, r.DownloadBps, r.ConnectRTT = sample.UploadBps, sample.DownloadBps, sample.RTT.Nanoseconds()
	r.UploadConnect = sample.UploadConnect.Nanoseconds()
	printJSON(r)
}

func association(ctx context.Context, ifname string) (backhaul.ParentAssociation, error) {
	if ifname == "" || strings.ContainsAny(ifname, "/ \t\r\n") {
		return backhaul.ParentAssociation{}, fmt.Errorf("invalid interface")
	}
	out, err := exec.CommandContext(ctx, "wpa_cli", "-p", "/var/run/wpa_supplicant", "-i", ifname, "status").Output()
	if err != nil {
		return backhaul.ParentAssociation{}, fmt.Errorf("wpa status: %w", err)
	}
	values := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			values[k] = strings.TrimSpace(v)
		}
	}
	if values["wpa_state"] != "COMPLETED" {
		return backhaul.ParentAssociation{}, fmt.Errorf("station is not associated")
	}
	mac, err := net.ParseMAC(values["bssid"])
	if err != nil || len(mac) != 6 {
		return backhaul.ParentAssociation{}, fmt.Errorf("invalid observed BSSID")
	}
	freq, err := strconv.ParseUint(values["freq"], 10, 16)
	if err != nil {
		return backhaul.ParentAssociation{}, fmt.Errorf("invalid observed frequency")
	}
	a := backhaul.ParentAssociation{SSID: values["ssid"], FrequencyMHz: uint16(freq)}
	copy(a.BSSID[:], mac)
	return a, nil
}

func fail(r *result, message string) {
	r.Error = message
	printJSON(*r)
	os.Exit(1)
}

func printJSON(r result) {
	_ = json.NewEncoder(os.Stdout).Encode(r)
}
