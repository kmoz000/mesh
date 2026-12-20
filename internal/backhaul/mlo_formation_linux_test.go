//go:build linux

package backhaul

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMLOFormationRollbackOnlyOwnsCreatedMembers(t *testing.T) {
	first := mloMemberReceipt{MLOLinkConfig{IfName: "wmbhml0", PhyName: "phy3"}, 21, 20}
	second := mloMemberReceipt{MLOLinkConfig{IfName: "wmbhml1", PhyName: "phy4"}, 22, 20}
	for _, tc := range []struct {
		name       string
		created    []mloMemberReceipt
		replace    bool
		foreign    bool
		wantDelete []int
		wantRemove []string
		wantErr    bool
	}{
		{"first ADD failed", nil, false, false, nil, nil, false},
		{"second ADD collided", []mloMemberReceipt{first}, false, false, []int{21}, []string{"wmbhml0"}, false},
		{"second registration foreign", []mloMemberReceipt{first, second}, false, true, []int{21}, []string{"wmbhml0"}, true},
		{"second netdev replaced", []mloMemberReceipt{first, second}, true, false, []int{21}, []string{"wmbhml0"}, true},
		{"both attempted, one registered", []mloMemberReceipt{first, second}, false, false, []int{22, 21}, []string{"wmbhml0"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := map[string]bool{"wmbhml0": true, "foreign": true}
			if tc.foreign {
				active["wmbhml1"] = true
			}
			var deleted []int
			var removed []string
			lookup := func(link MLOLinkConfig) (mloMemberReceipt, error) {
				if link == first.link {
					return first, nil
				}
				got := second
				if tc.replace {
					got.index++
				}
				return got, nil
			}
			request := func(cmd string, _ time.Duration) (string, error) {
				switch {
				case cmd == "INTERFACES":
					var list []string
					for k := range active {
						list = append(list, k)
					}
					return strings.Join(list, "\n"), nil
				case strings.HasSuffix(cmd, " LIST_NETWORKS"):
					return "network id / ssid / bssid / flags\n0\twmesh\tany\t[CURRENT]\n", nil
				case cmd == "IFNAME=wmbhml0 GET_NETWORK 0 id_str":
					return qc("ours"), nil
				case cmd == "IFNAME=wmbhml1 GET_NETWORK 0 id_str":
					return qc("theirs"), nil
				case strings.HasPrefix(cmd, "INTERFACE_REMOVE "):
					name := strings.TrimPrefix(cmd, "INTERFACE_REMOVE ")
					delete(active, name)
					removed = append(removed, name)
					return "OK", nil
				}
				return "", errors.New("unexpected command: " + cmd)
			}
			err := rollbackMLOFormation(tc.created, "ours", lookup, request, func(ix int) error { deleted = append(deleted, ix); return nil })
			if (err != nil) != tc.wantErr || !reflect.DeepEqual(deleted, tc.wantDelete) || !reflect.DeepEqual(removed, tc.wantRemove) || !active["foreign"] {
				t.Fatalf("err=%v deleted=%v deregistered=%v", err, deleted, removed)
			}
		})
	}
}

func TestMLOAutomaticRecoveryRequiresUniqueSecuredProfile(t *testing.T) {
	const list = "network id / ssid / bssid / flags\n0\twmesh\tany\t[CURRENT]\n"
	responses := map[string]string{"LIST_NETWORKS": list, "GET_NETWORK 0 ssid": qc("wmesh"),
		"GET_NETWORK 0 key_mgmt": "SAE", "GET_NETWORK 0 ieee80211w": "2", "GET_NETWORK 0 bssid": "any"}
	read := func(cmd string, _ time.Duration) (string, error) {
		return responses[strings.TrimPrefix(cmd, "IFNAME=ml1 ")], nil
	}
	if err := checkMLOProfile(read, "ml1", "wmesh"); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"LIST_NETWORKS": list + "1\tforeign\tany\t\n", "GET_NETWORK 0 ssid": qc("foreign"), "GET_NETWORK 0 key_mgmt": "WPA-PSK", "GET_NETWORK 0 ieee80211w": "1"} {
		old := responses[field]
		responses[field] = value
		if checkMLOProfile(read, "ml1", "wmesh") == nil {
			t.Fatalf("accepted %s = %q", field, value)
		}
		responses[field] = old
	}
}

// A stale preflight can reach FormMLO with a foreign registration while the
// matching kernel vdev is absent. Exercise the actual public entry point.
func TestMLOFormPreservesPreexistingSupplicantRegistration(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "iw")
	marker := filepath.Join(dir, "called")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	path := shortSupplicantSocketPath(t)
	server, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	commands := make(chan string, 8)
	go func() {
		b := make([]byte, 1024)
		for {
			n, peer, err := server.ReadFromUnix(b)
			if err != nil {
				return
			}
			command := string(b[:n])
			commands <- command
			_, _ = server.WriteToUnix([]byte("xxfmlone\n"), peer)
		}
	}()
	c := mloTestConfig()
	c.GlobalCtrl = path
	c.Links[0].IfName, c.Links[1].IfName = "xxfmlone", "xxfmltwo"
	if _, err := FormMLO(c, time.Second); err == nil || !strings.Contains(err.Error(), "supplicant slot") {
		t.Fatalf("wrong refusal: %v", err)
	}
	if len(commands) != 1 || <-commands != "INTERFACES" {
		t.Fatal("existing registration was mutated")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("called iw after a collision")
	}
}
