package wmproto

import "testing"

func TestMeshPSKDomainSeparated(t *testing.T) {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	mesh, err := MeshPSK(key)
	if err != nil {
		t.Fatal(err)
	}
	backhaul, err := BackhaulPSK(key)
	if err != nil {
		t.Fatal(err)
	}
	if len(mesh) != 64 || mesh == backhaul {
		t.Fatalf("mesh credential is not correctly shaped/domain-separated")
	}
	if _, err := MeshPSK(key[:len(key)-1]); err == nil {
		t.Fatal("short master key accepted")
	}
}
