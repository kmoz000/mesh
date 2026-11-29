# Experimental controller parent actor

`controllerPathActor` combines the authenticated v3 Report snapshot, a fresh
trusted root AP readback, the candidate-edge verifier, the applied-tree
scheduler and the controller's one-command v3 gate. It queues at most one
directive globally. A timeout or lost Ack never frees the slot. A terminal
agent outcome is accepted only as an outcome; `ResolvePathDirective` still
requires a later independent parent-side station observation.

The actor is a reusable controller component, **not enabled in `runController`
or the installed T2 profile**. Runtime wiring must refresh local AP/radio
readback off the packet loop, retain and independently check the applied tree,
and opt in to both protocol v3 and path directives. A fresh agent Report must
name one current backhaul BSSID, one target candidate with known matching
AKM/PMF, and a radio with observed band/channel/width. Active MLO links are
ineligible for this single-STA trial. A Wi-Fi 6 5 GHz one-radio node and a
Wi-Fi 7 6 GHz two-radio node take the same evidence path; neither width nor
MLO capability is assumed.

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
record on that BSS. A remote target parent needs an equivalent authenticated
parent-side station proof; this root implementation refuses it. If a rejected
trial restores to a remote parent without such proof, its pending slot remains
occupied for reconciliation. These conditions are intentional release gates,
not evidence of successful hardware parent switching.
