package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type ftBSS struct {
	Config string
	BSSID  string
}

func ftConfig(base string, my, peer ftBSS, transportKey []byte, mdid string, overDS bool) (string, error) {
	local, le := net.ParseMAC(my.BSSID)
	other, re := net.ParseMAC(peer.BSSID)
	if le != nil || re != nil || len(local) != 6 || len(other) != 6 || local[0]&1 != 0 || other[0]&1 != 0 || my.BSSID == peer.BSSID || len(transportKey) != 32 {
		return "", errors.New("invalid FT key-holder identities")
	}
	if domain, err := hex.DecodeString(mdid); err != nil || len(domain) != 2 {
		return "", errors.New("invalid mobility domain")
	}
	base = strings.Replace(base, "wpa_key_mgmt=SAE\n", "wpa_key_mgmt=FT-SAE\n", 1)
	ds := 0
	if overDS {
		ds = 1
	}
	return base + fmt.Sprintf("mobility_domain=%s\nft_over_ds=%d\nnas_identifier=t2-%x\nr1_key_holder=%x\nr0kh=%s t2-%x %x\nr1kh=%s %s %x\npmk_r1_push=1\n",
		mdid, ds, []byte(local), []byte(local), other, []byte(other), transportKey, other, other, transportKey), nil
}

// The first BSS starts one hostapd with both configs. Its in-process RRB
// delivery lets the two authenticators exchange key-holder messages locally.
func pairFT(stage, role string, mine ftBSS) ([]string, error) {
	overDS := strings.HasSuffix(role, "-ds")
	role = strings.TrimSuffix(role, "-ds")
	if role != "a" && role != "b" {
		return nil, errors.New("unknown FT role")
	}
	peerRole := "b"
	if role == "b" {
		peerRole = "a"
	}
	keyfile := filepath.Join(stage, "ft-transport-key")
	if role == "a" {
		var k [32]byte
		if _, err := rand.Read(k[:]); err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyfile, k[:], 0600); err != nil {
			return nil, err
		}
	}
	receipt, err := json.Marshal(mine)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(stage, "ft-"+role)
	if err := os.WriteFile(path+".new", receipt, 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(path+".new", path); err != nil {
		return nil, err
	}
	fmt.Printf("FT_VIF_READY role=%s bssid=%s\n", role, mine.BSSID)
	deadline := time.Now().Add(10 * time.Second)
	var peer ftBSS
	for {
		raw, e := os.ReadFile(filepath.Join(stage, "ft-"+peerRole))
		if e == nil {
			if json.Unmarshal(raw, &peer) != nil || filepath.Dir(filepath.Dir(peer.Config)) != stage || filepath.Base(peer.Config) != "hostapd.conf" || peer.Config == mine.Config {
				return nil, errors.New("invalid paired FT BSS receipt")
			}
			break
		}
		if !errors.Is(e, os.ErrNotExist) || time.Now().After(deadline) {
			return nil, errors.New("paired FT BSS receipt unavailable")
		}
		time.Sleep(50 * time.Millisecond)
	}
	key, err := os.ReadFile(keyfile)
	if err != nil {
		return nil, err
	}
	base, err := os.ReadFile(mine.Config)
	if err != nil {
		return nil, err
	}
	domain := sha256.Sum256([]byte(stage))
	config, err := ftConfig(string(base), mine, peer, key, hex.EncodeToString(domain[:2]), overDS)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(mine.Config, []byte(config), 0600); err != nil {
		return nil, err
	}
	if role == "b" {
		return nil, os.WriteFile(filepath.Join(stage, "ft-b-configured"), nil, 0600)
	}
	for {
		if _, err := os.Stat(filepath.Join(stage, "ft-b-configured")); err == nil {
			return []string{mine.Config, peer.Config}, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("paired FT config unavailable")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
