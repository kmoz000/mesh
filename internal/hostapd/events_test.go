package hostapd

import "testing"

func TestParseStaEventConnected(t *testing.T) {
	ev, ok := ParseStaEvent("<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:ff")
	if !ok {
		t.Fatal("expected ok")
	}
	want := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if ev.MAC != want {
		t.Fatalf("MAC=%x want %x", ev.MAC, want)
	}
}

func TestParseStaEventDisconnected(t *testing.T) {
	ev, ok := ParseStaEvent("<3>AP-STA-DISCONNECTED 00:11:22:33:44:55")
	if !ok {
		t.Fatal("expected ok")
	}
	want := [6]byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}
	if ev.MAC != want {
		t.Fatalf("MAC=%x want %x", ev.MAC, want)
	}
}

func TestParseStaEventTrailingFields(t *testing.T) {
	// Newer hostapd appends keyid= etc.
	ev, ok := ParseStaEvent("<3>AP-STA-CONNECTED ab:cd:ef:01:23:45 keyid=foo")
	if !ok {
		t.Fatal("expected ok")
	}
	want := [6]byte{0xab, 0xcd, 0xef, 0x01, 0x23, 0x45}
	if ev.MAC != want {
		t.Fatalf("MAC=%x want %x", ev.MAC, want)
	}
}

func TestParseStaEventUpperHex(t *testing.T) {
	ev, ok := ParseStaEvent("<3>AP-STA-CONNECTED AA:BB:CC:DD:EE:FF")
	if !ok {
		t.Fatal("expected ok")
	}
	want := [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	if ev.MAC != want {
		t.Fatalf("MAC=%x want %x", ev.MAC, want)
	}
}

func TestParseStaEventGarbage(t *testing.T) {
	for _, s := range []string{
		"",
		"hello world",
		"<3>AP-STA-CONNECTED zz:zz:zz:zz:zz:zz",
		"<3>AP-STA-CONNECTED short",
		"AP-STA-CONNECTED",
		"<3>SOME-OTHER-EVENT aa:bb:cc:dd:ee:ff",
	} {
		if _, ok := ParseStaEvent(s); ok {
			t.Errorf("ParseStaEvent(%q) = ok, want false", s)
		}
	}
}

func TestParseCSAEvent(t *testing.T) {
	ev, ok := ParseCSAEvent("<3>AP-CSA-FINISHED freq=5180 dfs=0")
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.Freq != 5180 {
		t.Fatalf("Freq=%d want 5180", ev.Freq)
	}
	if ev.Channel != 0 {
		t.Fatalf("Channel=%d want 0 (not present)", ev.Channel)
	}
}

func TestParseCSAEventWithChan(t *testing.T) {
	ev, ok := ParseCSAEvent("<3>AP-CSA-FINISHED freq=5180 dfs=0 chan=36")
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.Freq != 5180 {
		t.Fatalf("Freq=%d want 5180", ev.Freq)
	}
	if ev.Channel != 36 {
		t.Fatalf("Channel=%d want 36", ev.Channel)
	}
}

func TestParseCSAEventGarbage(t *testing.T) {
	for _, s := range []string{
		"",
		"hello world",
		"<3>AP-CSA-FINISHED",
		"<3>OTHER freq=5180",
		"freq=5180",
	} {
		if _, ok := ParseCSAEvent(s); ok {
			t.Errorf("ParseCSAEvent(%q) = ok, want false", s)
		}
	}
}

func TestParseDFSEventRadar(t *testing.T) {
	ev, ok := ParseDFSEvent("<3>DFS-RADAR-DETECTED freq=5260 ht_enabled=1 chan_offset=0 chan_width=1 cf1=5280 cf2=0")
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.Freq != 5260 {
		t.Fatalf("Freq=%d want 5260", ev.Freq)
	}
}

func TestParseDFSEventCAC(t *testing.T) {
	ev, ok := ParseDFSEvent("<3>DFS-CAC-COMPLETED success=1 freq=5260 ht_enabled=1 chan_offset=0 chan_width=3 cf1=5290 cf2=0")
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.Freq != 5260 {
		t.Fatalf("Freq=%d want 5260", ev.Freq)
	}
}

func TestParseDFSEventNOP(t *testing.T) {
	ev, ok := ParseDFSEvent("<3>DFS-NOP-FINISHED freq=5260")
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.Freq != 5260 {
		t.Fatalf("Freq=%d want 5260", ev.Freq)
	}
}

func TestParseDFSEventGarbage(t *testing.T) {
	for _, s := range []string{
		"",
		"hello world",
		"<3>DFS-RADAR-DETECTED",
		"<3>OTHER freq=5260",
		"freq=5260",
	} {
		if _, ok := ParseDFSEvent(s); ok {
			t.Errorf("ParseDFSEvent(%q) = ok, want false", s)
		}
	}
}

// --- benchmarks (paper hot-path numbers) ---

func BenchmarkParseStaEvent(b *testing.B) {
	b.ReportAllocs()
	line := "<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:ff keyid=foo"
	for b.Loop() {
		ParseStaEvent(line)
	}
}

func BenchmarkParseCSAEvent(b *testing.B) {
	b.ReportAllocs()
	line := "<3>AP-CSA-FINISHED freq=5180 dfs=0 chan=36"
	for b.Loop() {
		ParseCSAEvent(line)
	}
}

func BenchmarkParseDFSEvent(b *testing.B) {
	b.ReportAllocs()
	line := "<3>DFS-RADAR-DETECTED freq=5260 ht_enabled=1 chan_offset=0 chan_width=1 cf1=5280 cf2=0"
	for b.Loop() {
		ParseDFSEvent(line)
	}
}
