# Predictive link-failure detection for wmeshd

Implementation plan for a lightweight neural network that predicts backhaul
link failure on production QSDK 12+ routers running wmeshd.

**Target hardware floor:** IPQ5332, quad-core Cortex-A53 @ 1.5 GHz, 512 MB RAM.
Lab T2 units are IPQ9574 (Cortex-A73 / 1.77 GiB), so they bound A53 from above
but do not represent the floor.

---

## 1. Decision summary

| # | Question | Decision | Rationale |
|---|----------|----------|-----------|
| 1 | Inference per link or per node? | **Per backhaul link** | QCA station dump is empty on AP/STA vaps (roles.go:225-227); only `GetStation` by known MAC works. MACs are available only for backhaul peers via `bhMgr.MeasuredPeers()`. Client-link prediction needs a MAC source that does not exist yet. Typical count: 1-4 backhaul links. |
| 2 | Inference cadence | **Every 2 s (tick)** | At 1-4 links x ~5 us/inference, total cost is 5-20 us per tick -- 0.001% of a core. The matmul is not the bottleneck; netlink round-trips are. |
| 3 | float32 vs int8/fixed-point | **float32** | 451 params x 4 bytes = 1.8 KiB. A53 scalar FMADDS is 4-cycle latency; Go emits FMADDS for `x*y+z` on arm64. No NEON, no quantization needed at this scale. |
| 4 | Agent-side or controller-side | **Agent-side** | Controller sees only RSSI/AgeMs/Confidence/Flags per link. The rich Station struct (retries, bitrates, bytes, durations) lives only on the agent. |
| 5 | Where in the loop | **Inline in tick** | Loop is single-threaded (loop_linux.go:29), agent/controller are "not safe for concurrent use." At microsecond cost, a goroutine adds complexity for no gain. |
| 6 | Training: central or local | **Central collection, offline training, ship weights as a flat binary file** | Per-node online retraining on a production AP risks a bad gradient step crashing the link budget. Near-zero labeled failure data exists today; Phase 1's job is partly to start collecting it. |
| 7 | Surfacing predictions | **LinkRecord.Flags bits 4-7** | `ParseReport` does not validate flag bits -- old controllers ignore unknown bits, no wire version bump needed. Status JSON gets additive booleans. |

---

## 2. CPU and memory budgets

### 2.1 Inference cost (MLP forward pass)

Architecture: 17 -> 16 -> 8 -> 3 (17 features; see feature table).

| Layer | Multiply-adds | FP ops |
|-------|--------------|--------|
| Input -> Hidden1 (17x16) | 272 FMA + 16 bias + 16 ReLU | 304 |
| Hidden1 -> Hidden2 (16x8) | 128 FMA + 8 bias + 8 ReLU | 144 |
| Hidden2 -> Output (8x3) | 24 FMA + 3 bias + 3 softmax | 30 |
| **Total** | | **478 FP ops** |

Parameters: (17x16 + 16) + (16x8 + 8) + (8x3 + 3) = 272+16 + 128+8 + 24+3 = **451 parameters**.

ARM Cortex-A53 scalar FMADDS: 4-cycle latency, 1-cycle throughput (ARM Cortex-A53
Software Optimization Guide, section 3.14). In-order pipeline means the
single-accumulator dot product is latency-bound: a naive loop across the 17-wide
input vector takes 17 x 4 = 68 cycles per output neuron, not 17 x 1.

Worst case: 478 x 4 cycles / 1.5 GHz = **1.3 us** per inference. With Go bounds
checks, function call overhead, and cache-miss pessimism: **~5 us**.

For 4 backhaul links: 4 x 5 us = 20 us every 2 seconds = **0.001% of one core**.

Softmax involves 3 exp() calls. `math.Exp` on arm64 is ~100 ns; total 300 ns,
absorbed into the 5 us estimate.

**Validation:** benchmark on-device with `go test -bench` cross-compiled for
linux/arm64. T2 is A73, so the number bounds A53 from above.

### 2.2 Memory

| Component | Bytes |
|-----------|-------|
| Weights: 451 x float32 + version + CRC | 1,812 |
| Feature ring: 4 links x 32 samples x 17 float32 | 8,704 |
| Delta/EWM scratch per link | 288 |
| Anomaly state per link | 128 |
| Total NN subsystem | **~11 KiB** |

Current wmeshd RSS: ~8-12 MB. The NN adds 0.1% to RSS. No concern.

### 2.3 Netlink cost (the real bottleneck)

Each `GetStation(ifindex, mac)` is a genl round-trip: ~100-500 us depending on
driver. `SurveyInUse(ifindex)` is another. The measured-link pipeline in
`measuredNeighbors.Links()` already calls `GetStation` for each backhaul peer
(roles.go:228-260). The feature collector intercepts this existing struct --
it adds **zero additional syscalls** for station data.

Survey data (`SurveyInUse`) adds one genl call per backhaul radio. On the QCA 5.4
kernel, `SurveyInUse` delivery is **unverified** (doit GET_INTERFACE replies are
not delivered on this target -- probe_linux.go:96-98). Survey features are
therefore optional and masked in Phase 1.

---

## 3. Feature engineering

### 3.1 Feature table

All features are sourced from `nlwifi.Station` (already fetched for backhaul
peers) and `nlwifi.Survey` (one additional call, optional).

| # | Name | Source field | Transform | Clamp/range | Presence guard |
|---|------|-------------|-----------|-------------|----------------|
| 1 | rssi | Station.SignalDBm | (x + 30) / 70 | [-100, 0] -> [0, 1] | HaveSignal; else masked |
| 2 | rssi_delta | RSSI[t] - RSSI[t-1] | / 30 | [-1, 1] | 2+ samples |
| 3 | rssi_ewm | EWM(RSSI, alpha=0.3) | (x + 30) / 70 | [0, 1] | 4+ samples |
| 4 | rssi_variance | Var(RSSI, window=8) | / 100 | [0, 1] | 8+ samples |
| 5 | tx_retry_ratio | dTxRetries / dTxPackets | raw | [0, 1] | HaveTxRetries AND dTxPackets > 10 |
| 6 | tx_fail_ratio | dTxFailed / dTxPackets | raw | [0, 1] | HaveTxFailed AND dTxPackets > 10 |
| 7 | tx_bitrate | Station.TxBitrate100kbps | / 24010 (EHT max) | [0, 1] | HaveTx |
| 8 | rx_bitrate | Station.RxBitrate100kbps | / 24010 | [0, 1] | HaveRx |
| 9 | bitrate_delta | TxBitrate[t] - TxBitrate[t-1] | / 24010 | [-1, 1] | 2+ samples |
| 10 | inactive_ms | Station.InactiveMs | / 10000 | [0, 1] | always |
| 11 | tx_bytes_rate | dTxBytes / dt_sec | / 1e9 | [0, 1] | HaveTxBytes AND 2+ samples |
| 12 | rx_bytes_rate | dRxBytes / dt_sec | / 1e9 | [0, 1] | HaveRxBytes AND 2+ samples |
| 13 | tx_duration_frac | dTxDurationUS / dt_us | raw | [0, 1] | HaveTxDuration AND 2+ samples |
| 14 | rx_duration_frac | dRxDurationUS / dt_us | raw | [0, 1] | HaveRxDuration AND 2+ samples |
| 15 | noise_dbm | Survey.NoiseDBm | (x + 60) / 50 | [0, 1] | survey available |
| 16 | channel_busy_frac | dBusyMs / dActiveMs | raw | [0, 1] | survey available AND dActiveMs > 0 |
| 17 | link_age_norm | time since first seen | / 300 (5 min) | [0, 1] | always |

**Masked features** (presence guard fails) are set to 0.5 (neutral midpoint) and
a companion mask bit can optionally be an 18th input, but Phase 1 omits it for
simplicity.

### 3.2 Delta and counter handling

Station counters (TxBytes, TxPackets, TxRetries, TxFailed, durations) are
cumulative and **reset on reassociation** (new < old). When `new < old`:
- Delta = 0 for the ratio features.
- A boolean "link bounced" is a strong signal -- in Phase 1 it fires the
  `RuleSilence` anomaly detector directly.

uint32 TxPackets wraps in ~4.6 days at 10k pps (high backhaul rate). The delta
computation must handle wrapping: if `new < old && old - new > 0x80000000`, treat
it as a forward wrap.

### 3.3 Signal quirk

The QCA firmware on T2 sometimes reports positive RSSI values. `nlwifi.convert()`
(nlwifi.go:71-79) handles this: with `WMESH_QCA_RSSI_MAGNITUDE=1` it negates; otherwise it
masks (`HaveSignal=false`). The feature collector takes `SignalDBm` **after**
`convert()` and respects `HaveSignal`.

---

## 4. Labels and training data

### 4.1 Failure definition

A label is attached retroactively to the sample window preceding a failure event:

| Label | Meaning | Source |
|-------|---------|--------|
| 0 = Healthy | Link operating normally | Absence of events 1 or 2 |
| 1 = Degrading | Link will fail within 10-30 s | Assigned to samples in [T-30s, T-10s] window before event |
| 2 = Failing | Link will fail within 10 s | Assigned to samples in [T-10s, T] window before event |

**Failure events** (observable on the agent):
- `backhaulManager.downAt` goes non-zero (roles.go:637-641): `link.Matches()` failed.
- `backhaulManager.gen` incremented on a down->up or up->down transition.
- Backhaul link teardown + re-formation (roles.go:648-660).

**Prediction horizon:** The reactive path notices a down link in `backhaulCheck` = 2 s
and re-forms after scan+SAE (~5-20 s). `backhaulGrace` = 8 s. A prediction earns its
keep only if it fires **10+ seconds before** the reactive path would notice, giving
the controller time to pre-position a reroute or alert the operator.

### 4.2 Collection strategy

**On-device (Phase 1):**
- Binary ring buffer in RAM. Per link: 32 samples x 17 float32 = 2,176 bytes.
  Total for 4 links: 8,704 bytes. Negligible.
- On a failure event: flush the preceding 60 s of samples (30 entries) to
  `/tmp/wmeshd-train-YYYYMMDD.bin`. `/tmp` is tmpfs, no flash wear.
- During normal operation: flush 1-in-30 samples (one per minute) to the same
  file, capped at 1 MiB/day. This provides negative examples without
  overwhelming storage.
- Overlay free is ~25 MiB (DEVICE-BASELINE.md). **Never write to overlay.**

**Off-device collection:**
- A management agent (ISPApp or similar) pulls `/tmp/wmeshd-train-*.bin` files.
- The controller's status JSON (already written every 2 s) can include a
  `training_samples_pending` count so the management agent knows when to pull.

### 4.3 Binary record format

```
// Fixed-width, no framing overhead. All little-endian (matches arm64).
// Offset  Size  Field
// 0       6     peer MAC
// 6       2     padding (zero)
// 8       8     timestamp (unix nanos, uint64)
// 16      1     label (0=healthy, 1=degrading, 2=failing, 0xff=unlabeled)
// 17      3     padding (zero)
// 20      4     feature_mask (uint32, bit per optional feature)
// 24      68    17 x float32 features
// Total: 92 bytes per record
```

At 1 sample/min for 4 links: 4 x 1440 x 92 = 530 KiB/day of negative examples.
Burst around failures: 4 x 30 x 92 = 11 KiB per event. Well within `/tmp` tmpfs.

---

## 5. Go code sketches

### 5.1 MLP forward pass (internal/predict/mlp.go)

```go
package predict

import "math"

// Dims for the 17->16->8->3 network.
const (
    InputSize   = 17
    Hidden1Size = 16
    Hidden2Size = 8
    OutputSize  = 3  // healthy, degrading, failing
)

// Weights is a flat-binary weight file loaded at startup.
// Weight file layout (little-endian, matches arm64):
//   version  u32          4 bytes   (must be 1)
//   W1       17*16 f32    1088 bytes
//   B1       16 f32       64 bytes
//   W2       16*8 f32     512 bytes
//   B2       8 f32        32 bytes
//   W3       8*3 f32      96 bytes
//   B3       3 f32        12 bytes
//   crc32    u32          4 bytes   (IEEE CRC32 of all preceding bytes)
//   Total: 1812 bytes
type Weights struct {
    W1 [Hidden1Size][InputSize]float32
    B1 [Hidden1Size]float32
    W2 [Hidden2Size][Hidden1Size]float32
    B2 [Hidden2Size]float32
    W3 [OutputSize][Hidden2Size]float32
    B3 [OutputSize]float32
}

// Prediction holds the softmax output and the winning class.
type Prediction struct {
    Probs [OutputSize]float32 // softmax probabilities
    Class int                 // argmax
}

// Forward runs one inference. features must have length InputSize.
// No allocation. ~5 us on Cortex-A53 @ 1.5 GHz.
func Forward(w *Weights, features *[InputSize]float32) Prediction {
    var h1 [Hidden1Size]float32
    for i := range h1 {
        sum := w.B1[i]
        for j := range features {
            sum += w.W1[i][j] * features[j]
        }
        if sum < 0 {
            sum = 0 // ReLU
        }
        h1[i] = sum
    }

    var h2 [Hidden2Size]float32
    for i := range h2 {
        sum := w.B2[i]
        for j := range h1 {
            sum += w.W2[i][j] * h1[j]
        }
        if sum < 0 {
            sum = 0
        }
        h2[i] = sum
    }

    var logits [OutputSize]float32
    maxLogit := float32(-math.MaxFloat32)
    for i := range logits {
        sum := w.B3[i]
        for j := range h2 {
            sum += w.W3[i][j] * h2[j]
        }
        logits[i] = sum
        if sum > maxLogit {
            maxLogit = sum
        }
    }

    // Numerically stable softmax.
    var p Prediction
    var denom float32
    for i := range logits {
        p.Probs[i] = float32(math.Exp(float64(logits[i] - maxLogit)))
        denom += p.Probs[i]
    }
    best := 0
    for i := range p.Probs {
        p.Probs[i] /= denom
        if p.Probs[i] > p.Probs[best] {
            best = i
        }
    }
    p.Class = best
    return p
}
```

### 5.2 Weight file loader

```go
package predict

import (
    "encoding/binary"
    "errors"
    "hash/crc32"
    "math"
    "os"
)

// WeightFileSize: version(4) + 451*f32(1804) + crc32(4) = 1812.
const WeightFileSize = 4 + 451*4 + 4

// LoadWeights reads the weight file. Called once at startup.
// On any error, the caller falls back to rules-only mode.
func LoadWeights(path string) (*Weights, error) {
    data, err := os.ReadFile(path)
    if err != nil {
        return nil, err
    }
    if len(data) != WeightFileSize {
        return nil, errors.New("predict: weight file wrong size")
    }
    // Check version.
    version := binary.LittleEndian.Uint32(data[0:4])
    if version != 1 {
        return nil, errors.New("predict: unsupported weight file version")
    }
    // Check CRC32.
    payload := data[:len(data)-4]
    stored := binary.LittleEndian.Uint32(data[len(data)-4:])
    if crc32.ChecksumIEEE(payload) != stored {
        return nil, errors.New("predict: weight file CRC mismatch")
    }
    w := new(Weights)
    off := 4 // skip version

    // Direct decode into the struct fields:
    for i := range w.W1 {
        for j := range w.W1[i] {
            w.W1[i][j] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
            off += 4
        }
    }
    for i := range w.B1 {
        w.B1[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
        off += 4
    }
    for i := range w.W2 {
        for j := range w.W2[i] {
            w.W2[i][j] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
            off += 4
        }
    }
    for i := range w.B2 {
        w.B2[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
        off += 4
    }
    for i := range w.W3 {
        for j := range w.W3[i] {
            w.W3[i][j] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
            off += 4
        }
    }
    for i := range w.B3 {
        w.B3[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
        off += 4
    }
    return w, nil
}
```

### 5.3 Feature collector and history ring

```go
package predict

import "wantasticmesh/internal/nlwifi"

const (
    HistoryLen = 32 // samples per link, ~64 s at 2 s tick
    MaxPeers   = 4  // backhaul links; matches typical deployment
)

// LinkHistory tracks per-peer feature history. Fixed arrays, no allocation.
// Modeled after observedNeighbors in roles.go (lines 90-123).
type LinkHistory struct {
    used     [MaxPeers]bool
    mac      [MaxPeers][6]byte
    ring     [MaxPeers][HistoryLen]Sample
    head     [MaxPeers]int
    count    [MaxPeers]int
    prevSta  [MaxPeers]nlwifi.Station // previous sample for deltas
    hasPrev  [MaxPeers]bool
    firstAt  [MaxPeers]int64 // unix nanos when first seen
    lastAt   [MaxPeers]int64 // last Record time, for LRU eviction
    Anomaly  [MaxPeers]LinkAnomalyState // exported for integration
}

// Sample is one timestamped feature vector.
type Sample struct {
    Features [InputSize]float32
    Mask     uint32 // bit per feature: 1 = valid, 0 = masked
    UnixNano int64
}

// slot returns the index for a peer MAC, allocating or LRU-evicting if needed.
// Modeled on observedNeighbors.note (roles.go:97-123).
func (h *LinkHistory) slot(mac [6]byte) int {
    free, oldest := -1, -1
    for i := range h.used {
        if !h.used[i] {
            if free < 0 {
                free = i
            }
            continue
        }
        if h.mac[i] == mac {
            return i
        }
        if oldest < 0 || h.lastAt[i] < h.lastAt[oldest] {
            oldest = i
        }
    }
    idx := free
    if idx < 0 {
        idx = oldest // evict LRU
    }
    if idx < 0 {
        return -1
    }
    h.used[idx] = true
    h.mac[idx] = mac
    h.hasPrev[idx] = false
    h.count[idx] = 0
    h.head[idx] = 0
    h.firstAt[idx] = 0
    h.lastAt[idx] = 0
    h.Anomaly[idx] = LinkAnomalyState{}
    return idx
}

// Record computes features from a Station reading and appends to the ring.
// Returns the peer slot index (for the caller to access Anomaly[idx]) and the
// sample pointer. idx is -1 if no slot was available (should not happen with
// LRU eviction and MaxPeers >= typical backhaul count).
func (h *LinkHistory) Record(mac [6]byte, st nlwifi.Station, nowNano int64,
    noise int8, busyMs, activeMs uint64, haveSurvey bool) (idx int, s *Sample) {

    idx = h.slot(mac)
    if idx < 0 {
        return -1, nil
    }
    if h.firstAt[idx] == 0 {
        h.firstAt[idx] = nowNano
    }
    h.lastAt[idx] = nowNano

    var s Sample
    s.UnixNano = nowNano
    s.Mask = 0

    // Feature 0: rssi
    if st.HaveSignal {
        s.Features[0] = clamp01((float32(st.SignalDBm) + 30) / 70)
        s.Mask |= 1 << 0
    } else {
        s.Features[0] = 0.5
    }

    // Features 1-4: rssi delta, ewm, variance (need history)
    if h.hasPrev[idx] && st.HaveSignal && h.prevSta[idx].HaveSignal {
        delta := float32(st.SignalDBm) - float32(h.prevSta[idx].SignalDBm)
        s.Features[1] = clamp(-1, 1, delta/30)
        s.Mask |= 1 << 1
    } else {
        s.Features[1] = 0
    }
    // EWM and variance computed from ring (deferred to after push for simplicity)
    s.Features[2] = 0.5 // placeholder; filled by computeEWM after push
    s.Features[3] = 0   // placeholder; filled by computeVariance after push

    // Feature 5: tx_retry_ratio
    if st.HaveTxRetries && st.HaveTxPackets && h.hasPrev[idx] {
        dPkts := deltau32(h.prevSta[idx].TxPackets, st.TxPackets)
        dRetries := deltau32(h.prevSta[idx].TxRetries, st.TxRetries)
        if dPkts > 10 {
            s.Features[4] = clamp01(float32(dRetries) / float32(dPkts))
            s.Mask |= 1 << 4
        } else {
            s.Features[4] = 0.5
        }
    } else {
        s.Features[4] = 0.5
    }

    // Feature 6: tx_fail_ratio
    if st.HaveTxFailed && st.HaveTxPackets && h.hasPrev[idx] {
        dPkts := deltau32(h.prevSta[idx].TxPackets, st.TxPackets)
        dFailed := deltau32(h.prevSta[idx].TxFailed, st.TxFailed)
        if dPkts > 10 {
            s.Features[5] = clamp01(float32(dFailed) / float32(dPkts))
            s.Mask |= 1 << 5
        } else {
            s.Features[5] = 0.5
        }
    } else {
        s.Features[5] = 0.5
    }

    // Feature 7: tx_bitrate
    if st.HaveTx {
        s.Features[6] = clamp01(float32(st.TxBitrate100kbps) / 24010)
        s.Mask |= 1 << 6
    } else {
        s.Features[6] = 0.5
    }

    // Feature 8: rx_bitrate
    if st.HaveRx {
        s.Features[7] = clamp01(float32(st.RxBitrate100kbps) / 24010)
        s.Mask |= 1 << 7
    } else {
        s.Features[7] = 0.5
    }

    // Feature 9: bitrate_delta
    if st.HaveTx && h.hasPrev[idx] && h.prevSta[idx].HaveTx {
        delta := float32(st.TxBitrate100kbps) - float32(h.prevSta[idx].TxBitrate100kbps)
        s.Features[8] = clamp(-1, 1, delta/24010)
        s.Mask |= 1 << 8
    } else {
        s.Features[8] = 0
    }

    // Feature 10: inactive_ms
    s.Features[9] = clamp01(float32(st.InactiveMs) / 10000)
    s.Mask |= 1 << 9

    // Features 11-14: byte/duration rates (need prev + timing)
    if h.hasPrev[idx] {
        dtSec := float32(nowNano-h.ring[idx][prev(h.head[idx])].UnixNano) / 1e9
        if dtSec > 0.1 {
            if st.HaveTxBytes {
                dBytes := deltau64(h.prevSta[idx].TxBytes, st.TxBytes)
                s.Features[10] = clamp01(float32(dBytes) / dtSec / 1e9)
                s.Mask |= 1 << 10
            }
            if st.HaveRxBytes {
                dBytes := deltau64(h.prevSta[idx].RxBytes, st.RxBytes)
                s.Features[11] = clamp01(float32(dBytes) / dtSec / 1e9)
                s.Mask |= 1 << 11
            }
            dtUS := dtSec * 1e6
            if st.HaveTxDuration {
                dUS := deltau64(h.prevSta[idx].TxDurationUS, st.TxDurationUS)
                s.Features[12] = clamp01(float32(dUS) / dtUS)
                s.Mask |= 1 << 12
            }
            if st.HaveRxDuration {
                dUS := deltau64(h.prevSta[idx].RxDurationUS, st.RxDurationUS)
                s.Features[13] = clamp01(float32(dUS) / dtUS)
                s.Mask |= 1 << 13
            }
        }
    }

    // Features 15-16: survey (noise, channel busy)
    if haveSurvey {
        s.Features[14] = clamp01((float32(noise) + 60) / 50)
        s.Mask |= 1 << 14
        if activeMs > 0 {
            s.Features[15] = clamp01(float32(busyMs) / float32(activeMs))
            s.Mask |= 1 << 15
        }
    } else {
        s.Features[14] = 0.5
        s.Features[15] = 0.5
    }

    // Feature 17: link age
    ageSec := float32(nowNano-h.firstAt[idx]) / 1e9
    s.Features[16] = clamp01(ageSec / 300)
    s.Mask |= 1 << 16

    // Push to ring.
    h.ring[idx][h.head[idx]] = s
    h.head[idx] = (h.head[idx] + 1) % HistoryLen
    if h.count[idx] < HistoryLen {
        h.count[idx]++
    }
    h.prevSta[idx] = st
    h.hasPrev[idx] = true

    // Backfill EWM and variance from ring.
    h.computeEWM(idx)
    h.computeVariance(idx)

    // Update max bitrate in last 8 samples for MCS collapse rule.
    h.updateMaxBitrate8(idx)

    latest := &h.ring[idx][prev(h.head[idx])]
    return idx, latest
}

func (h *LinkHistory) updateMaxBitrate8(idx int) {
    n := h.count[idx]
    window := 8
    if n < window {
        window = n
    }
    var maxBR float32
    start := (h.head[idx] - window + HistoryLen) % HistoryLen
    for i := 0; i < window; i++ {
        pos := (start + i) % HistoryLen
        if h.ring[idx][pos].Mask&(1<<6) != 0 {
            br := h.ring[idx][pos].Features[6]
            if br > maxBR {
                maxBR = br
            }
        }
    }
    h.Anomaly[idx].MaxBitrate8 = maxBR
}

func prev(head int) int {
    if head == 0 {
        return HistoryLen - 1
    }
    return head - 1
}

func (h *LinkHistory) computeEWM(idx int) {
    const alpha = 0.3
    n := h.count[idx]
    if n < 4 {
        return
    }
    start := (h.head[idx] - n + HistoryLen) % HistoryLen
    ewm := h.ring[idx][start].Features[0]
    for i := 1; i < n; i++ {
        pos := (start + i) % HistoryLen
        ewm = alpha*h.ring[idx][pos].Features[0] + (1-alpha)*ewm
    }
    latest := prev(h.head[idx])
    h.ring[idx][latest].Features[2] = ewm
    h.ring[idx][latest].Mask |= 1 << 2
}

func (h *LinkHistory) computeVariance(idx int) {
    n := h.count[idx]
    window := 8
    if n < window {
        return
    }
    var sum, sumSq float32
    start := (h.head[idx] - window + HistoryLen) % HistoryLen
    for i := 0; i < window; i++ {
        pos := (start + i) % HistoryLen
        v := h.ring[idx][pos].Features[0]
        sum += v
        sumSq += v * v
    }
    mean := sum / float32(window)
    variance := sumSq/float32(window) - mean*mean
    latest := prev(h.head[idx])
    h.ring[idx][latest].Features[3] = clamp01(variance / 0.01) // normalize: var of 0.01 -> 1.0
    h.ring[idx][latest].Mask |= 1 << 3
}

func clamp01(x float32) float32   { return clamp(0, 1, x) }
func clamp(lo, hi, x float32) float32 {
    if x < lo { return lo }
    if x > hi { return hi }
    return x
}

func deltau32(old, new_ uint32) uint32 {
    if new_ >= old {
        return new_ - old
    }
    // Counter reset (reassoc) or wrap.
    if old-new_ > 0x80000000 {
        return new_ + (0xFFFFFFFF - old) + 1 // forward wrap
    }
    return 0 // reset: treat as zero delta
}

func deltau64(old, new_ uint64) uint64 {
    if new_ >= old {
        return new_ - old
    }
    return 0 // reset
}
```

### 5.4 Rule-based anomaly detector (Phase 1)

```go
package predict

// AnomalyFlags for LinkRecord.Flags bits 4-7.
const (
    LinkAnomaly   uint8 = 1 << 4 // at least one rule fired
    LinkDegrading uint8 = 1 << 5 // NN or multi-rule: link trending toward failure
    // bits 6-7 reserved for Phase 2+
)

// Rule thresholds. Anchored to existing constants in the codebase:
// - WeakBackhaulDBm = -75 (coord/engine.go:19)
// - backhaulGrace = 8 s (roles.go:527)
// - neighborTTL = 90 s (roles.go:48)
// - DefaultStaleTTL = 30 s (controller.go:30)
const (
    // RuleRSSIDrop: RSSI dropped >12 dB in one sample (2 s).
    // 12 dB is 16x power change -- not normal fading.
    ThreshRSSIDrop float32 = 12.0 / 30.0 // normalized

    // RuleRetrySpike: retry ratio exceeds 40% with >=10 packets in the window.
    ThreshRetrySpike float32 = 0.40

    // RuleFailSpike: fail ratio exceeds 10%.
    ThreshFailSpike float32 = 0.10

    // RuleMCSCollapse: tx bitrate dropped to <25% of its recent max (8-sample window).
    ThreshMCSCollapse float32 = 0.25

    // RuleSilence: InactiveMs > 4000 on a backhaul STA with KeepAwake on.
    // KeepAwake disables power save (roles.go:693), so inactivity >4s means
    // the peer is not responding.
    ThreshSilenceMs float32 = 4000.0 / 10000.0 // normalized

    // RuleWeakRSSI: RSSI below the coord engine's weak threshold.
    ThreshWeakRSSI float32 = -75.0 // raw dBm, checked before normalization
)

type AnomalyResult struct {
    Flags      uint8 // bits to OR into LinkRecord.Flags
    RulesFired int
    Details    [6]bool // which rules fired
}

// LinkAnomalyState tracks per-link state for the anomaly detector.
type LinkAnomalyState struct {
    ConsecutiveSingle int     // how many consecutive ticks exactly 1 rule fired
    MaxBitrate8       float32 // max normalized tx bitrate in last 8 samples
}

// RuleNames for logging.
var RuleNames = [6]string{
    "rssi_drop", "retry_spike", "fail_spike",
    "mcs_collapse", "silence", "weak_rssi",
}

// EvaluateRules runs the Phase 1 anomaly detector against the current sample
// for one link. Returns flags to OR into LinkRecord.Flags.
//
// Hysteresis: anomaly fires when >=2 rules fire, or 1 rule fires on 2
// consecutive samples. This avoids false positives from transient events
// (e.g., a client roaming past the backhaul radio).
//
// Client roaming is out of scope: the detector runs only on backhaul links
// (identified by LinkBackhaul flag), and clients do not appear in the
// backhaul peer set.
func EvaluateRules(cur *Sample, rawRSSI int8, state *LinkAnomalyState) AnomalyResult {
    var r AnomalyResult

    // Rule 0: RSSI drop
    if cur.Mask&(1<<1) != 0 && cur.Features[1] < -ThreshRSSIDrop {
        r.Details[0] = true
        r.RulesFired++
    }

    // Rule 1: retry spike
    if cur.Mask&(1<<4) != 0 && cur.Features[4] > ThreshRetrySpike {
        r.Details[1] = true
        r.RulesFired++
    }

    // Rule 2: fail spike
    if cur.Mask&(1<<5) != 0 && cur.Features[5] > ThreshFailSpike {
        r.Details[2] = true
        r.RulesFired++
    }

    // Rule 3: MCS collapse (tx bitrate < 25% of recent max)
    // state.MaxBitrate8 is maintained by the caller from the 8-sample ring window.
    if cur.Mask&(1<<6) != 0 && state.MaxBitrate8 > 0.05 {
        if cur.Features[6] < ThreshMCSCollapse*state.MaxBitrate8 {
            r.Details[3] = true
            r.RulesFired++
        }
    }

    // Rule 4: silence
    if cur.Mask&(1<<9) != 0 && cur.Features[9] > ThreshSilenceMs {
        r.Details[4] = true
        r.RulesFired++
    }

    // Rule 5: weak RSSI (absolute, not delta)
    if cur.Mask&(1<<0) != 0 && rawRSSI != 0 && rawRSSI <= int8(ThreshWeakRSSI) {
        r.Details[5] = true
        r.RulesFired++
    }

    // Hysteresis: fire anomaly on >=2 rules, or 1 rule on 2 consecutive ticks.
    if r.RulesFired >= 2 {
        r.Flags |= LinkAnomaly
        state.ConsecutiveSingle = 0
    } else if r.RulesFired == 1 {
        state.ConsecutiveSingle++
        if state.ConsecutiveSingle >= 2 {
            r.Flags |= LinkAnomaly
        }
    } else {
        state.ConsecutiveSingle = 0
    }

    // Degrading: anomaly + (weak RSSI or MCS collapse or retry+fail together)
    if r.Flags&LinkAnomaly != 0 {
        if r.Details[5] || r.Details[3] || (r.Details[1] && r.Details[2]) {
            r.Flags |= LinkDegrading
        }
    }

    return r
}
```

### 5.5 Integration into measuredNeighbors.Links()

The feature collector hooks into the existing measured-link pipeline. The key
insight: `measuredNeighbors.Links()` (roles.go:184-260) already fetches the full
`nlwifi.Station` struct for each backhaul peer and discards the rich fields,
keeping only MAC/RSSI/InactiveMs. The collector intercepts this struct at zero
additional syscall cost.

```go
// In measuredNeighbors (roles.go), add fields:
//
//   type measuredNeighbors struct {
//       src      *radio.Source
//       peers    peerProvider
//       history  predict.LinkHistory          // NEW
//       weights  *predict.Weights             // nil until loaded (Phase 2)
//   }
//
// In the Links() method, after each GetStation call succeeds, before building
// the LinkRecord:

/*
    // --- predict integration (Phase 1: rules only) ---
    nowNano := now.UnixNano()
    // Survey is best-effort; on QCA 5.4 it may not be delivered.
    var noise int8
    var busyMs, activeMs uint64
    haveSurvey := false
    if surveyIfIndex, serr := nlwifi.IfIndex(pr.StaIfName); serr == nil {
        if sv, ok, _ := nlwifi.SurveyInUse(surveyIfIndex); ok {
            noise, busyMs, activeMs = sv.NoiseDBm, sv.BusyMs, sv.ActiveMs
            haveSurvey = true
        }
    }
    peerIdx, sample := m.history.Record(pr.MAC, st, nowNano, noise, busyMs, activeMs, haveSurvey)

    // Phase 1: rule-based anomaly detection
    var anomalyFlags uint8
    if peerIdx >= 0 && sample != nil {
        anomaly := predict.EvaluateRules(sample, st.SignalDBm, &m.history.Anomaly[peerIdx])
        anomalyFlags = anomaly.Flags
    }

    // Phase 2 (future): NN inference
    // if m.weights != nil && sample != nil {
    //     pred := predict.Forward(m.weights, &sample.Features)
    //     if pred.Class >= 1 && pred.Probs[pred.Class] > 0.7 {
    //         anomalyFlags |= predict.LinkDegrading
    //     }
    //     if pred.Class == 2 && pred.Probs[2] > 0.8 {
    //         anomalyFlags |= predict.LinkAnomaly
    //     }
    // }

    // The anomaly flags are OR'd into the LinkRecord that goes on the wire.
    // Old controllers/parsers ignore bits 4-7 (report.go does not validate them).
    flags |= anomalyFlags
*/
```

**Important limitation:** Phase 1 prediction is **uplink-only from the leaf**.
The parent AP never measures its children on QCA (station dump empty for AP vaps);
only `GetStation` by known MAC works for the STA side. The leaf's uplink to its
parent is the high-value backhaul link to protect.

### 5.6 Training data flush (event hook)

The tick function in `runAgent` (roles.go:1351-1390) already detects backhaul
generation changes:

```go
    gen := bhMgr.generation()
    genChanged := gen != lastGen
```

This is the hook for labeling and flushing training data:

```go
// In the tick function, after genChanged is computed:
/*
    if genChanged && !bhMgr.up() {
        // Backhaul just went down. Label the ring contents by age:
        //   T-30s .. T-10s  -> label 1 (degrading)
        //   T-10s .. T      -> label 2 (failing)
        // Then flush to /tmp.
        m.history.FlushLabeled("/tmp/wmeshd-train.bin", nowNano, func(ageSec float32) uint8 {
            if ageSec >= 10 && ageSec <= 30 {
                return 1
            }
            if ageSec < 10 {
                return 2
            }
            return 0 // too old, label as healthy
        })
    }

    // Periodic: flush 1-in-30 samples for negative examples (once per minute).
    if tickCount%30 == 0 {
        m.history.FlushUnlabeled("/tmp/wmeshd-train.bin")
    }
*/
```

The `FlushLabeled` method on `LinkHistory`:

```go
package predict

import (
    "encoding/binary"
    "math"
    "os"
)

// FlushLabeled writes labeled samples from the ring to a binary file (append).
// labelFn maps age in seconds to a label (0=healthy, 1=degrading, 2=failing).
func (h *LinkHistory) FlushLabeled(path string, nowNano int64, labelFn func(ageSec float32) uint8) error {
    f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
    if err != nil {
        return err
    }
    defer f.Close()

    var buf [96]byte // per-record buffer: MAC(6)+pad(2)+ts(8)+label(1)+pad(3)+mask(4)+features(72)
    for peer := range h.used {
        if !h.used[peer] {
            continue
        }
        n := h.count[peer]
        start := (h.head[peer] - n + HistoryLen) % HistoryLen
        for i := 0; i < n; i++ {
            pos := (start + i) % HistoryLen
            s := &h.ring[peer][pos]
            ageSec := float32(nowNano-s.UnixNano) / 1e9
            label := labelFn(ageSec)

            copy(buf[0:6], h.mac[peer][:])
            buf[6], buf[7] = 0, 0
            binary.LittleEndian.PutUint64(buf[8:16], uint64(s.UnixNano))
            buf[16] = label
            buf[17], buf[18], buf[19] = 0, 0, 0
            binary.LittleEndian.PutUint32(buf[20:24], s.Mask)
            for fi := 0; fi < InputSize; fi++ {
                binary.LittleEndian.PutUint32(buf[24+fi*4:28+fi*4],
                    math.Float32bits(s.Features[fi]))
            }
            _, _ = f.Write(buf[:24+InputSize*4])
        }
    }
    return nil
}

// FlushUnlabeled writes the most recent sample per link with label=0xff (unlabeled).
func (h *LinkHistory) FlushUnlabeled(path string) error {
    f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
    if err != nil {
        return err
    }
    defer f.Close()

    var buf [96]byte
    for peer := range h.used {
        if !h.used[peer] || h.count[peer] == 0 {
            continue
        }
        pos := prev(h.head[peer])
        s := &h.ring[peer][pos]

        copy(buf[0:6], h.mac[peer][:])
        buf[6], buf[7] = 0, 0
        binary.LittleEndian.PutUint64(buf[8:16], uint64(s.UnixNano))
        buf[16] = 0xFF // unlabeled
        buf[17], buf[18], buf[19] = 0, 0, 0
        binary.LittleEndian.PutUint32(buf[20:24], s.Mask)
        for fi := 0; fi < InputSize; fi++ {
            binary.LittleEndian.PutUint32(buf[24+fi*4:28+fi*4],
                math.Float32bits(s.Features[fi]))
        }
        _, _ = f.Write(buf[:24+InputSize*4])
    }
    return nil
}
```

### 5.6 Status JSON additions

In `writeLinks()` (status_json.go:133-149), add after the existing flags:

```go
    // After the existing flag booleans:
    if l.Flags&predict.LinkAnomaly != 0 {
        w.flag("anomaly", true)
    }
    if l.Flags&predict.LinkDegrading != 0 {
        w.flag("degrading", true)
    }
```

No `encoding/json` import -- the daemon is already free of it (status_json.go:21-22).

### 5.7 Controller-side: lift into coord.Engine

In `planFor()` (status_json.go:174-206), detect the anomaly flags:

```go
    // Inside the links loop that finds hasBHLink/bestDBm:
    backhaulDegrading := false
    for j := 0; j < nd.NumLinks; j++ {
        l := nd.Links[j]
        if l.Flags&wmproto.LinkBackhaul != 0 {
            hasBHLink = true
            if bestDBm == 0 || l.RSSI > bestDBm {
                bestDBm = l.RSSI
            }
            if l.Flags&predict.LinkDegrading != 0 {
                backhaulDegrading = true
            }
        }
    }

    // Add to NodeState:
    // BackhaulDegrading: backhaulDegrading
```

In `coord.Engine.Tick()`, a new heal kind `HealPreemptiveReroute` between
`HealReformBackhaul` and `HealRelocate` could trigger a proactive reroute before
the link actually drops. **Phase 1: flag and log only.** Phase 2: act on it.

---

## 6. Phased rollout

### Phase 1: Rules only (implement now)

**Scope:**
- `predict` package: `LinkHistory`, `EvaluateRules`, anomaly constants.
- Integration into `measuredNeighbors.Links()`.
- `LinkAnomaly`/`LinkDegrading` flag bits in `wmproto/report.go`.
- Status JSON additions.
- Training data collection (binary ring + `/tmp` flush).
- Logging: anomaly events to stderr with peer MAC, rules fired, RSSI.

**Exit criteria:**
- Cross-compiled binary runs on T2 with no RSS increase >50 KiB.
- Anomaly flags appear in status JSON when backhaul is degraded (test: attenuate
  the link or move the AP during operation).
- Training data files appear in `/tmp` after a backhaul drop event.
- No false positives during 24 h of stable operation.

**Risk budget:** zero controller-side changes. Anomaly flags are purely additive
in the wire format. An old controller ignores them. A new controller can read
them from the status JSON.

### Phase 2: Rules + NN inference

**Prerequisites:**
- Collected >= 100 labeled failure events from >= 10 deployments.
- Trained and validated model offline (Python, standard ML stack).
- Exported weights to flat binary file.

**Scope:**
- `predict.Forward()` and `predict.LoadWeights()`.
- Weight file shipped as `/etc/wmeshd/weights.bin` (1,812 bytes).
- Inference called after rules, results combined: NN `Class>=1` with P>0.7
  sets `LinkDegrading`; `Class==2` with P>0.8 sets `LinkAnomaly`.
- Rules remain as a floor: if rules fire but NN says healthy, the rules win.
  The NN can only escalate, not suppress.

**Exit criteria:**
- Precision >= 0.9 on held-out test set (minimize false positives on production).
- Recall >= 0.7 for Class 2 (catching 70% of imminent failures is acceptable).
- On-device benchmark: `go test -bench` confirms <10 us per inference on T2.
- 7-day canary deployment with no false-positive-triggered heals.

### Phase 3: Central retraining pipeline

**Prerequisites:**
- Phase 2 running in production for >= 30 days.
- Management agent collecting training data from >= 20 deployments.

**Scope:**
- Offline retraining pipeline (Python script, runs on a server, not on the AP).
- New weight files pushed to devices via management agent firmware update.
- Weight file versioning: the version field in the existing weight file format;
  the loader rejects mismatched versions. CRC32 catches corruption.
- A/B comparison: new weights run shadow inference for 7 days before replacing
  the production weights.

**Explicitly NOT in scope:**
- On-device training. The risks (gradient explosion corrupting the daemon's
  memory, a bad update on a production AP with no rollback) outweigh the
  marginal gain.
- Per-node personalization. The feature space is small enough that a single
  model generalizes across deployments. Weights are small (1,812 bytes);
  shipping a new file is cheap.

---

## 7. Risk analysis

| Risk | Severity | Mitigation |
|------|----------|------------|
| False positive triggers premature reroute | **High** | Phase 1: flag only, no action. Phase 2: require P>0.8 for `LinkAnomaly`. Hysteresis (2 consecutive ticks). Rules can only escalate, not suppress. |
| `SurveyInUse` not delivered on QCA 5.4 kernel | Medium | Features 15-16 masked with neutral 0.5. Verify on-device as first action. Model trained with survey-masked examples. |
| Station counter reset on reassociation misread as zero traffic | Medium | `deltau32` returns 0 on reset. The reset itself is a signal (link bounced), handled by the ring. |
| Positive RSSI quirk from QCA firmware | Medium | `HaveSignal=false` after `convert()` masks the feature. Documented in nlwifi.go:71-79. |
| Weight file corruption on flash | Low | Loader validates file size. CRC32 appended to weight file (4 extra bytes). On failure, fall back to rules only. |
| NN inference causes thermal throttle on IPQ5332 | **Very low** | 20 us every 2 s = 0.001% CPU. Invisible to the thermal governor. |
| Training data fills `/tmp` tmpfs | Low | Capped at 1 MiB/day. `/tmp` on QSDK is typically 50-100 MB tmpfs. Management agent clears files after pull. |
| Overlay flash wear from logging | Low | **Never write to overlay.** All training data to `/tmp` (tmpfs). Log anomaly events to stderr only (journald or serial, not flash). |
| Model staleness as firmware/driver evolves | Medium | Phase 3 retraining pipeline. Version field in weight file forces explicit upgrade. Shadow inference before promotion. |
| New flag bits break old controller | **None** | `ParseReport` (report.go:209-265) does not validate `LinkRecord.Flags` bits 4-7. Old controllers pass them through to the Node view. `writeState` (roles.go:1128) emits flags as hex; `writeLinks` emits named booleans and new ones are additive. |

---

## 8. Open items (verify on-device before Phase 1 code)

1. **`SurveyInUse` delivery on QCA 5.4 kernel.** Check `cmd/nlprobe` for a
   survey subcommand; add one if absent. Then run on-device:
   ```
   nlprobe survey <ifindex>
   ```
   If it returns noise/busy, enable features 15-16. If not, they remain masked.

2. **Station counter availability.** Verify which `Have*` bits are set for a
   backhaul STA on the QCA driver. If `HaveTxRetries=false`, the retry/fail
   rules become inert (masked); the model still trains on the remaining features.

3. **On-device MLP benchmark.** Cross-compile `predict_test.go` with
   `BenchmarkForward` and run on T2:
   ```
   GOOS=linux GOARCH=arm64 go test -c -o predict.test ./internal/predict
   scp predict.test root@10.255.255.38:/tmp/
   ssh root@10.255.255.38 /tmp/predict.test -test.bench=BenchmarkForward
   ```

4. **`/tmp` tmpfs size on target firmware.** Verify with `df -h /tmp`.

5. **Backhaul failure reproducibility.** Need a way to reliably cause a failure
   for labeled data collection. Options:
   - Attenuate the link with a variable attenuator.
   - Move the AP beyond range.
   - `iw dev <bhif> disconnect` (may not work on QCA).
   - Kill `wpa_supplicant` on the STA side.
