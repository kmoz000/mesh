package predict

// RuleStudent imitates current CheckRules severity within one radio/peer
// session. It never changes the frozen network or estimates a future outcome.
type RuleStudent struct {
	delta [OutputSize][Hidden2Size + 1]int16
	Stats RuleStudentStats
}

type RuleStudentStats struct {
	Examples      [OutputSize]uint64 `json:"examples_by_teacher_class"`
	FrozenErrors  [OutputSize]uint64 `json:"frozen_errors_by_teacher_class"`
	StudentErrors [OutputSize]uint64 `json:"preupdate_student_errors_by_teacher_class"`
	Updates       uint64             `json:"updates"`
	LastFrozen    uint8              `json:"last_frozen_class"`
	LastStudent   uint8              `json:"last_preupdate_student_class"`
	LastTeacher   uint8              `json:"last_teacher_class"`
}

// Predict returns the current student class without changing its weights.
// Callers must record this before Observe to obtain a causal replay.
func (s *RuleStudent) Predict(base *MLPV2, features FeaturesV2) uint8 {
	if base == nil {
		return SeverityHealthy
	}
	h := base.hidden2(features)
	logits := base.output(h)
	scale := int16(256)
	for _, v := range h {
		if v > scale {
			scale = v
		}
	}
	for j, v := range h {
		x := int64(v) * 256 / int64(scale)
		for k := range logits {
			logits[k] += int32(int64(s.delta[k][j]) * x / 256)
		}
	}
	for k := range logits {
		logits[k] += int32(s.delta[k][Hidden2Size])
	}
	return Argmax(logits)
}

// Observe predicts before the supplied label is used. The bounded multiclass
// passive-aggressive update enforces a 0.25 logit margin against the strongest
// competing class. All features, steps and residual coefficients are Q8.8.
func (s *RuleStudent) Observe(base *MLPV2, features FeaturesV2, teacher uint8) {
	if base == nil || teacher >= OutputSize {
		return
	}
	h := base.hidden2(features)
	frozen := base.output(h)
	logits := frozen
	var x [Hidden2Size + 1]int64
	scale := int16(256)
	for _, v := range h {
		if v > scale {
			scale = v
		}
	}
	x[Hidden2Size] = 256
	for j, v := range h {
		x[j] = int64(v) * 256 / int64(scale)
	}
	var norm int64
	for j, v := range x {
		norm += v * v
		for k := range logits {
			logits[k] += int32(int64(s.delta[k][j]) * v / 256)
		}
	}
	f, student := Argmax(frozen), Argmax(logits)
	s.Stats.Examples[teacher]++
	if f != teacher {
		s.Stats.FrozenErrors[teacher]++
	}
	if student != teacher {
		s.Stats.StudentErrors[teacher]++
	}
	s.Stats.LastFrozen, s.Stats.LastStudent, s.Stats.LastTeacher = f, student, teacher
	other := (teacher + 1) % OutputSize
	for k := uint8(0); k < OutputSize; k++ {
		if k != teacher && logits[k] > logits[other] {
			other = k
		}
	}
	loss := 64 + int64(logits[other]) - int64(logits[teacher])
	if loss <= 0 {
		return
	}
	step := min(int64(64), (loss*256*256+norm)/(2*norm))
	changed := false
	for j, v := range x {
		d := int16((step*v + 128) / 256)
		up := min(int16(256), s.delta[teacher][j]+d)
		down := max(int16(-256), s.delta[other][j]-d)
		changed = changed || up != s.delta[teacher][j] || down != s.delta[other][j]
		s.delta[teacher][j], s.delta[other][j] = up, down
	}
	if changed {
		s.Stats.Updates++
	}
}
