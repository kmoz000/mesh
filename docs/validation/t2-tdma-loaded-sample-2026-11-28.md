# Live QSDK TDMA sample under backhaul load — 28 November 2026 UTC

The T2 root's `wifi2` QSDK driver already had TDMA enabled with a configured
5,000 Mbit/s limit and 10 ms slots. A read-only sampler captured 30 half-second
windows while eight source-bound TCP streams ran from relay `10.98.98.2` to
root `10.98.98.1` across the existing 160 MHz backhaul. The same iperf3 run
reported **1383 Mbit/s receiver goodput** and zero TCP retransmissions.

Twelve windows carried more than 500 Mbit/s of QSDK RX driver queue output.
Their mean was **1453 Mbit/s**, with a maximum of **1649 Mbit/s**. The sampled
station reported **zero QSDK queue drops** across all 30 windows. The sampler
could not calculate a valid quota-use percentage during the loaded windows;
no conclusion about unused scheduler quota follows from this trace. Driver
queue output is not application goodput.

This is a single diagnostic run, not a TDMA off/on comparison. It does not
identify the throughput bottleneck or demonstrate a TDMA benefit. No QSDK
setting was changed. The [raw JSONL trace](evidence/tdma-loaded-2026-11-28.jsonl)
has SHA-256 `edac7e4e785479f10340aff38cf93ed708ab4008da3fb8c44460baf36b9662d6`.
The controlled [A/B/A method](qsdk-tdma-efficiency-method.md) remains the
qualification path for any scheduler tuning.
