# Guarded MLO AP link-fault reconciliation

The 2026-11-17 T2 M5 trial disabled one AP link and observed the whole MLO association and partner AP link go down until both AP links were re-enabled. This is the failure to explain, not a measured survivor result. The current relay `mloState` and `MLO.State()` already preserve a verified surviving completed link when its partner status fails. The missing software transition is on the AP side: `internal/mloap.Trial` could start and stop guarded BSSes, but had no response to an AP BSS disappearing after startup.

`Trial.Reconcile` now provides a deterministic, opt-in AP-side step for a **running guarded trial**. It requires a live detached rollback guard, exact owned VIF receipt, and verified independent fallback forwarding before any action. It checks every configured BSS. If exactly one or more BSSes are absent and another remains verified, it re-adds absent BSSes from their staged private configs, then verifies every BSS and fallback again. If no BSS survives, or repair causes its partner to drop, it stops the trial through the existing reverse-order cleanup. An ambiguous failed `STATUS` with a BSS socket still present cannot authorize an `ADD`. Failed cleanup leaves the detached guard armed.

The fault-injection tests exercise missing-link repair, both-link loss, a repair that takes down the surviving partner, ambiguous BSS status, lost guard, and failed independent fallback. These are state-transition checks with fake hostapd operations; they do not model RF forwarding or prove that QSDK preserves the MLO association when an AP link fails. The original API had no daemon caller or timer. The foreground trial below now invokes it. A production supervisor must run this bounded step only after the independent management route, BSS ownership/capability preflight, and root-side service isolation gates pass. It must record actual client/source-bound traffic across a one-link fault, including whether the driver takes down the partner BSS. If the partner drops as in M5, deterministic fallback is the expected software response; zero-gap single-link survival remains a separate hardware gate.

Verification: `go test ./internal/mloap -count=1` passes on the development host. No router mutation was performed.

## Foreground supervision in cameshd

A bounded opt-in caller now runs the AP repair loop. A retained MLD already
attached through the guarded bridge procedure can acquire a BSS-only receipt
with `cameshd root-ap mlo-lease -spec PATH -mld-if MLD`. The private spec
identifies the existing profile, owner manifest, SAE file, independent
fallback and `bridge_attach_receipt_path`. The lease command refuses to
replace an existing manifest or change a netdev. After read-only
`mlo-preflight`, `cameshd root-ap mlo-trial -spec PATH -duration 45s`
arms rollback, starts the owned BSSes, checks them every second and cleans
them up on expiry, signal or error. The two retained bridge watchers must
remain live and have enough time left for BSS teardown.

The foreground writer and detached watcher serialize ADD and rollback. A
shared reservation prevents overlapping trials. A hostapd PING from the
watcher drains prior global control requests before it declares a socket
absent. The monitor can report repair only after both the surviving and
restored BSSes and the independent forwarding path verify. Receiver traffic
on the MLO association still has to be measured separately. The root T2 ran
the ARM64 tests with synthetic peers and isolated control sockets. No live
two-link AP or STA was started in that test.


The [target test receipt](evidence/t2-mlo-guarded-supervisor-2026-11-29.json)
also records the actual root preflight. With the root at 10.98.98.1, it
verified an ICMP reply from 10.98.98.2, the neighbor MAC, and a unique
forwarding-table port on wmbh0. With the ownership manifest intentionally
absent, preflight stopped before BSS startup.

## Private bridge for a two-link trial

The private mode keeps the stock AP on its current bridge and attaches only the retained MLD parent to a separate test bridge. Create the empty test bridge in volatile kernel state, assign its dedicated endpoint IPv4 prefix if needed, and record its ifindex. Use the exact operating channels and BSSIDs read from both retained link interfaces. The earlier T2 pair used 5745 MHz and 5955 MHz, with its independent 6595 MHz AP forwarding on `br-lan`.

Set `profile.Bridge` to the private bridge, `fallback.bridge` to its existing bridge and `bridge_attach_receipt_path` to `/etc/aiwifimesh/mlo-parent-bridge-trial/receipt.json`. The root-owned 0600 spec takes a new `private_bridge` object. The following values illustrate its shape. Supply the current boot ID, bridge ifindex, MLD name and actual management peer and interface. Omit `endpoint_ipv4_cidr` for an unnumbered bridge.

```json
{
  "private_bridge": {
    "boot_id": "<current kernel boot ID>",
    "ifindex": 98,
    "mld_interface": "wmmld0",
    "endpoint_ipv4_cidr": "198.18.87.1/30",
    "management_peer": "192.168.24.249",
    "management_interface": "eth0"
  }
}
```

Use a private test SSID and SAE file. Supply the updated installed bridge guard and a root-owned executable `$PROBE` that runs `exec /absolute/path/to/cameshd root-ap mlo-private-check -spec /absolute/path/to/trial.json`. The guard re-runs this probe before attaching the parent, immediately afterwards and during the trial. Its deadline must cover BSS rollback. A 120-second bridge hold and 45-second foreground trial leave time for the lease, preflight and BSS rollback. Current boot, interface index and address arguments come from sysfs.

```sh
cameshd root-ap mlo-private-check -spec "$SPEC"
t2-mlo-parent-bridge-guard start-private "$MLD" "$MLD_INDEX" "$MLD_MAC" "$PRIVATE_BRIDGE" "$BOOT" 120 "$PROBE" "$PRIVATE_BRIDGE_INDEX"
cameshd root-ap mlo-lease -spec "$SPEC" -mld-if "$MLD"
cameshd root-ap mlo-preflight -spec "$SPEC"
cameshd root-ap mlo-trial -spec "$SPEC" -duration 45s
t2-mlo-parent-bridge-guard stop
```

The BSS lease is bound to both the MLD and bridge ifindices. The guard rejects foreign bridge ports, unexpected global addresses, a default route through the trial bridge, a changed management route and physical radios shared with the fallback. The root trial requires separate relay association and source-bound traffic measurements to establish a two-link forwarding baseline. Remove only the owned temporary bridge after checking its original ifindex and empty port list. The root workflow was tested with Linux fixtures. Physical T2 operation remains unverified.

### Relay station session

Stage a root-owned 0600 station receipt from the provisioner that reserved the MLD and both station members. It contains the kernel `boot_id`, private test `ssid`, `sae_file` with the 64-hex credential, and the following radio records.

| Field | Required values |
| --- | --- |
| `mld` | Retained parent `name`, `ifindex`, `mac` |
| `members` | Two objects with local `name`, `ifindex`, `mac`, numeric `phy`, `frequency_mhz`, and the matching root link’s `ap_bssid` |
| `fallback` | Same fields for the independently associated production station |
| `fallback_ssid`, `fallback_source`, `fallback_peer` | Exact production SSID and reachable source-bound IPv4 endpoints |
| `endpoint_ipv4_cidr` | Optional dedicated test IP already on the parent |

```sh
cameshd backhaul mlo-station-trial -spec "$STATION_RECEIPT" -check
cameshd backhaul mlo-station-trial -spec "$STATION_RECEIPT" -duration 45s
```

The first invocation reads kernel state, checks supplicant vacancy and probes the live fallback. The second starts a private foreground supplicant on just the two reserved members. It checks the primary’s negotiated SAE/CCMP, both private PMF profiles, expected local and peer MACs, and both operating frequencies. The provisioner retains responsibility for its VIF lifetime. The command reports a cleanup error if the final station or fallback state differs. It never provisions or deletes an MLD. Use the private endpoint to measure separately whether traffic crosses the associated pair.

Linux fixture tests cover receipt identity and channel conflicts, partial associations and the time-bounded private child reading the two unlinked configs. Actual association with the T2 vendor supplicant remains unverified.

To observe a partner fault, pass `-observe-survivor <expected-member-name>` to the bounded station command. After the initial secured pair it accepts a single member only when the nominated survivor reports COMPLETED at the expected frequency with the expected SSID, local address, BSSID and SAE/CCMP. Timestamped changes distinguish an explicitly inactive partner, zero-frequency stale state, unavailable control status, and a return to the full pair. Missing survivor status has a two-second grace period and cannot qualify at expiry. Ownership and independent fallback checks continue throughout. The supervisor never issues a rejoin. Correlate these association receipts with source-bound peer traffic while the fault remains active to measure actual forwarding.

When the private member provisioner supplies the receipt, also pass `-provisioner-stage "$STAGE" -spec "$STAGE/station.json"`. The station command verifies the mode-0700 stage, owner UUID, watchdog command and process start ticks, receipt identity and an uptime deadline long enough for the session plus ten seconds of cleanup. Revoking the lease or creating `$STAGE/stop-station` cancels the private supplicant. The provisioner can then verify both members are idle before removing them.

## QSDK member readback on T2

During the November 26 administrative fault, hostapd reported `wmml3=ENABLED` both before and after restoration. The member retained ifindex 88, the same BSSID and the same MLD master. The kernel reported these two states.

```text
during_fault_wmml3=ENABLED
during_fault_link=88: wmml3: <BROADCAST,MULTICAST,SLAVE> mtu 1500 qdisc noqueue master wmmld0 state DOWN mode DEFAULT group default \    link/ether 02:03:7f:12:56:57 brd ff:ff:ff:ff:ff:ff
after_wmml3=ENABLED
after_link=88: wmml3: <BROADCAST,MULTICAST,SLAVE,UP,LOWER_UP> mtu 1500 qdisc noqueue master wmmld0 state UP mode DEFAULT group default \    link/ether 02:03:7f:12:56:57 brd ff:ff:ff:ff:ff:ff
```

The private QSDK BSS trial now also requires the member's kernel IFF_UP flag before counting it as a surviving AP. A present control socket on a down VIF remains ambiguous and cannot authorize adding a BSS. This check establishes administrative state. Payload forwarding and a protected two-link association each require a separate measurement.

The simultaneous November 26 AP and station capture illustrates the remaining recovery gate. Hostapd listed two authorized PMF station entries with different first-line addresses. The relay reported a completed association at 5955 MHz on one member and no connection on the other. The IDs shared in AP statistics, or ENABLED on both sockets, are insufficient to certify a healthy pair. For qualification, capture the private AP's per-member STATUS and station tables with the matching relay's MLD/link MACs and real per-link association, before loss, while disabled and after return. The private isolated-bridge preflight left both trial BSSes down and supplied no such control replies.
