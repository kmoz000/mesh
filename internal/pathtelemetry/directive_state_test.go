package pathtelemetry

import (
	"bytes"
	"testing"
)

func TestDirectiveStateTLVRoundTripAndValidation(t *testing.T) {
	want := Extras{DirectiveState: DirectiveState{Present: true, HighestAcceptedID: 42, TrialActive: true}}
	wire, err := Append(nil, want)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != 12 || wire[0] != typeDirectiveState || wire[2] != 9 {
		t.Fatalf("unexpected TLV: %x", wire)
	}
	var got Extras
	if err := Parse(wire, &got); err != nil || got.DirectiveState != want.DirectiveState {
		t.Fatalf("round trip: %+v %v", got.DirectiveState, err)
	}
	zero, err := Append(nil, Extras{DirectiveState: DirectiveState{Present: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := Parse(zero, &got); err != nil || !got.DirectiveState.Present || got.DirectiveState.HighestAcceptedID != 0 {
		t.Fatalf("explicit zero lost: %+v %v", got.DirectiveState, err)
	}
	for name, bad := range map[string][]byte{
		"duplicate":           append(append([]byte(nil), wire...), wire...),
		"invalid active flag": append(append([]byte(nil), wire[:11]...), 2),
		"short value":         {typeDirectiveState, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0},
	} {
		before := got
		if err := Parse(bad, &got); err == nil || !bytes.Equal(gotBytes(got), gotBytes(before)) {
			t.Fatalf("%s accepted/mutated result: %v", name, err)
		}
	}
}

func gotBytes(e Extras) []byte { b, _ := Append(nil, e); return b }
