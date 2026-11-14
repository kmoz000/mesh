package wmproto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
)

var nodeKeyLabel = []byte("WMSH-v0-node-key")

// NodeKey derives a transport key for simulations or a controller-only
// provisioning system. The derivation root MUST NOT be the shared wireless
// network key and MUST NOT be installed on agents: any holder can derive every
// node's key. Runtime deployment uses independently provisioned control keys.
func NodeKey(masterKey []byte, network NetworkID, node NodeID, keyID uint16) ([KeySize]byte, error) {
	var out [KeySize]byte
	if len(masterKey) != KeySize {
		return out, ErrKey
	}
	if network == (NetworkID{}) || node == (NodeID{}) {
		return out, ErrIdentity
	}
	h := hmac.New(sha256.New, masterKey)
	h.Write(nodeKeyLabel)
	h.Write(network[:])
	h.Write(node[:])
	var kid [2]byte
	binary.BigEndian.PutUint16(kid[:], keyID)
	h.Write(kid[:])
	h.Sum(out[:0])
	return out, nil
}
