package predict

// RuleStudent imitates current CheckRules severity within one radio/peer
// session. It never changes the frozen network or estimates a future outcome.
type RuleStudent struct {
	legacyPrior bool // reproduce traces from versions before bounded prior scaling
	delta       [OutputSize][Hidden2Size + 1]int16
	Stats       RuleStudentStats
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

const RuleStudentVersion = 2

// Center very large, uncalibrated base logits and compress their range to a
// single Q8.8 unit. Rounding away from zero preserves the frozen winner even
// when two large logits differ by only one count. The learned bias alone can
// now correct an arbitrarily confident but consistently wrong base prediction.
func boundedRulePrior(logits [OutputSize]int32) [OutputSize]int32 {
	high := max(logits[0], logits[1], logits[2])
	low := min(logits[0], logits[1], logits[2])
	span := int64(high) - int64(low)
	if span <= 256 {
		return logits
	}
	for i, raw := range logits {
		gap := int64(high) - int64(raw)
		logits[i] = -int32((gap*256 + span - 1) / span)
	}
	return logits
}

func (s *RuleStudent) score(base *MLPV2, features FeaturesV2) (frozen, logits [OutputSize]int32, x [Hidden2Size + 1]int64) {
	h := base.hidden2(features)
	frozen = base.output(h)
	logits = frozen
	if !s.legacyPrior {
		logits = boundedRulePrior(logits)
	}
	scale := int16(256)
	for _, v := range h {
		scale = max(scale, v)
	}
	for j, v := range h {
		x[j] = int64(v) * 256 / int64(scale)
	}
	x[Hidden2Size] = 256
	for j, v := range x {
		for k := range logits {
			logits[k] += int32(int64(s.delta[k][j]) * v / 256)
		}
	}
	return frozen, logits, x
}

// Predict returns the current student class without changing its weights.
func (s *RuleStudent) Predict(base *MLPV2, features FeaturesV2) uint8 {
	if base == nil {
		return SeverityHealthy
	}
	_, logits, _ := s.score(base, features)
	return Argmax(logits)
}

// Observe predicts before the supplied label is used. The bounded multiclass
// passive-aggressive update enforces a 0.25 logit margin against the strongest
// competing class. All features, steps and residual coefficients are Q8.8.
func (s *RuleStudent) Observe(base *MLPV2, features FeaturesV2, teacher uint8) {
	if base == nil || teacher >= OutputSize {
		return
	}
	frozen, logits, x := s.score(base, features)
	var norm int64
	for _, v := range x {
		norm += v * v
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
