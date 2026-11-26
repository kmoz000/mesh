package predict

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// DefaultWeightsPath is the on-device location of the weight file.
const DefaultWeightsPath = "/etc/wmeshd/model.wmesh"

// Weight count: W1(16×17) + B1(16) + W2(8×16) + B2(8) + W3(3×8) + B3(3) = 451.
// Each weight is int16 (2 bytes), so the file is 902 bytes.
const (
	totalWeights    = Hidden1Size*InputSize + Hidden1Size + Hidden2Size*Hidden1Size + Hidden2Size + OutputSize*Hidden2Size + OutputSize
	weightsFileLen  = totalWeights * 2 // 451 × 2 = 902 bytes
	bundleHeaderLen = 48
	bundleFileLen   = bundleHeaderLen + weightsFileLen
	bundleVersion   = 1
)

var bundleMagic = [8]byte{'W', 'M', 'E', 'S', 'H', 'M', 'L', '1'}

// BundleWeights adds a versioned header and SHA-256 payload digest to the
// compact research weights. This detects corruption and feature-layout drift;
// provenance and authenticity still require an external signed release.
func BundleWeights(raw []byte) ([]byte, error) {
	if len(raw) != weightsFileLen {
		return nil, fmt.Errorf("predict: raw weights are %d bytes, want %d", len(raw), weightsFileLen)
	}
	data := make([]byte, bundleFileLen)
	copy(data[:8], bundleMagic[:])
	binary.LittleEndian.PutUint16(data[8:10], bundleVersion)
	binary.LittleEndian.PutUint16(data[10:12], InputSize)
	binary.LittleEndian.PutUint16(data[12:14], totalWeights)
	digest := sha256.Sum256(raw)
	copy(data[16:48], digest[:])
	copy(data[bundleHeaderLen:], raw)
	return data, nil
}

// LoadVerifiedWeights accepts only the versioned bundle used by the daemon.
// A missing file returns (nil, nil), like LoadWeights. A raw 902-byte file is
// deliberately rejected so accidental deployment cannot bypass integrity and
// feature-schema checks.
func LoadVerifiedWeights(path string) (*MLP, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("predict: open model bundle: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("predict: stat model bundle: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != bundleFileLen {
		return nil, fmt.Errorf("predict: model bundle is %d bytes, want %d (raw weights are not deployable)", info.Size(), bundleFileLen)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("predict: model bundle must not be group or world writable")
	}
	var data [bundleFileLen]byte
	if _, err := io.ReadFull(f, data[:]); err != nil {
		return nil, fmt.Errorf("predict: read model bundle: %w", err)
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return nil, errors.New("predict: model bundle changed while being read")
	}
	if string(data[:8]) != string(bundleMagic[:]) ||
		binary.LittleEndian.Uint16(data[8:10]) != bundleVersion ||
		binary.LittleEndian.Uint16(data[10:12]) != InputSize ||
		binary.LittleEndian.Uint16(data[12:14]) != totalWeights ||
		binary.LittleEndian.Uint16(data[14:16]) != 0 {
		return nil, errors.New("predict: unsupported model bundle or feature layout")
	}
	digest := sha256.Sum256(data[bundleHeaderLen:])
	if string(data[16:48]) != string(digest[:]) {
		return nil, errors.New("predict: model bundle checksum mismatch")
	}
	return decodeWeights(data[bundleHeaderLen:]), nil
}

// LoadWeights reads a binary weight file containing int16 values in
// little-endian order. The file is exactly 902 bytes (451 weights × 2).
//
// Layout (row-major): W1[16][17], B1[16], W2[8][16], B2[8], W3[3][8], B3[3].
//
// Returns (nil, nil) if the file does not exist — the caller should
// fall back to rules-only mode. Returns an error for any other I/O
// failure or if the file size is wrong.
func LoadWeights(path string) (*MLP, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("predict: read weights: %w", err)
	}

	if len(data) != weightsFileLen {
		return nil, fmt.Errorf("predict: weights file is %d bytes, want %d", len(data), weightsFileLen)
	}

	return decodeWeights(data), nil
}

func decodeWeights(data []byte) *MLP {
	m := new(MLP)
	off := 0

	// W1 [16][17]
	for i := 0; i < Hidden1Size; i++ {
		for j := 0; j < InputSize; j++ {
			m.W1[i][j] = int16(binary.LittleEndian.Uint16(data[off:]))
			off += 2
		}
	}
	// B1 [16]
	for i := 0; i < Hidden1Size; i++ {
		m.B1[i] = int16(binary.LittleEndian.Uint16(data[off:]))
		off += 2
	}
	// W2 [8][16]
	for i := 0; i < Hidden2Size; i++ {
		for j := 0; j < Hidden1Size; j++ {
			m.W2[i][j] = int16(binary.LittleEndian.Uint16(data[off:]))
			off += 2
		}
	}
	// B2 [8]
	for i := 0; i < Hidden2Size; i++ {
		m.B2[i] = int16(binary.LittleEndian.Uint16(data[off:]))
		off += 2
	}
	// W3 [3][8]
	for i := 0; i < OutputSize; i++ {
		for j := 0; j < Hidden2Size; j++ {
			m.W3[i][j] = int16(binary.LittleEndian.Uint16(data[off:]))
			off += 2
		}
	}
	// B3 [3]
	for i := 0; i < OutputSize; i++ {
		m.B3[i] = int16(binary.LittleEndian.Uint16(data[off:]))
		off += 2
	}

	return m
}
