# Adaptive Airtime Allocation for WantasticMesh PTMP Networks

**Technical paper and implementation note**  
Status: software implementation and tests complete; T2 driver enforcement and RF qualification pending. Project-authored code is GPL-3.0 licensed.

## Abstract

This paper describes an opt-in airtime allocation controller for Wi-Fi point-to-multipoint access point interfaces. It samples associated station traffic and link statistics, computes bounded relative airtime weights, and submits them through the standard Linux nl80211 station API. The kernel, driver and firmware scheduler enforce the weights when supported.

The implementation does not transmit synchronized microsecond slots and does not coordinate client clocks. “TDMA” is an operator label for adaptive airtime scheduling, not a claim of strict deterministic slot access. Whether the T2 QSDK driver enforces the standard weight field has not yet been confirmed on hardware.

## 1. Scope and design goals

PTMP is one AP serving multiple associated stations. This feature adjusts relative per-station scheduler weights. Hostapd, the driver and firmware continue handling association, security, rate control, aggregation, retransmission, power save and regulatory behavior.

The controller aims to improve airtime distribution using live traffic demand and link condition while keeping decisions bounded and inspectable. It normalizes allocations independently for each AP, limits oscillation, preserves a minimum service floor, verifies every write by reading back the weight, rolls back earlier changes in a failed epoch, and remains disabled by default.

The planner is project-authored pure Go code. Linux, Wi-Fi firmware/driver and hostapd remain separately licensed runtime components. No Go module dependencies or QCA vendor commands were added for this feature.

## 2. Architecture

```mermaid
flowchart LR
  H[hostapd AP sockets] --> D[AP discovery and station list]
  D --> S[bounded station samples]
  N[nl80211 GET_STATION by MAC] --> S
  S --> P[per-interface planner]
  P --> Q{dry run or apply}
  Q -->|dry run| O[display plan]
  Q -->|apply| W[SET_STATION airtime weight]
  W --> R[GET_STATION readback]
  R -->|matches| K[kernel / driver scheduler]
  R -->|unsupported or mismatch| B[rollback epoch]
```

Hostapd control sockets provide AP station MAC addresses. Metrics are read via GET_STATION by MAC, following T2 research where a QCA AP station dump can be empty while a by-MAC query works. Discovery supports hostapd control directories without assuming `ath*` or `wlan*` names.

## 3. Measurements and policy

| Measurement | Planning role | Fallback |
|---|---|---|
| RX/TX byte counters | Recent offered demand | Neutral demand estimate |
| TX packet/retry/failure counters | Delivery cost | Neutral reliability factor |
| RX/TX PPDU duration | Airtime observation | Omitted if unavailable |
| RX/TX PHY rate | Approximate efficiency | Conservative neutral value |
| Signal | Coarse link adjustment | No bonus or penalty |
| Inactivity | Active/idle classification | Use current reported value |
| Existing weight | Idempotence and baseline | Show a neutral planning reference and refuse automatic writes |
| Configured priority | Optional relative service policy | Neutral when zero |

These inputs are not application goodput or exact airtime predictions. Counters may include overhead and retries; PHY rate and signal are incomplete link measures. The policy therefore uses bounded factors rather than claiming precise per-packet estimates.

Defaults are minimum weight 64, base weight 256 and maximum weight 1024. For each station, the planner combines a byte-delta demand term, rate and signal efficiency factor, retry/failure reliability factor and optional operator priority. Missing counters fall back to neutral values. Inactive stations receive the minimum weight.

Active candidates normalize independently per AP to an aggregate budget of `base weight × active station count`, then clamp to configured bounds. An 8 percent hysteresis suppresses small changes; a 25 percent per-epoch slew limit bounds larger changes. Outputs cap at 512 stations and sort deterministically.

Weights express relative scheduler preference. Weight 512 does not guarantee twice the goodput of 256. Actual share depends on offered load, firmware support, contention, rate control, aggregation, retries, power save, hidden nodes and other BSSes sharing the radio.

## 4. Apply and rollback

The actuator submits `NL80211_CMD_SET_STATION` with interface index, station MAC and the 16-bit airtime weight. It then issues GET_STATION and requires an exact match. Unsupported operation, missing field, mismatch or station disappearance fails the epoch. Earlier writes in that epoch are restored in reverse order on a best-effort basis.

Both daemon roles can run the planner. The actuator requires a nonzero driver-reported weight before each change and verifies the resulting value. Failed epochs roll back to their pre-epoch values. At clean shutdown the daemon attempts to restore the original weight only for stations it changed whose interface index and most recent owned weight still match. A process crash bypasses clean shutdown; disconnected stations cannot be reset while absent. Driver behavior on disconnect and daemon restart requires device validation. `wmeshd tdma reset` sets a uniform value on currently associated stations.

## 5. Operation

### Read-only status and dry run

```sh
wmeshd tdma status
wmeshd tdma status -interfaces ath0,ath1
wmeshd tdma plan -interfaces ath0 -sample-ms 1000
```

Status prints APs, station MACs, signal, PHY rates, inactivity and reported weight. Plan samples twice and displays a proposal without writing. Manual sample intervals accept 250–10000 ms.

### Manual apply

```sh
WMESH_TDMA_APPLY_EXPERIMENTAL=1 wmeshd tdma apply -interfaces ath0 -sample-ms 1000
wmeshd tdma status -interfaces ath0
WMESH_TDMA_APPLY_EXPERIMENTAL=1 wmeshd tdma reset -interfaces ath0 -weight 256
```

Apply requires root and reports success only after exact driver readback. Use a dedicated test AP and client while maintaining separate wired or wireless management. Leave daemon activation disabled if readback is unavailable.

### Daemon configuration

```sh
uci set wmesh.global.tdma='1'
uci set wmesh.global.tdma_apply_experimental='1'
uci set wmesh.global.tdma_interfaces='ath0'
uci set wmesh.global.tdma_interval_ms='2000'
uci set wmesh.global.tdma_min_weight='64'
uci set wmesh.global.tdma_base_weight='256'
uci set wmesh.global.tdma_max_weight='1024'
uci commit wmesh
/etc/init.d/wmeshd restart
```

Set `tdma='0'`, commit and restart to disable. Default is zero. Start with one explicitly named AP. The daemon logs “armed” while waiting for a station/readback opportunity and “active” only after a verified write. Errors are logged and retried after a cooldown.

| UCI setting | Default | Meaning |
|---|---:|---|
| `tdma` | `0` | Enable the planner |
| `tdma_apply_experimental` | `0` | Permit verified experimental station-weight writes when the planner is enabled |
| `tdma_interfaces` | empty | Comma-separated AP names; empty discovers hostapd sockets |
| `tdma_interval_ms` | `2000` | Interval, 1000–60000 ms |
| `tdma_min_weight` | `64` | Station service floor |
| `tdma_base_weight` | `256` | Neutral/reference weight |
| `tdma_max_weight` | `1024` | Station upper bound |

Require `min <= base <= max`.

## 6. Software validation

Tests cover planner determinism, demand/rate effects, retry penalties, minimum weight, slew limit, per-interface normalization, station counter parsing, nl80211 message fields, hostapd socket discovery and invalid input. Host tests, Linux/AArch64 cross-tests, static analysis and shell syntax checks pass. A static Linux/AArch64 binary is built at `install/bin/wmeshd-aarch64`.

These checks validate software behavior and message shape; they cannot prove a vendor kernel implements airtime weights or that RF performance improves.

## 7. Two-device trial

Prior audit records identify T2-A (`10.255.255.38`) and T2-B (`10.255.255.39`). The current binary and additive service package are installed on both; wireless configuration checksums were unchanged. T2-A reports `tdma_enabled=0`; T2-B has no option set, which defaults to disabled. T2-B's already running process remains the older process because it was not restarted during package installation.

Read-only scheduler status on T2-A discovered five AP control interfaces and one station on `wmbh0`; the kernel reported the airtime weight as unsupported/unreported. T2-B exposed three AP sockets and zero associated AP stations during sampling. Thus no airtime-weight write was made and driver enforcement remains unverified. A hostapd deny-ACL add/wait/remove cycle using an unassociated synthetic MAC succeeded on `ath0` of both devices; both commands acknowledged add and removal. This verifies only the hostapd control path, not airtime scheduling.

After access returns: (1) repeat read-only identity, AP, service, hostapd socket and wireless checksum checks; (2) confirm out-of-band management and recovery; (3) install on T2-A with scheduler disabled and verify wireless checksum; (4) inspect status and dry-run counters; (5) apply one controlled weight, verify, reset and verify restoration; (6) enable one test AP and compare off/on/off trials with fixed clients, traffic, channel and width; (7) record throughput, p50/p95/p99 latency, loss, retries, airtime duration, fairness, CPU and RSS; (8) test stop/restart, reconnect, crash and management continuity; (9) repeat independently on T2-B. Claim improvements only when repeatable measurements support them.

## 8. Limitations

T2 driver support, socket layout and counter freshness remain unconfirmed. The heuristic is not a packet scheduler and does not implement synchronized slots, TSF alignment, guard intervals, client coordination or deterministic latency. It does not solve hidden nodes, uplink fairness on unmodified clients, backhaul contention or per-BSS fairness. RF performance, multi-radio behavior, 512-station scaling and crash recovery remain to be measured.

## References

1. Linux kernel, [nl80211 netlink specification](https://www.kernel.org/doc/html/next/networking/netlink_spec/nl80211.html).
2. Linux kernel, [cfg80211 station parameters](https://docs.kernel.org/7.3/driver-api/80211/cfg80211.html).
3. Linux kernel, [mac80211 airtime statistics and weight](https://docs.kernel.org/6.18/driver-api/80211/mac80211-advanced.html).
4. Project records: `research/DEVICE-BASELINE.md`, `research/DEPLOYMENT.md`.

## Native QSDK radio throughput ceilings

`cameshd qsdk-limit -radio wifi1` reads the committed wireless policy, the live native six-field tuple, the supported quota range advertised by that driver, and current group/peer allocations. Its target is the smaller of the driver's supported maximum and the operator's configured Mbps ceiling. A stored 30 Mbps policy yields a 30 Mbps target even on faster hardware. This is a scheduler ceiling. Measured application throughput depends on the link and endpoints.

To delegate an idle radio for an upcoming association, set `wmesh.global.qsdk_tdma_radios` to a space-separated list of `radio:expected-live-Mbps` entries. For example, `wifi1:30` authorizes reconciliation only if the old live quota is 30 and the separately committed `wireless.wifi1.tdma` policy already permits the higher rate. The delegated radio must use ungrouped TDMA, with no allocated group or station, and all five other tuple fields must agree. Uncommitted edits or unexpected live caps prevent the change. An empty list is the default.

The root AP supervisor performs this check before creating its AP. The main procd service also checks delegated radios before starting the controller or relay agent. A failed check leaves provisioning available. Existing associations stay connected. QSDK can cache the original quota on already-created groups and peers, so hardware verification uses a fresh association and the per-group and per-station limits in status. [T2 native WDS measurements](validation/t2-native-wds-capacity-root-2026-11-29.md)

For manual application, use `cameshd qsdk-limit -radio wifi1 -apply`. The command records the complete original tuple and boot/radio identity in private tmpfs before changing only the live speed limit. It independently reads back the result even if QSDK reports a setter error. To roll back after releasing the allocation, run `cameshd qsdk-limit -radio wifi1 -restore`. It verifies the original tuple and refuses to overwrite an unrelated change or replacement device. Remove the delegation before a subsequent service start if the previous quota should remain active. Neither the command nor the service edits the wireless configuration.

A read-only run on the physical root T2 reported `live=30 policy=30 driver_range=1..10240 target=30 empty=true` for wifi1. The configured policy therefore retained 30 Mbit/s. A separate operator-controlled A/B/A trial changed both radios before association. It measured 1.445/1.263 Gbit/s upload/download with the temporary higher ceiling. [Physical client results](validation/t2-fronthaul5-real-station-2026-11-30.md)
