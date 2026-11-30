package predict

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

// MLPV2 is a 27→16→8→3 integer network used only for shadow scoring.
// Its output is an uncalibrated class proposal, never a link-health action.
type MLPV2 struct {
	W1            [Hidden1Size][V2InputSize]int16
	B1            [Hidden1Size]int16
	W2            [Hidden2Size][Hidden1Size]int16
	B2            [Hidden2Size]int16
	W3            [OutputSize][Hidden2Size]int16
	B3            [OutputSize]int16
	WeightsSHA256 [32]byte
}

// DecodeV2Shadow accepts only a bundle already validated for the current
// feature schema. Loading from disk should use LoadModelBundle first.
func DecodeV2Shadow(bundle *ModelBundle) (*MLPV2, error) {
	if bundle == nil || bundle.Version != v2BundleVersion || bundle.SchemaHash != V2SchemaHash() || len(bundle.V2Weights) != v2WeightBytes {
		return nil, errors.New("predict: shadow model needs current verified V2 bundle")
	}
	m := new(MLPV2)
	m.WeightsSHA256 = sha256.Sum256(bundle.V2Weights)
	off := 0
	read := func() int16 {
		v := int16(binary.LittleEndian.Uint16(bundle.V2Weights[off:]))
		off += 2
		return v
	}
	for i := range m.W1 {
		for j := range m.W1[i] {
			m.W1[i][j] = read()
		}
	}
	for i := range m.B1 {
		m.B1[i] = read()
	}
	for i := range m.W2 {
		for j := range m.W2[i] {
			m.W2[i][j] = read()
		}
	}
	for i := range m.B2 {
		m.B2[i] = read()
	}
	for i := range m.W3 {
		for j := range m.W3[i] {
			m.W3[i][j] = read()
		}
	}
	for i := range m.B3 {
		m.B3[i] = read()
	}
	return m, nil
}

func (m *MLPV2) digestWeights() [32]byte {
	h := sha256.New()
	var buf [2]byte
	write := func(v int16) { binary.LittleEndian.PutUint16(buf[:], uint16(v)); _, _ = h.Write(buf[:]) }
	for i := range m.W1 {
		for _, v := range m.W1[i] {
			write(v)
		}
	}
	for _, v := range m.B1 {
		write(v)
	}
	for i := range m.W2 {
		for _, v := range m.W2[i] {
			write(v)
		}
	}
	for _, v := range m.B2 {
		write(v)
	}
	for i := range m.W3 {
		for _, v := range m.W3[i] {
			write(v)
		}
	}
	for _, v := range m.B3 {
		write(v)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// Forward is bit-exact integer inference with saturating ReLU hidden layers.
// It deliberately has no API that changes a live link class or action.
func (m *MLPV2) Forward(input FeaturesV2) [OutputSize]int32 {
	return m.output(m.hidden2(input))
}

func (m *MLPV2) output(h2 [Hidden2Size]int16) [OutputSize]int32 {
	var out [OutputSize]int32
	for i := range out {
		acc := int64(m.B3[i]) << 8
		for j := range h2 {
			acc += int64(m.W3[i][j]) * int64(h2[j])
		}
		out[i] = int32(acc >> 8)
	}
	return out
}

func (m *MLPV2) hidden2(input FeaturesV2) [Hidden2Size]int16 {
	var h1 [Hidden1Size]int16
	for i := range h1 {
		acc := int64(m.B1[i]) << 8
		for j := range input {
			acc += int64(m.W1[i][j]) * int64(input[j])
		}
		h1[i] = reluQ8(acc >> 8)
	}
	var h2 [Hidden2Size]int16
	for i := range h2 {
		acc := int64(m.B2[i]) << 8
		for j := range h1 {
			acc += int64(m.W2[i][j]) * int64(h1[j])
		}
		h2[i] = reluQ8(acc >> 8)
	}
	return h2
}

func reluQ8(v int64) int16 {
	if v < 0 {
		return 0
	}
	if v > 32767 {
		return 32767
	}
	return int16(v)
}

// V2WindowReady requires eight consecutive observations from one counter
// generation. A missing feature remains explicitly masked and is scorable.
func V2WindowReady(ring []ObservationV2) bool {
	if len(ring) < 8 {
		return false
	}
	window := ring[len(ring)-8:]
	for i := 1; i < len(window); i++ {
		if v2WindowBreak(window[i-1], window[i]) || window[i].DeltaMs == 0 || window[i].DeltaMs > 10000 {
			return false
		}
	}
	return true
}
