package wmproto

import "testing"

func TestNodeKeyIdentityAndDomainSeparation(t *testing.T) {
	master := make([]byte, KeySize)
	for i := range master {
		master[i] = byte(i + 1)
	}
	network := NetworkID{1, 2, 3, 4, 5, 6, 7, 8}
	a, err := NodeKey(master, network, NodeID{1}, 7)
	if err != nil {
		t.Fatal(err)
	}
	a2, _ := NodeKey(master, network, NodeID{1}, 7)
	b, _ := NodeKey(master, network, NodeID{2}, 7)
	c, _ := NodeKey(master, network, NodeID{1}, 8)
	if a != a2 {
		t.Fatal("node key derivation is not deterministic")
	}
	if a == b || a == c {
		t.Fatal("node identity and key id must domain-separate transport keys")
	}
	psk, err := BackhaulPSK(master)
	if err != nil {
		t.Fatal(err)
	}
	if psk == "" {
		t.Fatal("backhaul key is empty")
	}
}

func TestNodeKeyRejectsInvalidInputs(t *testing.T) {
	master := make([]byte, KeySize)
	if _, err := NodeKey(master[:KeySize-1], NetworkID{1}, NodeID{1}, 1); err != ErrKey {
		t.Fatalf("short master: got %v want ErrKey", err)
	}
	if _, err := NodeKey(master, NetworkID{}, NodeID{1}, 1); err != ErrIdentity {
		t.Fatalf("empty network: got %v want ErrIdentity", err)
	}
	if _, err := NodeKey(master, NetworkID{1}, NodeID{}, 1); err != ErrIdentity {
		t.Fatalf("empty node: got %v want ErrIdentity", err)
	}
}
