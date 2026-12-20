# MLO survivor readback hardening, 29 November 2026

This candidate tightens the station-side status contract used to select the
shared MLD route and report active MLO links. A supplicant `COMPLETED` primary
or `ASSOCIATED` partner now needs a valid unicast BSSID and a positive observed
frequency. If a link's frequency is configured, the readback must match it;
if it is unset, a positive observed frequency remains valid. A partner's SSID,
when supplied by supplicant, must match the configured MLO SSID. Thus a stale
partner on another channel or network no longer counts toward two-link
capacity. This is a fail-closed status change, not a radio control change.

The Linux Unix-socket adapter test feeds the actual `MLO.State()` request path
a sequence of both links up, first lost, first returned, second lost, and both
lost. It verifies the surviving primary and active-link count at each step and
that only `IFNAME=... STATUS` requests were sent. Separate table cases reject
wrong-channel, missing-BSSID, multicast-BSSID, and other-SSID partners, plus
wrong-channel and missing-BSSID primaries. A link with no pinned frequency
still accepts a valid observed channel.

Verification from this worktree:

- `go test ./internal/backhaul ./cmd/wmeshd` and `go vet` passed on macOS.
- `docker run --rm -v "$PWD":/work -w /work golang:1.24 go test ./internal/backhaul ./cmd/wmeshd -run 'Test(MLO|AttachMLO|SingleRadioSharing|DisjointMLO|DedicatedStandby)' -count=1` passed on Linux.
- Full Linux `go test` encountered the existing long Unix-socket path failure
  in `TestCurrentParentAssociationRequiresUnchangedOwnedSecurity`; the MLO
  focused run above passed.

Read-only SSH at 06:18–06:19 UTC still found relay `wmbhmld0` with NO-CARRIER
and DOWN state while `wmbhsta0` remained associated to `wmesh-bh` at 6595 MHz
with WPA3-SAE and PMF. Root retained `wmmld0`, but its `wmml1` and `wmml3`
links were DOWN; working `wmbh0` remained UP on `br-lan`. No router interface
or daemon was changed. There is currently no two-link MLO association and no
live survivor, return, or traffic-capacity result. A controlled two-link AP
and STA baseline, independent recovery route, source-bound traffic probes,
one-link loss, and link return remain the hardware gate.
