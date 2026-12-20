package predict

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The archived fields are real T2 measurements. Removing age here is an
// offline intervention, and does not assert the T2 driver omitted the field.
func TestT2InactivityBoundsEncloseEveryAdmissibleAge(t *testing.T) {
	b, err := BuiltinRuleStudentBundle()
	if err != nil {
		t.Fatal(err)
	}
	model, err := DecodeV2Shadow(b)
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.Open("../../docs/validation/evidence/t2-ai5-controlled-root-2026-11-30/raw/predict-001.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	var count, certified, sameWinner int
	scan := bufio.NewScanner(input)
	for scan.Scan() {
		var row feedbackSample
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if !row.RF.Scored {
			continue
		}
		f := FeaturesV2(row.RF.Features)
		exact := model.Forward(f)
		if !slices.Equal(exact[:], row.RF.Logits) {
			t.Fatal("point score differs from T2 trace")
		}
		bounds := BoundInactivity(f, model)
		if bounds.CertifiedClass != nil {
			certified++
		}
		seen := map[uint8]bool{}
		for age := 0; age <= 256; age++ {
			f[10] = int16(age)
			out := model.Forward(f)
			seen[Argmax(out)] = true
			for k, x := range out {
				if x < bounds.Lower[k] || x > bounds.Upper[k] {
					t.Fatalf("unsafe enclosure row %d age %d", count, age)
				}
			}
			if c := bounds.CertifiedClass; c != nil && *c != Argmax(out) {
				t.Fatalf("unsafe class row %d age %d", count, age)
			}
		}
		if len(seen) == 1 {
			sameWinner++
		}
		count++
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 43 || certified != count {
		t.Fatalf("T2 point windows %d certified %d", count, certified)
	}
	t.Logf("historical point parity %d/%d; age-masked certified %d, abstained %d; exact same argmax across all ages %d", count, count, certified, count-certified, sameWinner)
}

func TestMissingAgeCannotSupplyReplayTeacher(t *testing.T) {
	m := new(MLPV2)
	m.B3[2] = 256
	bounds := BoundInactivity(FeaturesV2{}, m)
	encoded, err := json.Marshal(map[string]any{"rf": map[string]any{"trace_version": 4, "missing_inactivity": bounds, "score_reason": "station_inactivity_unreported"}})
	if err != nil {
		t.Fatal(err)
	}
	var r feedbackSample
	if err := json.Unmarshal(encoded, &r); err != nil {
		t.Fatal(err)
	}
	if !r.validShadowVersion(m) || bounds.CertifiedClass == nil || *bounds.CertifiedClass != 2 {
		t.Fatal("valid bounded window rejected")
	}
	r.RF.MissingAge.Upper[0]++
	if r.validShadowVersion(m) {
		t.Fatal("forged upper bound accepted")
	}
	r.RF.MissingAge.Upper[0]--
	if err := json.Unmarshal([]byte(`{"local_rules":{"Severity":0,"Triggered":0}}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.validShadowVersion(m) {
		t.Fatal("missing age supplied a deterministic training label")
	}
}
