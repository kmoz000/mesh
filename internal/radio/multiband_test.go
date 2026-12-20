package radio

import "testing"

func TestMixedBandWiphyRequiresOperatingFrequencyForOverlappingChannel(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		r := Radio{Index: 3, Widths: []uint16{20, 80}}
		channels := []Channel{
			{Num: 1, Freq: 2412, MaxTxPower: 20},
			{Num: 1, Freq: 5955, MaxTxPower: 20},
		}
		if reverse {
			channels[0], channels[1] = channels[1], channels[0]
		}
		for _, ch := range channels {
			addChannel(&r, ch)
		}
		caps := Capabilities{Radios: []Radio{r}}
		if r.Band != BandUnknown || r.Known&KnownBand != 0 {
			t.Fatalf("parse order %v guessed an idle multi-band radio: %+v", reverse, r)
		}
		if err := caps.SupportsChannel(3, 1, 20); err != ErrChannel {
			t.Fatalf("parse order %v accepted ambiguous channel: %v", reverse, err)
		}
		setOperatingBand(&caps.Radios[0], 5955)
		if err := caps.SupportsChannel(3, 1, 20); err != nil {
			t.Fatalf("6 GHz channel 1 rejected: %v", err)
		}
		plan, err := planCSA(&caps.Radios[0], 1, 20)
		if err != nil || plan.primaryFreq != 5955 {
			t.Fatalf("CSA used wrong 6 GHz frequency: %+v %v", plan, err)
		}
		setOperatingBand(&caps.Radios[0], 2412)
		plan, err = planCSA(&caps.Radios[0], 1, 20)
		if err != nil || plan.primaryFreq != 2412 {
			t.Fatalf("CSA used wrong 2.4 GHz frequency: %+v %v", plan, err)
		}
	}
}

func TestMixedBandWiphyDoesNotTrustUnreportedOperatingFrequency(t *testing.T) {
	r := Radio{Index: 1, Widths: []uint16{20}}
	addChannel(&r, Channel{Num: 1, Freq: 2412})
	addChannel(&r, Channel{Num: 1, Freq: 5955})
	for _, freq := range []uint32{0, 9000, 0x10000} {
		setOperatingBand(&r, freq)
		if r.Band != BandUnknown || r.Known&KnownBand != 0 {
			t.Fatalf("invalid frequency %d selected a band: %+v", freq, r)
		}
	}
}
