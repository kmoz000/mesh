# T2 source-bound 100 ms probe, healthy link

On 28 November 2026 at 19:39:49 UTC, the static Linux ARM64 probe ELF SHA-256 `a79fa6d11ef9a55312271395146cfe2d51bf7bbd1461e7448e9bfc5cb81b81fb` ran from the root T2's `10.98.98.1` address to the relay's `10.98.98.2` address for five seconds. The root boot ID was `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35`. The binary and JSON were staged only in `/tmp`, and both were removed after the JSON was copied to the host.

The [raw JSON](evidence/t2-probe-live/root-5s-2026-11-28.json) SHA-256 is `ee11e64f2d07d37d56a56c49133139358c255923767df3c2a58a5baefad2e3c0`. It records 50 scheduled and transmitted probes, 50 replies, zero missed scheduler slots, `timing_valid=true`, and 1.084 ms maximum send lateness. RTT ranged from 1.626 to 4.395 ms, with 1.812 ms median. The analyzer independently reported 50/50 and zero lost.

This validates source binding, raw ICMP I/O, scheduling, and JSON collection on the actual T2 for a healthy short run. It is not a fault trial, loaded traffic test, or external downstream-client measurement. No radio, route, UCI, service, or persistent router file was changed.
