package wmproto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// meshLabel domain-separates the 802.11s SAE credential from transport keys
// and from the infrastructure AP/STA backhaul credential.
var meshLabel = []byte("WMSH-v0-80211s")

// MeshPSK derives the shared SAE password used by the secured 802.11s mesh.
// The result is never transmitted by the WantasticMesh control protocol.
func MeshPSK(masterKey []byte) (string, error) {
	if len(masterKey) != KeySize {
		return "", ErrKey
	}
	m := hmac.New(sha256.New, masterKey)
	m.Write(meshLabel)
	return hex.EncodeToString(m.Sum(nil)), nil
}
