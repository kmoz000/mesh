//go:build linux

package hostapd

import "testing"

type btmRecorder struct {
	event  BTMResponseEvent
	called bool
}

func (*btmRecorder) OnStaConnect(StaEvent)               {}
func (*btmRecorder) OnStaDisconnect(StaEvent)            {}
func (*btmRecorder) OnCSAFinished(CSAEvent)              {}
func (*btmRecorder) OnDFS(DFSEvent)                      {}
func (r *btmRecorder) OnBTMResponse(ev BTMResponseEvent) { r.event, r.called = ev, true }

func TestParseBTMResponse(t *testing.T) {
	ev, ok := ParseBTMResponse("<3>BSS-TM-RESP 02:03:7f:12:1b:1b status_code=0 bss_termination_delay=0 target_bssid=02:03:7f:12:dd:df")
	if !ok || ev.MAC != ([6]byte{2, 3, 0x7f, 0x12, 0x1b, 0x1b}) || ev.StatusCode != 0 ||
		!ev.HasTarget || ev.TargetBSSID != ([6]byte{2, 3, 0x7f, 0x12, 0xdd, 0xdf}) {
		t.Fatalf("accepted response parsed incorrectly: %+v, %v", ev, ok)
	}
	ev, ok = ParseBTMResponse("BSS-TM-RESP 02:03:7f:12:1b:1b status_code=7 bss_termination_delay=0")
	if !ok || ev.StatusCode != 7 || ev.HasTarget {
		t.Fatalf("rejected response parsed incorrectly: %+v, %v", ev, ok)
	}
}

func TestParseBTMResponseRejectsMalformed(t *testing.T) {
	for _, input := range []string{
		"BSS-TM-RESP 02:03:7f:12:1b:1b",
		"BSS-TM-RESP 02:03:7f:12:1b:1b status_code=256",
		"BSS-TM-RESP 02:03:7f:12:1b:1b status_code=bad",
		"BSS-TM-RESP 03:03:7f:12:1b:1b status_code=0",
		"BSS-TM-RESP 02:03:7f:12:1b:1b status_code=0 target_bssid=bad",
		"BSS-TM-RESP 02:03:7f:12:1b:1b status_code=0 status_code=7",
	} {
		if event, ok := ParseBTMResponse(input); ok {
			t.Errorf("accepted malformed event %q: %+v", input, event)
		}
	}
}

func TestListenerDispatchesBTMResponseWithInterface(t *testing.T) {
	recorder := &btmRecorder{}
	l := &Listener{iface: "wmbh0", handler: recorder}
	l.dispatch("<3>BSS-TM-RESP 02:03:7f:12:1b:1b status_code=0 target_bssid=02:03:7f:12:dd:df")
	if !recorder.called || recorder.event.Iface != "wmbh0" || recorder.event.StatusCode != 0 {
		t.Fatalf("BTM response dispatch: %+v", recorder)
	}
}
