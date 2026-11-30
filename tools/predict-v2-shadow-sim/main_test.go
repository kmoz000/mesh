package main

import "testing"

func TestSyntheticReplayIsDeterministicAndKeepsMissingness(t *testing.T) {
	a, err := run()
	if err != nil {
		t.Fatal(err)
	}
	b, err := run()
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("seeded replay changed: %+v vs %+v", a, b)
	}
	if a.NegativeEpisodes != 100 || a.SyntheticFadeEpisodes != 100 || a.MissingTXDurationSamples != 3200 || a.MissingSurveySamples != 3200 || a.ScoredSamples != 1800 || a.SyntheticFadeEarlyWarnings == 0 || a.NegativeFalseAlarmEpisodes != 0 || a.FieldAccuracyQualified {
		t.Fatalf("replay integrity or synthetic separation failed: %+v", a)
	}
}
