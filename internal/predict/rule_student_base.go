package predict

import _ "embed"

// The same synthetic V2 base used in the published rule-imitation runs.
// The private per-link residuals learn current deterministic severity in RAM.
//
//go:embed rule_student.bundle
var ruleStudentBase []byte

func BuiltinRuleStudentBundle() (*ModelBundle, error) {
	return ParseModelBundle(ruleStudentBase)
}
