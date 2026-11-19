package predict

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// DefaultWeightsPath is the on-device location of the weight file.
const DefaultWeightsPath = "/etc/wmeshd/weights.bin"

// Weight count: W1(16×17) + B1(16) + W2(8×16) + B2(8) + W3(3×8) + B3(3) = 451.
// Each weight is int16 (2 bytes), so the file is 902 bytes.
const (
	totalWeights   = Hidden1Size*InputSize + Hidden1Size + Hidden2Size*Hidden1Size + Hidden2Size + OutputSize*Hidden2Size + OutputSize
	weightsFileLen = totalWeights * 2 // 451 × 2 = 902 bytes
)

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

	return m, nil
}

// SaveWeights writes an MLP's weights to a binary file in the same
// layout that LoadWeights expects. This is a utility for tests and
// offline tooling; production routers receive pre-built weight files.
func SaveWeights(path string, m *MLP) error {
	data := make([]byte, weightsFileLen)
	off := 0

	for i := 0; i < Hidden1Size; i++ {
		for j := 0; j < InputSize; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W1[i][j]))
			off += 2
		}
	}
	for i := 0; i < Hidden1Size; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B1[i]))
		off += 2
	}
	for i := 0; i < Hidden2Size; i++ {
		for j := 0; j < Hidden1Size; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W2[i][j]))
			off += 2
		}
	}
	for i := 0; i < Hidden2Size; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B2[i]))
		off += 2
	}
	for i := 0; i < OutputSize; i++ {
		for j := 0; j < Hidden2Size; j++ {
			binary.LittleEndian.PutUint16(data[off:], uint16(m.W3[i][j]))
			off += 2
		}
	}
	for i := 0; i < OutputSize; i++ {
		binary.LittleEndian.PutUint16(data[off:], uint16(m.B3[i]))
		off += 2
	}

	return os.WriteFile(path, data, 0644)
}
