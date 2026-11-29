# Version the predictor features before widening Wi-Fi 7 rate inputs

## Why an in-place change is unsafe

The existing 902-byte network was trained against a 17-feature v1 schema.
Features 7 and 9 divide TX/RX PHY rates by 24,010 units of 100 kbit/s and
clamp to Q8.8 value 256. A 2.401 Gbit/s reading and every higher reading
therefore look identical to those features. Feature 8 also uses 24,010 as
its TX-rate-delta denominator. `cmd/wmeshd/link_health.go` currently narrows
the nl80211 `uint32` rate into a `uint16` observation, capping its input at
6.5535 Gbit/s. The tests in `schema_migration_test.go` pin v1's saturation
and 950-byte, version-1 bundle format.

Changing the denominator or field width under bundle version 1 would let old
weights load with new feature meanings. This can change classifications with
no file error, even though the bundle's payload SHA-256 still verifies. The
v1 header records only input count, weight count and weight digest; it does
not identify the formulas or units of the 17 features.

## Safe migration

1. Preserve `Extract` as `ExtractV1` and preserve the v1 bundle loader and
   902-byte weight payload. Keep current v1 inference behavior bit-for-bit
   for existing bundles. Make the schema explicit in the loaded model type;
   do not return an unversioned `*MLP` to the tracker.
2. Add an `ObservationV2` with `uint32` raw rates in **100 kbit/s units**.
   Define `ExtractV2` with a documented maximum scale covering the target
   radio's measured PHY range. Use `uint64` multiplication for Q8.8 rate
   normalization and signed `int64` for deltas before saturation. Reserve a
   missing-value mask if V2 no longer requires every v1 counter. Freeze all
   17 feature formulas, including the rate scale, before training.
3. Introduce a version-2 bundle carrying both a SHA-256 of the canonical
   feature-schema descriptor and a SHA-256 of its weights. Dispatch parsing
   and extraction by bundle version; reject unknown schema hashes, lengths,
   counts and versions. Do not guess a schema from the model filename.
4. Train **new** weights on labeled multi-device T2 histories using the v2
   extractor. Split by device and time before fitting. Test false alarms per
   router-day, outage recall, lead time and calibration against independent
   traffic outcomes. The missing-duration T2 capture (900/900 samples)
   cannot qualify the current model or a masked synthetic substitute.
5. Run v2 in shadow mode on the actual firmware. Keep deterministic link
   health and parent selection authoritative. Only after field calibration
   should a model raise a bounded risk hint; it must never override link
   authenticity, freshness, reachable alternate parent, loop prevention,
   hysteresis or cooldown.

## Required regression gates

- Golden v1 feature vectors, bundle bytes and logits remain identical across
  the migration and across supported architectures.
- V2 tests distinguish 2.4, 4.8 and 6.4 Gbit/s rates; missing and overflowing
  rates cannot become a healthy zero. Counter resets and station
  reassociation restart the feature window.
- V1 weights presented as V2, modified schema hash, truncated payload and
  unknown bundle version are rejected. A V2 bundle cannot enter V1 extraction.
- Replay of healthy T2 traces must meet a predeclared false-alarm bound before
  any on-device model action is enabled. Simulated labels alone do not pass.

No production feature formula or live model activation changes in this design.

## Implemented schema plumbing

`ExtractV1` preserves the original 17-input formulas; `Extract` remains its
compatibility alias. A V2 observation carries the raw `uint32` nl80211 rates
in 100 kbit/s units and explicit presence flags. V2 maps the full `uint32`
range using deterministic octave encoding (`log2(1+rate)` with integer
interpolation) and maps TX-rate change relative to the larger endpoint.
This retains distinct Q8.8 values at 2.4, 4.8, 6.4, 12 and 16 Gbit/s
without assuming a radio, channel width, stream count or MLO profile.
Its first 17 channels follow the v1 layout with widened rate
channels 7–9. Channels 17–26 identify whether TX/RX rate, TX/RX duration,
survey, TX packet/retry/fail and TX/RX byte counters are present. The five
counter presence channels require both endpoints of a delta to be present.
Missing
measurements use midpoint 128 in their value channels, while the matching
presence channel is zero. RX retry is always unavailable and uses midpoint
128. A generation
change, counter reset or byte-counter width change starts a new window.

Set `WMESH_PREDICT_V2_SHADOW=1` on the agent to emit one JSON trace per
accepted link sample, bounded by the existing one-second per-link gate and
maximum link count and a 10,000-row process lifetime cap. Each trace-version-3 line contains the schema hash, all
27 Q8.8 features, the ten-bit presence mask, radio, peer, timestamp and a
monotonic trace sequence. It explicitly says whether a V2 score exists.
Without a verified V2 bundle it says `no_v2_model`; before eight consecutive
samples it says `window_not_ready`. After a complete window, the line adds
the weight SHA-256, integer logits and an **uncalibrated** proposed class.
Missing rule counters still produce a shadow sample while the live rule path
returns no health flags and clears its V1 window. The trace needs no
model file to record features and never changes link flags. It can be paired
with independent traffic outcomes for field training and calibration.

The V2 bundle has an 80-byte header: the original magic, version 2, 27 input
count, 611 weight count, reserved zero, SHA-256 of the canonical descriptor
in `SchemaV2Descriptor`, and SHA-256 of the 1,222-byte payload. The parser
rejects any other layout or digest. The agent decodes and scores a V2 bundle
in shadow mode using fixed-point integer arithmetic after eight consecutive
samples. Its link flags still come from deterministic rules. A V1 bundle
continues through the original 902-byte, 950-byte-on-disk inference path.

This is shadow scoring only. No V2 weights are field-qualified; a synthetic
fixture tests wiring but is not a deployable model. V2 weights need labeled
field training and independent device/time validation before any action.
