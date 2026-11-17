package wmeshgenl

import (
	"testing"
)

func TestClientCloseIdempotent(t *testing.T) {
	var c Client
	if err := c.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := (*Client)(nil).Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestClientNilFd(t *testing.T) {
	if fd := (*Client)(nil).Fd(); fd != -1 {
		t.Fatalf("nil Fd()=%d want -1", fd)
	}
}

func TestEventStruct(t *testing.T) {
	ev := Event{
		Cmd:     CmdFrameRX,
		Ifindex: 42,
		MAC:     [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		Frame:   []byte{1, 2, 3},
	}
	if ev.Cmd != CmdFrameRX || ev.Ifindex != 42 {
		t.Fatalf("event: %+v", ev)
	}
	if len(ev.Frame) != 3 {
		t.Fatalf("frame len=%d want 3", len(ev.Frame))
	}
}

func TestEventStructIfaceEvent(t *testing.T) {
	ev := Event{
		Cmd:     CmdIfaceEvent,
		Ifindex: 7,
		EvType:  EvIfUp,
	}
	if ev.Cmd != CmdIfaceEvent || ev.EvType != EvIfUp {
		t.Fatalf("iface event: %+v", ev)
	}
}

func TestCommandConstants(t *testing.T) {
	if CmdGetTopo != 1 || CmdFrameRX != 2 || CmdFrameTX != 3 || CmdIfaceEvent != 4 {
		t.Fatal("command constants do not match kernel module")
	}
}

func TestAttrConstants(t *testing.T) {
	if AttrIfindex != 1 || AttrMAC != 2 || AttrFrame != 3 || AttrFrameLen != 4 || AttrEventType != 5 {
		t.Fatal("attribute constants do not match kernel module")
	}
}

func TestEventTypeConstants(t *testing.T) {
	if EvIfUp != 1 || EvIfDown != 2 || EvIfRegister != 3 || EvIfUnregister != 4 {
		t.Fatal("event type constants do not match kernel module")
	}
}
