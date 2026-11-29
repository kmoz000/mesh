# T2 TDMA counters during bidirectional iperf3, 2026-11-29 UTC

The root T2 ran the read-only `cmd/qsdk-tdma-sample` binary (SHA-256 `d5fba96d9ec9bf13398d40e94d0dba49c005d77960c998e4fac27e68f209de94`) for 90 windows of 500 ms from 02:19:28 to 02:20:13 UTC. A 20 s eight-stream bidirectional iperf3 run began at 02:19:33 UTC; 40 sampler windows overlapped the load. Configuration remained TDMA enabled, group 0, limit 5000 Mbps, slot 10 ms, 10 slots, one stable station. No scheduler setting changed.

Aligned windows showed 3,080,665,289 RX driver queue bytes, 461,053,852 TX driver queue bytes, and **zero TX/RX queue drops** (drop counters valid in all 40 windows). Allocated-slot/quota counters were valid in only 1 of the 40 load windows because the slot counter stopped advancing; quota use and scheduler benefit cannot be inferred. The iperf3 receiver measured relay-to-root **1,238.893 Mbps** and root-to-relay **156.615 Mbps**, with one TCP retransmit. This read-only sample corroborates direction asymmetry under bidirectional load but does not isolate its cause.

Raw files are preserved in the isolated worktree: `build/tdma-bidir-full-20261129.jsonl` (SHA-256 `135cdb11fc03a311d76f3bfbbc478403a90a11b7c699ebfdef4409c61ec5fa92`) and `build/tdma-bidir-full-iperf-20261129.json` (SHA-256 `029e50456c28fde16a8e56b1d18a61b0b4e42b745130b001f86f58bc43332000`).
