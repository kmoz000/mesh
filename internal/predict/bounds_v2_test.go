package predict

import (
	"math/rand"
	"testing"
)

func TestClassBoundsMatchesFrozenArithmetic(t *testing.T) {
	bundle, err := BuiltinRuleStudentBundle()
	if err != nil {
		t.Fatal(err)
	}
	m, err := DecodeV2Shadow(bundle)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(19))
	for trial := 0; trial < 100; trial++ {
		var lo, hi FeaturesV2
		for i := range lo {
			lo[i] = int16(r.Intn(65536) - 32768)
			hi[i] = lo[i]
		}
		want := m.Forward(lo)
		a, b, err := m.ClassBounds(lo, hi)
		if err != nil || a != want || b != want {
			t.Fatalf("fixed input %d: got %v..%v, want %v", trial, a, b, want)
		}
		lo[0], hi[0] = -5, 5
		lo[10], hi[10] = 0, 256
		a, b, err = m.ClassBounds(lo, hi)
		if err != nil {
			t.Fatal(err)
		}
		sample := lo
		for x := lo[0]; x <= hi[0]; x++ {
			for y := lo[10]; y <= hi[10]; y++ {
				sample[0], sample[10] = x, y
				for j, score := range m.Forward(sample) {
					if score < a[j] || score > b[j] {
						t.Fatalf("sample %v: class %d outside %d..%d with %d", sample, j, a[j], b[j], score)
					}
				}
			}
		}
	}
	var lo, hi FeaturesV2
	lo[2] = 1
	if _, _, err := m.ClassBounds(lo, hi); err == nil {
		t.Fatal("reversed feature bounds accepted")
	}
}
