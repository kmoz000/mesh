package wmproto

import (
	"bytes"
	"testing"
)

func v3Ack() AckBodyV3 {
	return AckBodyV3{
		AckBody:      AckBody{AgentBoot: testBoot, ReportSeq: 7},
		HasDirective: true,
		Directive: PathDirective{
			ID: 11, TargetNode: NodeID{2}, TargetBSSID: [6]byte{2, 3, 4, 5, 6, 7},
			Radio: 2, FrequencyMHz: 6595, TrialSeconds: 30,
		},
	}
}

func TestV3RequiresAuthenticatedPeerCapabilityAndSession(t *testing.T) {
	h := Header{Type: Ack, Network: testNet, Sender: testSender, Boot: BootID{1},
		Exchange: testChal, Sequence: 10, KeyID: 7}
	a := v3Ack()
	body, err := AppendAckV3(nil, &a)
	if err != nil || len(body) != AckBodySizeV3 {
		t.Fatalf("v3 ack body: %v, len %d", err, len(body))
	}
	var wire [MaxDatagram]byte
	c, _ := NewCodec(testNet, 7, testKey)
	if _, err := c.EncodeV3(wire[:], h, body, MaxVersion); err != ErrSession {
		t.Fatalf("v3 ack without session: %v", err)
	}
	c.SetSession(testSession)
	if _, err := c.EncodeV3(wire[:], h, body, Version); err != ErrVersion {
		t.Fatalf("v2 peer accepted v3: %v", err)
	}
	capHeader := Header{Type: Announce, Network: testNet, Sender: testSender,
		Boot: testBoot, Sequence: 1, KeyID: 7}
	var capWire [MaxDatagram]byte
	capLen, err := c.EncodeCapableV2(capWire[:], capHeader, testPub)
	if err != nil {
		t.Fatal(err)
	}
	proved, _, err := c.Decode(capWire[:capLen], testSender)
	if err != nil || proved.MaxVersion != MaxVersion {
		t.Fatalf("authenticated capability: %v %+v", err, proved)
	}
	if _, err := c.Encode(wire[:], h, body); err != ErrHeader {
		t.Fatalf("v3 body accepted on v2: %v", err)
	}
	n, err := c.EncodeV3(wire[:], h, body, proved.MaxVersion)
	if err != nil || wire[4] != MaxVersion || wire[70] != MaxVersion {
		t.Fatalf("v3 encode: %v header %d/%d", err, wire[4], wire[70])
	}
	gotH, gotBody, err := c.Decode(wire[:n], testSender)
	if err != nil || gotH.WireVersion != MaxVersion || !bytes.Equal(gotBody, body) {
		t.Fatalf("v3 decode: %v %+v", err, gotH)
	}
	var parsed AckBodyV3
	if err := ParseAckV3(gotBody, &parsed); err != nil || parsed != a {
		t.Fatalf("v3 ack parse: %v %+v", err, parsed)
	}
	wire[70] = Version
	if _, _, err := c.Decode(wire[:n], testSender); err != ErrVersion {
		t.Fatalf("v3 capability downgrade: %v", err)
	}
}

func TestV2CapabilityAdvertisementPreservesBodyAndDefault(t *testing.T) {
	h := Header{Type: Announce, Network: testNet, Sender: testSender, Boot: testBoot, Sequence: 1, KeyID: 7}
	var b [MaxDatagram]byte
	c := newTestCodec(t)
	n, err := c.Encode(b[:], h, testPub)
	if err != nil || b[4] != Version || b[70] != Version {
		t.Fatalf("default v2 encoding: %v %d/%d", err, b[4], b[70])
	}
	var d [MaxDatagram]byte
	c2 := newTestCodec(t)
	n2, err := c2.EncodeCapableV2(d[:], h, testPub)
	if err != nil || n2 != n || d[4] != Version || d[70] != MaxVersion {
		t.Fatalf("capable v2 encoding: %v %d/%d", err, d[4], d[70])
	}
	h2, got, err := c.Decode(d[:n2], testSender)
	if err != nil || h2.MaxVersion != MaxVersion || h2.WireVersion != Version || !bytes.Equal(got, testPub) {
		t.Fatalf("capable v2 decode: %v %+v", err, h2)
	}
	d[70] = Version
	if _, _, err := c.Decode(d[:n2], testSender); err != ErrAuth {
		t.Fatalf("tampered authenticated capability: %v", err)
	}
}

func TestV3OutcomeReportAndMalformedFields(t *testing.T) {
	rb := ReportBody{Outcome: PathOutcome{ID: 11, Status: PathOutcomeApplied,
		ObservedBSSID: [6]byte{2, 3, 4, 5, 6, 7}}}
	body, err := AppendReportV3(nil, &rb)
	if err != nil || len(body) != countsSize+ReportOutcomeSizeV3+ReportExtrasLenSizeV3 {
		t.Fatalf("v3 report: %v len=%d", err, len(body))
	}
	h := Header{Type: Report, Network: testNet, Sender: testSender, Boot: testBoot,
		Exchange: testChal, Sequence: 20, LeaseSeconds: ReportLease, KeyID: 7}
	c := newTestCodec(t)
	var wire [MaxDatagram]byte
	if _, err := c.EncodeV3(wire[:], h, body, Version); err != ErrVersion {
		t.Fatalf("v2 peer accepted v3 report: %v", err)
	}
	n, err := c.EncodeV3(wire[:], h, body, MaxVersion)
	if err != nil {
		t.Fatal(err)
	}
	gotH, gotBody, err := c.Decode(wire[:n], testSender)
	if err != nil {
		t.Fatal(err)
	}
	var out ReportBody
	if err := ParseReport(gotBody, &out, gotH.WireVersion); err != nil || out.Outcome != rb.Outcome {
		t.Fatalf("v3 outcome parse: %v %+v", err, out.Outcome)
	}
	bad := append([]byte(nil), body...)
	bad[countsSize] = 0 // absent outcome
	if err := scanReportBody(bad, MaxVersion); err != ErrBody {
		t.Fatalf("nonzero absent outcome accepted: %v", err)
	}
	bad = append([]byte(nil), body...)
	bad[countsSize+10] = 1 // multicast address
	if err := scanReportBody(bad, MaxVersion); err != ErrBody {
		t.Fatalf("multicast observed BSSID accepted: %v", err)
	}
}

func TestV3ReportExtrasExactLengthAndCapacity(t *testing.T) {
	rb := ReportBody{NumExtras: 4}
	copy(rb.Extras[:], []byte{1, 0, 1, 0xaa})
	body, err := AppendReportV3(nil, &rb)
	if err != nil {
		t.Fatal(err)
	}
	var parsed ReportBody
	if err := ParseReport(body, &parsed, MaxVersion); err != nil || parsed.NumExtras != 4 ||
		!bytes.Equal(parsed.Extras[:parsed.NumExtras], rb.Extras[:rb.NumExtras]) {
		t.Fatalf("v3 extras: %v count=%d", err, parsed.NumExtras)
	}
	if err := scanReportBody(body[:len(body)-1], MaxVersion); err != ErrBody {
		t.Fatalf("truncated extras accepted: %v", err)
	}
	bad := append([]byte(nil), body...)
	bad[len(bad)-6] = 0 // high length byte
	bad[len(bad)-5] = 3 // claims 3 but has 4
	if err := scanReportBody(bad, MaxVersion); err != ErrBody {
		t.Fatalf("noncanonical extras length accepted: %v", err)
	}
	rb.NumExtras = MaxReportExtras + 1
	if _, err := AppendReportV3(nil, &rb); err != ErrCapacity {
		t.Fatalf("oversize extras accepted: %v", err)
	}
	rb.NumExtras = MaxReportExtras
	rb.NumRadios, rb.NumLinks, rb.NumPositions = MaxRadios, MaxLinks, MaxPositions
	if _, err := AppendReportV3(nil, &rb); err != nil {
		t.Fatalf("bounded maximum report exceeds datagram: %v", err)
	}
}

func TestV3DirectiveGateReplayAndBinding(t *testing.T) {
	a := v3Ack()
	h := Header{Type: Ack, WireVersion: MaxVersion, Boot: BootID{1}, Exchange: testChal}
	var gate DirectiveGate
	got, err := gate.Accept(h, a, testBoot, 7, testChal)
	if err != nil || got != a.Directive {
		t.Fatalf("first directive: %v %+v", err, got)
	}
	if _, err := gate.Accept(h, a, testBoot, 7, testChal); err != ErrReplay {
		t.Fatalf("duplicate directive: %v", err)
	}
	a.ReportSeq = 8
	if _, err := gate.Accept(h, a, testBoot, 8, ExchangeID{1}); err != ErrStale {
		t.Fatalf("wrong exchange: %v", err)
	}
	if _, err := gate.Accept(h, a, BootID{2}, 8, testChal); err != ErrStale {
		t.Fatalf("wrong agent boot: %v", err)
	}
	a.Directive.ID = 10
	if _, err := gate.Accept(h, a, testBoot, 8, testChal); err != ErrReplay {
		t.Fatalf("older directive: %v", err)
	}
	a.Directive.ID = 12
	if _, err := gate.Accept(h, a, testBoot, 8, testChal); err != nil {
		t.Fatalf("new directive: %v", err)
	}
}

func TestV3DirectiveRejectsMalformedAndReserved(t *testing.T) {
	a := v3Ack()
	for _, edit := range []func(*AckBodyV3){
		func(a *AckBodyV3) { a.Directive.ID = 0 },
		func(a *AckBodyV3) { a.Directive.TargetBSSID[0] = 1 },
		func(a *AckBodyV3) { a.Directive.FrequencyMHz = 0 },
		func(a *AckBodyV3) { a.Directive.TrialSeconds = MaxPathTrialSeconds + 1 },
		func(a *AckBodyV3) { a.HasDirective = false },
	} {
		bad := a
		edit(&bad)
		if _, err := AppendAckV3(nil, &bad); err != ErrBody {
			t.Fatalf("bad directive accepted: %+v, %v", bad, err)
		}
	}
	body, _ := AppendAckV3(nil, &a)
	body[AckBodySize] = 2
	var parsed AckBodyV3
	if err := ParseAckV3(body, &parsed); err != ErrBody {
		t.Fatalf("reserved presence flag accepted: %v", err)
	}
	zero := AckBodyV3{AckBody: a.AckBody}
	body, err := AppendAckV3(nil, &zero)
	if err != nil || len(body) != AckBodySizeV3 {
		t.Fatalf("empty directive: %v", err)
	}
	body[len(body)-1] = 1
	if err := ParseAckV3(body, &parsed); err != ErrBody {
		t.Fatalf("nonzero absent directive accepted: %v", err)
	}
}
