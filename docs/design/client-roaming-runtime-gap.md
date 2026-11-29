# Client roaming proof path

The targeted BTM planner in `internal/steering` can form a non-forcing
802.11v suggestion, but the controller has no production call site for it.
`WMESH_STEERING=1` records a steering opt-in request; hostapd event observation
is independent of that flag. Status reports `enabled=false`,
`opt_in_requested=true`, and
`client_roaming=unavailable_missing_verified_target_and_score` when requested.
No client BTM is sent from the weak backhaul
`HealRelocate` signal.

Candidate code adds the read-only `wmeshd client-station` diagnostic for the
node currently hosting a client AP:

```sh
wmeshd client-station -interface ath3 \
  -socket /var/run/hostapd-wifi2/ath3 -station 02:11:22:33:44:55
```

It requires a root-owned exact BSS socket whose basename is the live netdev,
matching netdev MAC and hostapd STATUS/GET_CONFIG BSSID, complete AP
SSID/AKM/PMF and frequency readback, and an exact `STA` response with AUTH, ASSOC and
AUTHORIZED flags. The JSON states its local hostapd/netdev provenance and
observation time. AP AKM/PMF is an AP setting, not proof of the client's
negotiated AKM. It is a bounded current-association observation, not proof
that another AP can serve that client. A platform where the netdev MAC differs
from BSSID fails closed until another exact binding is qualified.
For a wmeshd-owned backhaul AP, the existing private config owner marker may
complete otherwise missing PMF readback; a platform-owned client AP cannot
borrow that proof.

Before runtime steering can use `PlanTargetedRequest`, authenticated node
reports must identify each client-serving target AP's actual BSSID, SSID,
AKM/PMF and owner on a fresh boot. The controller must also prove target
forwarding, obtain the client's current association and comparable fresh
scores for current and target BSS, then recheck the exact station and target
just before a targeted BTM request. Current v3 AP/STA telemetry covers the
backhaul SSID and parent stations; it does not carry those client AP and
client score proofs. `hostapd` BTM acceptance would still be only a response,
so the client BSSID and end-to-end traffic gap must be measured separately.
