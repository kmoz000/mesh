# Client roaming proof path

The current local scheduler can invite a protected client to an operator-configured hostapd neighbor. Controller and agent services expose this opt-in through `wmesh.global.steering=1` and `wmesh.global.steering_interfaces`, a space- or comma-separated list of client-facing AP netdevs. The default scope is empty. Each node visits one AP and one station per 15-second pass. It requires a current authorized PMF client with at least 60 seconds of association, fresh client beacon measurements and a candidate advantage of at least 6 dB. Accepted invitations suppress further evaluations of that client on the same node for five minutes. Held and failed evaluations wait at least one minute. `kernel_stack.steering` reports the interface scope, evaluation counts, errors, hostapd-accepted sends and observed BTM responses. The separate cross-node ownership and forwarding requirements below apply to controller-selected targets outside this local neighbor-database path.

The controller's weak backhaul `HealRelocate` signal remains advisory. Client invitations originate in the separately configured fronthaul scheduler. When steering is requested without an AP interface, status reports `enabled=false` and `client_roaming=waiting_for_fronthaul_interfaces`.

Use the read-only `wmeshd client-station` diagnostic for the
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
