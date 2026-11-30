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
