# Predictive link-failure detection

Design of the `predict` subsystem for `wmeshd`: a rule-based anomaly detector
and a small neural network that classify a backhaul link as healthy, degrading
or failing from the station statistics the agent already collects. The design
targets production QSDK 12+ routers down to the IPQ5332 (quad-core Cortex-A53
at 1.5 GHz, 512 MB RAM); the T2's IPQ9574 bounds it from above.

---

## 1. Design decisions

| Question | Decision | Reason |
|---|---|---|
| Per link or per node | **Per backhaul link** | The QCA driver returns station data only for a known MAC, and backhaul peers are the links whose MACs the agent holds. A node carries one to four backhaul links. |
| Cadence | **Every agent tick (2 s)** | One to four inferences at about 5 µs each is 0.001% of a core; the netlink round-trips that already run each tick dominate. |
| Arithmetic | **float32** | 451 parameters occupy 1.8 KiB. Go emits fused multiply-add on arm64; no NEON or quantisation is needed at this size. |
| Where it runs | **Agent side, inline in the tick** | The controller sees only RSSI, age, confidence and flags per link; the full station record (retries, bitrates, bytes, durations) exists only on the agent. The daemon loop is single-threaded and the cost is microseconds. |
| Training | **Central collection, offline training, weights shipped as a flat binary file** | Keeps gradient updates off production access points and allows one validated model across deployments. |
| Output | **`LinkRecord.Flags` bits 4–7, additive status JSON booleans** | Report parsing does not validate those flag bits, so an older controller passes them through unchanged with no wire-version change. |

---

## 2. Budgets

### Inference

Network shape: 17 → 16 → 8 → 3 (healthy, degrading, failing).

| Layer | Operations |
|---|---|
| Input → hidden 1 (17×16) | 272 FMA + 16 bias + 16 ReLU |
| Hidden 1 → hidden 2 (16×8) | 128 FMA + 8 bias + 8 ReLU |
| Hidden 2 → output (8×3) | 24 FMA + 3 bias + 3 softmax |
| **Total** | **478 floating-point operations, 451 parameters** |

On an in-order Cortex-A53 the single-accumulator dot product is bound by the
4-cycle FMA latency: 478 × 4 cycles at 1.5 GHz is 1.3 µs, and about 5 µs with
bounds checks, call overhead and cache misses. Four links cost 20 µs every
2 s. The three `math.Exp` calls in the softmax add about 300 ns.

### Memory

| Component | Bytes |
|---|---|
| Weights (451 × float32 + version + CRC) | 1,812 |
| Feature ring (4 links × 32 samples × 17 float32) | 8,704 |
| Delta and EWM scratch per link | 288 |
| Anomaly state per link | 128 |
| **Total** | **≈ 11 KiB** (0.1% of the daemon's 8–12 MB RSS) |

### Syscalls

The measured-link pipeline already issues one `GET_STATION` per backhaul peer
each tick; the feature collector consumes that record and adds no station
syscall. Survey features add one `GET_SURVEY` per backhaul radio and are
masked when the driver does not deliver survey data.

---

## 3. Features

All inputs are normalised to [0, 1] or [−1, 1]. A feature whose presence guard
fails is set to the neutral midpoint 0.5 and its bit is cleared in the
per-sample mask.

| # | Feature | Source | Transform | Guard |
|---|---|---|---|---|
| 1 | rssi | `Station.SignalDBm` | (x + 30) / 70 | signal present |
| 2 | rssi_delta | RSSI[t] − RSSI[t−1] | / 30, clamp [−1, 1] | 2+ samples |
| 3 | rssi_ewm | EWM(RSSI, α = 0.3) | (x + 30) / 70 | 4+ samples |
| 4 | rssi_variance | Var(RSSI, window 8) | / 0.01 | 8+ samples |
| 5 | tx_retry_ratio | ΔTxRetries / ΔTxPackets | raw | retries present, ΔTxPackets > 10 |
| 6 | tx_fail_ratio | ΔTxFailed / ΔTxPackets | raw | failures present, ΔTxPackets > 10 |
| 7 | tx_bitrate | `Station.TXBitrate100Kbps` | / 24010 (EHT maximum) | TX rate present |
| 8 | rx_bitrate | `Station.RXBitrate100Kbps` | / 24010 | RX rate present |
| 9 | bitrate_delta | TxBitrate[t] − TxBitrate[t−1] | / 24010, clamp [−1, 1] | 2+ samples |
| 10 | inactive_ms | `Station.InactiveMs` | / 10000 | always |
| 11 | tx_bytes_rate | ΔTxBytes / Δt | / 1e9 | bytes present, 2+ samples |
| 12 | rx_bytes_rate | ΔRxBytes / Δt | / 1e9 | bytes present, 2+ samples |
| 13 | tx_duration_frac | ΔTxDurationUS / Δt | raw | duration present, 2+ samples |
| 14 | rx_duration_frac | ΔRxDurationUS / Δt | raw | duration present, 2+ samples |
| 15 | noise_dbm | `Survey.NoiseDBm` | (x + 60) / 50 | survey present |
| 16 | channel_busy_frac | ΔBusyMs / ΔActiveMs | raw | survey present, ΔActiveMs > 0 |
| 17 | link_age_norm | time since first seen | / 300 s | always |

**Counters.** Station counters are cumulative and reset on reassociation. A
32-bit counter that moves backwards by more than 2³¹ is treated as a wrap and
the delta is computed modulo 2³²; any other backward step is a reset and
yields a zero delta. The reset itself is a strong signal and feeds the silence
rule directly.

**Signal sign.** The QCA firmware reports RSSI as a positive magnitude on some
builds. The station reader normalises it (`WMESH_QCA_RSSI_MAGNITUDE=1`) or
masks the signal field; the collector reads the normalised value and respects
the mask.

---

## 4. Rule-based detector

Six rules run on every sample. Thresholds are anchored to the daemon's
existing constants (weak backhaul −75 dBm, backhaul grace 8 s, stale TTL
30 s).

| Rule | Condition |
|---|---|
| rssi_drop | RSSI fell more than 12 dB (16× power) between consecutive samples |
| retry_spike | retry ratio above 40% with at least 10 packets in the window |
| fail_spike | failure ratio above 10% |
| mcs_collapse | TX bitrate below 25% of its maximum over the last 8 samples |
| silence | `InactiveMs` above 4 s on a station whose power save is disabled |
| weak_rssi | RSSI at or below −75 dBm |

**Hysteresis.** `LinkAnomaly` (flag bit 4) is set when two or more rules fire
on one sample, or when exactly one rule fires on two consecutive samples.
`LinkDegrading` (bit 5) is set when an anomaly coincides with weak RSSI, MCS
collapse, or retry and failure spikes together. Bits 6–7 are reserved. Client
roaming cannot trigger the detector because it evaluates only links carrying
the backhaul flag.

---

## 5. Neural network

### Forward pass

Two ReLU hidden layers and a numerically stable softmax over fixed-size
arrays; no allocation.

```go
const (InputSize = 17; Hidden1Size = 16; Hidden2Size = 8; OutputSize = 3)

type Weights struct {
    W1 [Hidden1Size][InputSize]float32;  B1 [Hidden1Size]float32
    W2 [Hidden2Size][Hidden1Size]float32; B2 [Hidden2Size]float32
    W3 [OutputSize][Hidden2Size]float32;  B3 [OutputSize]float32
}

type Prediction struct {
    Probs [OutputSize]float32 // softmax
    Class int                 // argmax
}

func Forward(w *Weights, features *[InputSize]float32) Prediction
```

### Combination with the rules

The rules are the floor and the network can only escalate: a class ≥ 1
prediction with probability above 0.7 sets `LinkDegrading`, and a class 2
prediction above 0.8 sets `LinkAnomaly`. Rule output is never suppressed by
the network.

### Weight file

`/etc/wmeshd/weights.bin`, 1,812 bytes, little-endian:

```
version   u32         4 bytes   (1)
W1        17×16 f32   1088 bytes
B1        16 f32      64 bytes
W2        16×8 f32    512 bytes
B2        8 f32       32 bytes
W3        8×3 f32     96 bytes
B3        3 f32       12 bytes
crc32     u32         4 bytes   (IEEE CRC-32 of all preceding bytes)
```

`LoadWeights` rejects a file of the wrong size, an unknown version or a CRC
mismatch, and the daemon runs rules-only without weights.

---

## 6. Labels and training data

### Labels

| Label | Meaning | Assignment |
|---|---|---|
| 0 healthy | normal operation | samples not in a failure window |
| 1 degrading | failure within 10–30 s | samples in [T−30 s, T−10 s] before a failure at T |
| 2 failing | failure within 10 s | samples in [T−10 s, T] |

A failure is the agent's backhaul manager observing the link down: the
association no longer matches the configured backhaul, or the backhaul
generation counter advances on a down transition. The reactive path notices a
down link within the 2 s backhaul check and re-forms it after scan and SAE in
5–20 s, so a prediction is useful when it fires at least 10 s before the
reactive path would act.

### Collection

- A RAM ring holds 32 samples per link (2,176 bytes); four links use 8.7 KiB.
- On a failure the preceding 60 s of samples are labelled by age and appended
  to `/tmp/wmeshd-train.bin` (tmpfs; the overlay is never written).
- In normal operation one sample in thirty (one per minute per link) is
  appended unlabelled as a negative example, capped at 1 MiB per day.
- A management agent collects the files; the status JSON reports the count of
  pending samples.

### Record format

92 bytes per record, little-endian:

```
offset  size  field
0       6     peer MAC
6       2     padding
8       8     timestamp (Unix nanoseconds)
16      1     label (0 healthy, 1 degrading, 2 failing, 0xff unlabelled)
17      3     padding
20      4     feature mask (one bit per feature)
24      68    17 × float32 features
```

Four links produce about 530 KiB of negative examples per day and 11 KiB per
failure event.

---

## 7. Integration points

- **Collector.** `measuredNeighbors.Links()` already fetches the full station
  record for each backhaul peer. The collector takes that record, appends a
  sample to the per-link ring, backfills the EWM and variance features, and
  evaluates the rules (and the network when weights are loaded). Resulting
  flags are OR-ed into the `LinkRecord` before it goes on the wire.
- **Flush.** The agent tick already tracks backhaul generation changes; a
  change to the down state triggers the labelled flush, and every thirtieth
  tick triggers the unlabelled sample.
- **Status JSON.** `writeLinks()` adds `anomaly` and `degrading` booleans
  after the existing link flags.
- **Controller.** `planFor()` records `BackhaulDegrading` on the node state
  from the link flags; the coordination engine exposes it alongside the
  existing heal kinds so a reroute can be scheduled before the link drops.
- **Scope.** Prediction runs on the leaf's uplink to its parent, the link
  that carries the leaf's traffic. The parent does not measure its children on
  this driver.

---

## 8. Rollout

| Stage | Content | Exit criteria |
|---|---|---|
| Rules | collector, rule detector, flag bits, status JSON, training-data collection | RSS growth under 50 KiB on the T2; flags appear when the link is attenuated; training files appear after a drop; zero false positives over 24 h of stable operation |
| Rules + network | `Forward`, `LoadWeights`, weights file, combination policy | ≥ 100 labelled failures from ≥ 10 deployments; precision ≥ 0.9 and class-2 recall ≥ 0.7 on held-out data; < 10 µs per inference on the T2; 7-day canary without a false-positive heal |
| Retraining pipeline | offline retraining, versioned weight files, 7-day shadow inference before promotion | ≥ 30 days of production data from ≥ 20 deployments |

On-device training and per-node personalisation are excluded by design: a
single model generalises across the small feature space, the weights are
1.8 KiB to ship, and gradient updates never run on a production access point.

---

## 9. Risk controls

| Risk | Control |
|---|---|
| False positive triggers a premature reroute | Flags only until the network is validated; probability thresholds of 0.7/0.8; two-sample hysteresis; rules can only escalate |
| Survey data not delivered by the driver | Features 15–16 masked to 0.5; the model is trained with survey-masked examples |
| Counter reset read as zero traffic | Reset yields a zero delta and feeds the silence rule |
| Positive RSSI from the QCA firmware | Normalised or masked by the station reader before the collector sees it |
| Corrupt weight file | Size, version and CRC-32 checks; fall back to rules |
| Training data fills `/tmp` | 1 MiB per day cap; the management agent clears files after collection |
| Flash wear | All training data and logs go to tmpfs or stderr, never to the overlay |
| Model staleness | Versioned weight files and shadow inference before promotion |
| Older controllers | Flag bits 4–7 pass through report parsing unvalidated and the status JSON fields are additive |
