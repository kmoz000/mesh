# Experimental controller parent actor

`controllerPathActor` combines the authenticated v3 Report snapshot, a fresh
trusted root AP readback, the candidate-edge verifier, the applied-tree
scheduler and the controller's one-command v3 gate. It queues at most one
directive globally. A timeout or lost Ack never frees the slot. A terminal
agent outcome is accepted only as an outcome; `ResolvePathDirective` still
requires a later independent parent-side station observation.

The actor is **disabled by default**. `runController` requires both
`-protocol-v3-experimental` and `-auto-parent-experimental`, plus a
`-parent-stations-file` containing the private binding below. A worker refreshes
owned local AP/radio readback and authorized station presence outside the
packet loop; the controller tick reads those cached snapshots. The applied
tree comes from fresh authenticated child backhaul records. A fresh agent Report must
name one current backhaul BSSID, one target candidate with known matching
AKM/PMF, and a radio with observed band/channel/width. The Report must also
carry the agent's optional trial-readiness TLV with the exact source BSSID,
target BSSID, radio and frequency. An agent without an enabled, locally
validated trial worker omits this TLV, so the controller cannot issue to it.
Active MLO links are
ineligible for this single-STA trial. A Wi-Fi 6 5 GHz one-radio node and a
Wi-Fi 7 6 GHz two-radio node take the same evidence path; neither width nor
MLO capability is assumed.

The Linux STA trial backend currently knows how to reproduce only the
configured WPA3-SAE profile with required PMF. The readiness worker rereads
the selected supplicant network's SSID, AKM, PMF and BSSID lock; a changed or
unknown source profile suppresses readiness. Target eligibility is derived
from that configured profile: an AP advertising SAE plus PSK is eligible only
when it explicitly advertises required PMF, and the trial still selects SAE.
PSK-only, optional-PMF and unknown-security candidates fail closed. This
works across Wi-Fi 6/7 bands supported by the radio, but does not qualify a
WPA2-PSK parent transaction; that would require a separately owned credential
profile and rollback proof.

The agent's optional `-parent-trial-discovered-target-experimental` mode
removes the fixed target NodeID/BSSID command-line pair. Its readiness worker
chooses one fresh, unique, same-SSID scan-cache BSSID with compatible configured
security using signal, age and BSSID as deterministic tie breakers. The scan
cache never proves AP ownership. The controller must still identify that exact
BSSID's parent from fresh authenticated evidence and independent parent-side
readback before issuing a directive; the agent then rechecks the exact cache
entry and selected current association before mutation. Duplicate, stale or
unknown-security BSS entries cannot become readiness. This is a single
candidate advertisement, so it does not compare all alternate parents or
establish an optimal path. It remains separately opt-in and unqualified on an
alternate-parent hardware topology.

Candidate and applied edges currently cost **one hop each**. This can propose
a shorter rootward path when the reports and parent-side proof allow it, but
it does not optimize measured goodput, loaded latency or airtime. Those need
capability-relative calibrated path costs before any throughput-optimization
claim. The actor also cannot act after the current link has disappeared,
because the local timed rollback trial requires a known current BSSID.

`rootHostapdReadback` is an available parent-side implementation for a target
AP owned by this controller. It requires a root-owned mode-0600 JSON binding
from NodeID to the child's actual STA MAC, scoped to the current kernel boot:

```json
{
  "boot_id": "CURRENT-KERNEL-BOOT-ID",
  "stations": [
    {"node_id": "00112233445566778899aabbccddeeff", "station_mac": "02:11:22:33:44:55"}
  ]
}
```

The binding is never inferred from the NodeID or the control-plane source MAC.
For a target BSSID, the implementation confirms the private wmeshd AP owner
file, exact hostapd STATUS identity, and an `[AUTH][ASSOC][AUTHORIZED]` station
record on that BSS. A remote source or target parent needs an equivalent
authenticated parent-side station proof. The actor refuses to issue a trial
unless both ends can be independently observed after its outcome; this
root-only implementation cannot qualify a remote-to-root switch. The local
forwarding verifier also refuses a STA attached to a bridge: a source-bound
ping through the bridge could use another port, so it cannot prove the
selected wireless parent forwarded traffic. An L3 STA with a route directly
on that interface remains eligible for a software trial. These are release
gates, not evidence of successful hardware parent switching.
