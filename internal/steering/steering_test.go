package steering

import (
	"strings"
	"testing"
)

func TestMACString(t *testing.T) {
	tests := []struct {
		mac  [6]byte
		want string
	}{
		{[6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}, "aa:bb:cc:dd:ee:ff"},
		{[6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, "00:11:22:33:44:55"},
		{[6]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, "00:00:00:00:00:00"},
		{[6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, "ff:ff:ff:ff:ff:ff"},
		{[6]byte{0x02, 0x00, 0x5e, 0x10, 0x00, 0x01}, "02:00:5e:10:00:01"},
	}
	for _, tt := range tests {
		got := MACString(tt.mac)
		if got != tt.want {
			t.Errorf("MACString(%x) = %q, want %q", tt.mac, got, tt.want)
		}
		// Must be lowercase.
		if got != strings.ToLower(got) {
			t.Errorf("MACString(%x) = %q is not lowercase", tt.mac, got)
		}
	}
}

func TestCommandOneTarget(t *testing.T) {
	r := Request{
		StaMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Targets: []Target{{
			BSSID:     [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55},
			OperClass: 81,
			Channel:   6,
			PhyType:   7,
		}},
	}
	got := r.Command()
	want := "BSS_TM_REQ aa:bb:cc:dd:ee:ff neighbor=00:11:22:33:44:55,0x0000,81,6,7"
	if got != want {
		t.Fatalf("Command() one target:\n got %q\nwant %q", got, want)
	}
}

func TestCommandMultipleTargets(t *testing.T) {
	r := Request{
		StaMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Targets: []Target{
			{BSSID: [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, OperClass: 81, Channel: 6, PhyType: 7},
			{BSSID: [6]byte{0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb}, OperClass: 128, Channel: 36, PhyType: 9},
		},
	}
	got := r.Command()
	// Both neighbor= parameters must appear.
	if !strings.Contains(got, "neighbor=00:11:22:33:44:55,0x0000,81,6,7") {
		t.Errorf("missing first neighbor in %q", got)
	}
	if !strings.Contains(got, "neighbor=66:77:88:99:aa:bb,0x0000,128,36,9") {
		t.Errorf("missing second neighbor in %q", got)
	}
	// Must start with BSS_TM_REQ and the station MAC.
	if !strings.HasPrefix(got, "BSS_TM_REQ aa:bb:cc:dd:ee:ff ") {
		t.Errorf("bad prefix: %q", got)
	}
}

func TestCommandPreferred(t *testing.T) {
	r := Request{
		StaMAC:    [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Preferred: true,
	}
	got := r.Command()
	if !strings.Contains(got, " pref=1") {
		t.Errorf("pref=1 missing: %q", got)
	}
}

func TestCommandDisassocTimer(t *testing.T) {
	r := Request{
		StaMAC:        [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		DisassocTimer: 10,
	}
	got := r.Command()
	if !strings.Contains(got, " disassoc_timer=10") {
		t.Errorf("disassoc_timer missing: %q", got)
	}
}

func TestCommandAbridged(t *testing.T) {
	r := Request{
		StaMAC:   [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Abridged: true,
	}
	got := r.Command()
	if !strings.Contains(got, " abridged=1") {
		t.Errorf("abridged=1 missing: %q", got)
	}
}

func TestCommandValidInterval(t *testing.T) {
	r := Request{
		StaMAC:        [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		ValidInterval: 255,
	}
	got := r.Command()
	if !strings.Contains(got, " valid_int=255") {
		t.Errorf("valid_int missing: %q", got)
	}
}

func TestCommandZeroTargets(t *testing.T) {
	r := Request{
		StaMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
	}
	got := r.Command()
	want := "BSS_TM_REQ aa:bb:cc:dd:ee:ff"
	if got != want {
		t.Fatalf("zero-target Command():\n got %q\nwant %q", got, want)
	}
}

func TestCommandFullExample(t *testing.T) {
	// Match the hostapd example from the spec:
	// BSS_TM_REQ aa:bb:cc:dd:ee:ff neighbor=00:11:22:33:44:55,0x0000,81,6,7 pref=1 disassoc_timer=10 abridged=1
	r := Request{
		StaMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Targets: []Target{{
			BSSID:     [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55},
			OperClass: 81,
			Channel:   6,
			PhyType:   7,
		}},
		Preferred:     true,
		DisassocTimer: 10,
		Abridged:      true,
	}
	got := r.Command()
	want := "BSS_TM_REQ aa:bb:cc:dd:ee:ff neighbor=00:11:22:33:44:55,0x0000,81,6,7 pref=1 disassoc_timer=10 abridged=1"
	if got != want {
		t.Fatalf("full example:\n got %q\nwant %q", got, want)
	}
}

func TestCommandNoTrailingOrDoubleSpaces(t *testing.T) {
	cases := []Request{
		{StaMAC: [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}},
		{StaMAC: [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}, Preferred: true, Abridged: true},
		{
			StaMAC: [6]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
			Targets: []Target{
				{BSSID: [6]byte{0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f}, OperClass: 115, Channel: 36, PhyType: 9},
			},
			DisassocTimer: 5,
			ValidInterval: 100,
		},
	}
	for i, r := range cases {
		got := r.Command()
		if strings.HasSuffix(got, " ") {
			t.Errorf("case %d: trailing space in %q", i, got)
		}
		if strings.Contains(got, "  ") {
			t.Errorf("case %d: double space in %q", i, got)
		}
		if !strings.HasPrefix(got, "BSS_TM_REQ ") {
			t.Errorf("case %d: bad prefix: %q", i, got)
		}
	}
}

func TestOperatingClass(t *testing.T) {
	tests := []struct {
		band     uint8
		widthMHz uint16
		want     uint8
	}{
		// 2.4 GHz
		{1, 20, 81},
		{1, 40, 81},
		// 5 GHz
		{2, 20, 115},
		{2, 40, 115},
		{2, 80, 128},
		{2, 160, 128},
		// 6 GHz
		{3, 20, 131},
		{3, 40, 132},
		{3, 80, 133},
		{3, 160, 134},
		{3, 320, 137},
		// unknown
		{0, 20, 0},
		{4, 80, 0},
	}
	for _, tt := range tests {
		got := OperatingClass(tt.band, tt.widthMHz)
		if got != tt.want {
			t.Errorf("OperatingClass(%d, %d) = %d, want %d", tt.band, tt.widthMHz, got, tt.want)
		}
	}
}

func TestPhyType(t *testing.T) {
	tests := []struct {
		band     uint8
		widthMHz uint16
		want     uint8
	}{
		{1, 20, 7},   // 2.4 GHz -> HT
		{1, 40, 7},   // 2.4 GHz -> HT
		{2, 20, 9},   // 5 GHz -> VHT
		{2, 80, 9},   // 5 GHz -> VHT
		{2, 160, 14}, // 5 GHz wide -> HE
		{3, 80, 15},  // 6 GHz -> EHT
		{3, 320, 15}, // 6 GHz -> EHT
		{0, 20, 7},   // unknown -> safe default HT
	}
	for _, tt := range tests {
		got := PhyType(tt.band, tt.widthMHz)
		if got != tt.want {
			t.Errorf("PhyType(%d, %d) = %d, want %d", tt.band, tt.widthMHz, got, tt.want)
		}
	}
}

func TestAppendUint8(t *testing.T) {
	tests := []struct {
		v    uint8
		want string
	}{
		{0, "0"},
		{7, "7"},
		{81, "81"},
		{128, "128"},
		{255, "255"},
	}
	for _, tt := range tests {
		got := string(appendUint8(nil, tt.v))
		if got != tt.want {
			t.Errorf("appendUint8(%d) = %q, want %q", tt.v, got, tt.want)
		}
	}
}

func TestErrUnsupported(t *testing.T) {
	if ErrUnsupported == nil {
		t.Fatal("ErrUnsupported is nil")
	}
	if ErrUnsupported.Error() != "steering: unsupported platform" {
		t.Errorf("unexpected error message: %q", ErrUnsupported.Error())
	}
}

// --- benchmarks (paper hot-path numbers) ---

func BenchmarkCommand(b *testing.B) {
	b.ReportAllocs()
	r := Request{
		StaMAC: [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Targets: []Target{
			{BSSID: [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}, OperClass: 81, Channel: 6, PhyType: 7},
			{BSSID: [6]byte{0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb}, OperClass: 128, Channel: 36, PhyType: 9},
		},
		Preferred:     true,
		DisassocTimer: 10,
		Abridged:      true,
	}
	for b.Loop() {
		r.Command()
	}
}
