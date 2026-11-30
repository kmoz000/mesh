package predict

import "testing"

func TestRuleStudentScoresBeforeUsingTeacher(t *testing.T) {
	base := MLPV2{}
	base.B3[0] = 64
	var s RuleStudent
	var f FeaturesV2
	if got := s.Predict(&base, f); got != 0 {
		t.Fatalf("cold prediction %d", got)
	}
	s.Observe(&base, f, 2)
	if s.Stats.LastStudent != 0 || s.Stats.StudentErrors[2] != 1 || s.Stats.Updates != 1 {
		t.Fatalf("label leaked into prequential output: %+v", s.Stats)
	}
	for i := 0; i < 128; i++ {
		pre := s.Predict(&base, f)
		s.Observe(&base, f, 2)
		if s.Stats.LastStudent != pre {
			t.Fatalf("prediction mismatch at iteration %d: %d != %d", i, s.Stats.LastStudent, pre)
		}
	}
	if s.Stats.LastStudent != 2 || base.B3[0] != 64 || Argmax(base.Forward(f)) != 0 {
		t.Fatal("separate frozen head not preserved")
	}
	for i := 0; i < 10000; i++ {
		s.Observe(&base, f, uint8(i%3))
	}
	for _, row := range s.delta {
		for _, v := range row {
			if v > 256 || v < -256 {
				t.Fatalf("unbounded weight %d", v)
			}
		}
	}
	before := s
	s.Observe(&base, f, 255)
	if before != s {
		t.Fatal("unknown teacher updated student")
	}
}

func TestBoundedRulePriorAdaptsAcrossStrongFrozenMargins(t *testing.T) {
	for _, logits := range [][3]int32{{200000, 200001, -200000}, {0, 0, 0}, {-2147483648, 2147483647, 2147483646}} {
		if Argmax(logits) != Argmax(boundedRulePrior(logits)) {
			t.Fatalf("cold winner changed: %v", logits)
		}
	}
	base := MLPV2{B3: [3]int16{-196, 1593, -879}}
	var student RuleStudent
	legacy := RuleStudent{legacyPrior: true}
	var features FeaturesV2
	for _, teacher := range []uint8{0, 2, 1} {
		for i := 0; i < 16; i++ {
			student.Observe(&base, features, teacher)
			legacy.Observe(&base, features, teacher)
		}
		if c := student.Predict(&base, features); c != teacher {
			t.Fatalf("student failed to follow a sustained teacher change to %d: %d", teacher, c)
		}
		if c := legacy.Predict(&base, features); c != 1 {
			t.Fatalf("historical pre-scaling result changed: %d", c)
		}
	}
}
