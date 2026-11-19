# Link Quality Negotiation — Design Report

## 1. Current State

### What the protocol carries today

| Record | Size | Fields |
|--------|------|--------|
| RadioRecord | 10 B | Index, Band, Channel, Width, TxPower, **Utilization**, MLDLink, Flags |
| LinkRecord | 12 B | LocalRadio, Peer[6], **RSSI**, AgeMs, **Confidence**, Flags |

The agent comment in `agent.go:9-11` says explicitly: *"Reports therefore carry
low confidence until real per-radio telemetry (nl80211/vendor) is wired in."*

### What the agent already reads from nl80211

`measuredNeighbors` in `cmd/wmeshd/roles.go:189` reads full station dumps and
fills LinkRecord with real RSSI and Confidence=200. The `linkTelemetry` struct
(`status_json.go:647`) already captures TxMbps, RxMbps, TxRetries, TxFailed,
TxBytes, RxBytes per link — but these stay local (status JSON only). Survey data
(noise, busy/active) is collected into `surveyInfo` for the status file too.

### What the controller does with it

`controller.go:416` stores RadioRecord and LinkRecord verbatim.
`coord/engine.go:98` triggers HealRelocate when `BackhaulDBm <= WeakBackhaulDBm`
(-75 dBm hardcoded). The channel planner (`plan.go:151`) uses geometric overlap
to count conflicts — it has no busy% input. Steering dispatch
(`roles.go:1219`) sends BSS_TM_REQ on HealRelocate.

### Wire budget

MaxDatagram=1200, HeaderSize=72, TagSize=16 → MaxBody=1112.
Current MaxReportBody = 479 B. Headroom: 633 B.

---

## 2. Proposed Changes (A–F)

### A. nl80211 Telemetry Adapter

**What:** New package `internal/rfqual` — a pure-Go telemetry adapter that wraps
the existing nl80211 client calls (`Stations`, `GetStation`, `SurveyInUse`) and
produces enriched LinkRecord and RadioRecord with the new fields.

**Why native:** The nl80211 station/survey interface is the kernel's standard
export; it works across ath11k, ath12k, and all cfg80211 drivers without vendor
coupling. Already proven on the T2 hardware (all existing readings come from it).

**Fields harvested per link (from Station):**
- SignalDBm (already on wire as RSSI)
- TxBitrate100Kbps → TXRate
- TxRetries, TxFailed → retry ‰ = `retries * 1000 / (retries + packets)`
- InactiveMs → sample freshness

**Fields harvested per radio (from Survey):**
- NoiseDBm (noise floor, typically -92 to -80 on 6 GHz)
- BusyMs/TimeMs → channel busy %

### B. Wire Format v2

**Decision needed: two options.**

The report body is tagless and length-exact (`len(body) != need` → reject), so
any new field requires a version bump. The header already carries Version (byte 4)
and MaxVersion (byte 70), and Decode rejects `Version < MinVersion || Version >
Version`. Rolling upgrade: bump Version to 2, keep MinVersion at 1; a v1
controller ignores v2 reports from a v2 agent until the controller is upgraded.

#### Option (i): Widen existing records

| Record | v1 | v2 | New fields |
|--------|----|----|-----------|
| RadioRecord | 10 B | 18 B | +MAC[6] (the radio's netdev MAC), +NoiseDBm (int8), +BusyPct (uint8, 0–255 → 0–100%) |
| LinkRecord | 12 B | 16 B | +NoiseDBm (int8, copied from radio's survey at encode time), +TXRate (uint16, 100 Kbps units), +RetryPmil (uint8, retries per 1000 packets, saturating at 255) |

v2 MaxReportBody = 3 + 8×18 + 32×16 + 1×12 = **671 B** (fits in MaxBody=1112).

Pros: single parse path per version, all fields together.
Cons: breaks existing parsers; rolling upgrade window where v1 controller drops v2 reports.

#### Option (ii): New TelemetryRecord class

Add a 4th record type after positions: `TelemetryRecord` (one per link, keyed by
Peer MAC), with the extra fields. The 3 count bytes become 4.

Pros: v1 RadioRecord/LinkRecord stay identical; a v1 controller that skips the
trailing telemetry section can still use the base records.
Cons: duplicates Peer MAC per telem record; 4th count byte shifts body layout.

**Wire budget either way:**
Both fit comfortably. Option (i) is 671 B; option (ii) would be ~479 + 32×9 =
767 B.

### C. Deterministic Integer-Arithmetic Link Score

**Where:** `internal/coord/score.go` — pure, golden-tested, no allocation.

**Formula (all int32, no float):**

```
SNR      = RSSI - NoiseDBm           // dB, e.g. -45 - (-92) = 47
rateIdx  = lookupRate(SNR, Width)    // table: (SNR, Width) → expected Mbps
effective = rateIdx
           × (1000 - busyPmil) / 1000
           × (1000 - retryPmil) / 1000
score    = clamp(effective, 0, 255)  // uint8 on the wire, uint8 in coord
```

**Rate lookup table** — tabulated from 802.11be MCS/NSS curves, not computed:

| SNR (dB) | 20 MHz | 40 MHz | 80 MHz | 160 MHz |
|----------|--------|--------|--------|---------|
| ≤10 | 10 | 20 | 40 | 80 |
| 15 | 50 | 100 | 200 | 400 |
| 20 | 80 | 160 | 320 | 640 |
| 25 | 120 | 240 | 480 | 960 |
| 30 | 180 | 360 | 720 | 1200 |
| 35 | 230 | 460 | 920 | 1500 |
| ≥40 | 280 | 560 | 1120 | 1800 |

(Values in Mbps, linearly interpolated between rows, all integer.)

**Hysteresis:** Replace the single-threshold `WeakBackhaulDBm` with two
thresholds on the score: `relocateBelow` (triggers HealRelocate when score drops
below) and `stableAbove` (clears the heal when score rises above). Default gap of
20 points prevents churn.

**Cross-architecture determinism:** No `float32` or `float64` anywhere in the
scoring path. MIPS softfloat and ARM hardfloat would produce different rounding;
pure integer avoids this entirely.

### D. Spectrum Capture — Finding

**The kernel module cannot natively see RF spectrum.**

The `wmesh_ethertype` module registers via `dev_add_pack` for EtherType 0x88B5.
By this layer, mac80211's `rx_status` (which carries per-frame RSSI and noise) is
already stripped from `skb->cb`. The ath12k spectral scan FFT interface is
debugfs/relayfs — userspace-only, not callable from a kernel module. A module
calling ath12k internals wouldn't be portable across QSDK versions.

**The native path is nl80211 Survey (already implemented):**

`Client.SurveyInUse(ifindex)` currently returns only the in-use channel (the
parser filters `NL80211_SURVEY_INFO_IN_USE`). Changing it to a full dump
(`Client.SurveyAll`) returns noise + busy for every channel the driver has
visited, including off-channel surveys triggered by scan. This is the input the
channel planner needs to weight candidates by measured busy instead of geometric
overlap alone.

**Recommendation:** Extend `SurveyInUse` → add `SurveyDump` that returns all
channels, then feed the per-channel busy% into `PlanChannels.conflicts()` as a
weighting factor. No kernel module changes needed.

### E. Fast Reaction Path

**Mechanism:** The `wmproto.Urgent` flag and `MarkUrgent` already exist
(`agent.go:217`, `codec.go:92`). When a backhaul link is lost or the score drops
through the relocate threshold, the agent calls `MarkUrgent(wmproto.Urgent)` to
fire an immediate Announce.

**Current gap:** The controller side (`exchange.go`) does not force `QueryDue`
true on receiving an Urgent Announce — it goes through the normal QueryInterval
(1750 ms). The fix: when `ObserveAnnounce` sees `Flags & Urgent`, the controller
advances the next query time for that agent to `now`, making the reaction path:

```
link degrades → agent scores locally → MarkUrgent → Announce (immediate)
→ controller sees Urgent → QueryDue forced → Query (immediate)
→ Report (with updated telemetry) → controller re-plans → HealRelocate
```

Total: ~2× one-way latency + encode time ≈ 50–100 ms on the 6 GHz backhaul.
Compare current path: up to 1750 ms waiting for the next scheduled Query.

### F. NN Prediction for Ambiguous Cases

**When:** The deterministic score lands within ±margin of a threshold (e.g.,
score 40–60 against a relocate threshold of 50), or features disagree (high SNR
but high retry rate — which happens with hidden-node interference or multipath).

**Architecture:** Integer-only 2-layer MLP, 6 inputs → 8 hidden → 1 output:

- **Inputs (all uint8/int8, normalized to 0–255):**
  SNR, BusyPct, RetryPmil, TXRate (scaled), AgeMs (scaled), ScoreDelta

- **Weights:** int16 constants in Go source (quantized from trained float32).
  Accumulation in int32. ReLU via `max(0, x)`. Final sigmoid approximated by
  piecewise-linear (3 segments).

- **Output:** uint8 confidence adjustment: 0 = "definitely below threshold",
  255 = "definitely above". Gate: the NN runs only when the deterministic score
  is within the ambiguity margin.

- **Training data:** Does not exist yet. Ship the interface and an agent-side
  sample logger (writes (features, outcome) tuples to a ring file on /tmp) now.
  Collect data from the T2 lab over a few weeks, train offline, drop in int16
  weights as a Go constant array in a later commit. The NN code path is gated
  behind `NNWeightsLoaded bool` — until weights arrive, the deterministic score
  is authoritative.

**Cross-architecture safety:** int16 × int8 → int32, shift-based normalization,
no float. Identical on ARM64, ARMv7, MIPS, MIPS64.

---

## 3. Implementation Order

| Phase | Package | Depends on | Effort |
|-------|---------|-----------|--------|
| **1a** | `internal/rfqual` — telemetry adapter | nl80211 client (exists) | Small |
| **1b** | `internal/nl80211` — add SurveyDump | wire.go parseSurvey (exists) | Small |
| **2** | `internal/wmproto` — wire v2 records | Decision on option (i) or (ii) | Medium |
| **3** | `internal/coord/score.go` — deterministic scorer | Wire v2 fields | Medium |
| **4** | `internal/coord/engine.go` — hysteresis + plan weighting | Scorer | Small |
| **5** | `internal/wmproto/exchange.go` — Urgent → force QueryDue | None (independent) | Small |
| **6** | `internal/coord/nn.go` — NN interface + sample logger | Scorer | Medium |
| **7** | `cmd/wmeshd` — wire rfqual into measuredNeighbors | 1a + 2 | Small |

Phases 1a, 1b, and 5 are independent and can be done in parallel.

---

## 4. Decisions Needed

1. **Wire v2 layout:** Option (i) widen existing records, or option (ii) add a
   TelemetryRecord class? (i) is simpler; (ii) is more backward-compatible.

2. **Confirm:** Spectrum capture stays in userspace via nl80211 Survey dump (the
   kernel module path is a dead end for RF telemetry — see section D).

3. **NN timeline:** Ship the gated interface + sample logger now, train from
   collected T2 data later?
