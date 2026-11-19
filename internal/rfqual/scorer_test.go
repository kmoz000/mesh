package rfqual

import "testing"

func TestScoreGoldenValues(t *testing.T) {
	// Golden values computed step-by-step per the formula.
	// snr_score = clamp(snrDB-10, 0, 40) * 250
	// rate_score = clamp(txRateKbps/100, 0, 10000)   [integer division]
	// free_pct = 255 - busyPct
	// retry_factor = 1000 - clamp(retryPermil*4, 0, 1000)
	// composite = (snr_score/2 + rate_score/2) * free_pct / 255 * retry_factor / 1000
	tests := []struct {
		name        string
		snrDB       int8
		txRateKbps  uint16
		busyPct     uint8
		retryPermil uint8
		want        int32
	}{
		{"all-zero", 0, 0, 0, 0, 0},
		// snr=20→snrScore=5000; rate=0; (5000/2+0)*255/255*1000/1000 = 2500
		{"snr-only-30dB", 30, 0, 0, 0, 2500},
		// snr=0→snrScore=0; (0/2+0)*255/255*1000/1000 = 0
		{"snr-at-floor", 10, 0, 0, 0, 0},
		{"snr-below-floor", 5, 0, 0, 0, 0},
		// snr=40→snrScore=10000; (10000/2+0)*255/255*1000/1000 = 5000
		{"snr-at-ceiling", 50, 0, 0, 0, 5000},
		{"snr-above-ceiling", 60, 0, 0, 0, 5000},
		// snr=0→0; rate=10000/100=100; (0/2+100/2)*255/255*1000/1000 = 50
		{"rate-only", 10, 10000, 0, 0, 50},
		// snr=0; rate=65535/100=655; (0/2+655/2)*255/255*1000/1000 = 327
		{"rate-capped", 10, 65535, 0, 0, 327},
		// snr=20→5000; rate=100; (5000/2+100/2)*255/255*1000/1000 = 2550
		{"snr30-rate10k", 30, 10000, 0, 0, 2550},
		// busy=255→free=0 → composite=0
		{"fully-busy-channel", 30, 10000, 255, 0, 0},
		// free=128; (5000/2+100/2)*128/255*1000/1000 = 2550*128/255 = 1280
		{"half-busy-channel", 30, 10000, 127, 0, 1280},
		// retry=250→penalty=1000→factor=0 → composite=0
		{"max-retries", 30, 10000, 0, 250, 0},
		// retry=125→penalty=500→factor=500; (5000/2+100/2)*255/255*500/1000 = 2550*500/1000 = 1275
		{"moderate-retries", 30, 10000, 0, 125, 1275},
		// snr=-10→clamp(-20,0,40)=0; rate=100; (0/2+100/2)*255/255*1000/1000 = 50
		{"negative-snr", -10, 10000, 0, 0, 50},
		{"deeply-negative-snr", -128, 10000, 0, 0, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Score(tt.snrDB, tt.txRateKbps, tt.busyPct, tt.retryPermil)
			if got != tt.want {
				t.Errorf("Score(%d, %d, %d, %d) = %d, want %d",
					tt.snrDB, tt.txRateKbps, tt.busyPct, tt.retryPermil, got, tt.want)
			}
		})
	}
}

func TestScoreRange(t *testing.T) {
	// Score must always be in [0, 10000].
	for _, snr := range []int8{-128, -50, 0, 10, 20, 30, 40, 50, 127} {
		for _, rate := range []uint16{0, 100, 1000, 10000, 65535} {
			for _, busy := range []uint8{0, 50, 128, 200, 255} {
				for _, retry := range []uint8{0, 50, 125, 250, 255} {
					s := Score(snr, rate, busy, retry)
					if s < 0 || s > 10000 {
						t.Fatalf("Score(%d,%d,%d,%d) = %d out of range", snr, rate, busy, retry, s)
					}
				}
			}
		}
	}
}

func TestScoreMonotonicSNR(t *testing.T) {
	// Better SNR should give >= score (non-strict due to clamping).
	for snr := int8(-128); snr < 127; snr++ {
		a := Score(snr, 5000, 50, 25)
		b := Score(snr+1, 5000, 50, 25)
		if b < a {
			t.Fatalf("not monotonic in SNR: Score(%d,...)=%d > Score(%d,...)=%d",
				snr, a, snr+1, b)
		}
	}
}

func TestScoreMonotonicRate(t *testing.T) {
	prev := Score(25, 0, 50, 25)
	for rate := uint16(1); rate != 0; rate++ {
		cur := Score(25, rate, 50, 25)
		if cur < prev {
			t.Fatalf("not monotonic in rate: Score(25,%d,...)=%d > Score(25,%d,...)=%d",
				rate-1, prev, rate, cur)
		}
		prev = cur
	}
}

func TestScoreMonotonicBusy(t *testing.T) {
	// Higher busy% → worse (lower) score.
	for busy := uint8(0); busy < 255; busy++ {
		a := Score(25, 5000, busy, 25)
		b := Score(25, 5000, busy+1, 25)
		if b > a {
			t.Fatalf("not monotonic in busy: Score(25,5000,%d,25)=%d < Score(25,5000,%d,25)=%d",
				busy, a, busy+1, b)
		}
	}
}

func TestScoreMonotonicRetry(t *testing.T) {
	// Higher retry → worse (lower) score.
	for retry := uint8(0); retry < 255; retry++ {
		a := Score(25, 5000, 50, retry)
		b := Score(25, 5000, 50, retry+1)
		if b > a {
			t.Fatalf("not monotonic in retry: Score(25,5000,50,%d)=%d < Score(25,5000,50,%d)=%d",
				retry, a, retry+1, b)
		}
	}
}

func TestShouldSwitch(t *testing.T) {
	tests := []struct {
		current, candidate, hyst int32
		want                     bool
	}{
		{1000, 1500, 400, true},
		{1000, 1399, 400, false},
		{1000, 1400, 400, true},
		{5000, 5000, 0, true},
		{5000, 4999, 0, false},
		{5000, 5001, 1, true},
		{5000, 5001, 2, false},
		{0, 0, 0, true},
		{0, 0, 1, false},
	}
	for _, tt := range tests {
		got := ShouldSwitch(tt.current, tt.candidate, tt.hyst)
		if got != tt.want {
			t.Errorf("ShouldSwitch(%d, %d, %d) = %v want %v",
				tt.current, tt.candidate, tt.hyst, got, tt.want)
		}
	}
}
