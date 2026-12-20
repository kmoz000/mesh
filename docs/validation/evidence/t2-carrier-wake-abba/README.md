# Physical T2 wired carrier notification comparison

**Four original TCP connections survived. The event-aware candidate did not consistently shorten verified failover on these routers.** Each connection delivered 420 ordered records in each direction through peer FIN. The five passive observers saw no reset on any tested connection. Both directions resumed on Ethernet within 4.476 seconds of carrier return in every slot.

A ran the original ba6c2ca9 polling binary. B ran the clean 72d67905 binary that also subscribes to kernel link and service-route withdrawal notifications. All four slots used the same 250 ms periodic probe, guarded ownership and independent service checks, five-second return hold and three marked return probes. The tested agent was scoped to the private service. The fixed A/B/B/A order and SHA-256 digests were recorded before exposure. [Protocol](protocol.md) · [Per-slot results](comparison.json)

| Slot | Carrier fall → verified withdrawal | Withdrawal marker → verified Wi-Fi service | Carrier fall → verified Wi-Fi service | Longest receive gap, relay → root / root → relay | Wi-Fi data segments mirrored during sampled carrier zero, same directions |
|---|---:|---:|---:|---:|---:|
| W1 · A | 207–334 ms | 121 ms | 328–455 ms | 772 / 780 ms | 19 / 19 |
| W2 · B | 381–504 ms | 104 ms | 486–608 ms | 1,658 / 3,416 ms | 14 / 0 |
| W3 · B | 67–197 ms | 196 ms | 263–393 ms | 770 / 1,657 ms | 17 / 10 |
| W4 · A | 32–157 ms | 125 ms | 157–282 ms | 766 / 1,623 ms | 18 / 11 |

The falling-edge ranges use the last observed carrier one and first observed zero, with clock-anchor uncertainty. The withdrawal-to-service intervals use only the agent's local timestamps. The withdrawal marker follows preliminary carrier, address, route, interface identity and independent standby TCP checks. It does not timestamp the kernel's carrier transition or emission of an event. The conservative upper bounds for the first restored wired payload, relay → root / root → relay, were 4.108 / 4.208 s, 4.476 / 4.476 s, 4.101 / 4.201 s and 4.082 / 4.181 s, respectively.

W2 recorded a provisional primary TCP probe failure streak 469 ms before its verified-withdrawal marker. Its strict reverse Wi-Fi overlap criterion failed although the original socket completed successfully. In W3 the candidate's second-stage verification took 196 ms. Neither B log emitted a listener-start failure. This build did not log accepted hints, the originating rtnetlink message, or its ifindex. The passive captures bracket application traffic, not rtnetlink messages. Whether QSDK emitted a matching link or /32 notification, or which event woke the worker in either slot, cannot be inferred from these timestamps. Same-boot paired slots do not establish portable performance.

The independent authenticated Wi-Fi management session had 75/75, 74/74, 75/75 and 75/75 replies. The local PHY guard returned relay Ethernet each time. Both routers' final baseline receipts matched preflight byte for byte, including boot, daemon PID, physical interface identity, wireless/network configuration checksums, source-verified Wi-Fi service and wired management. The private route fixtures, three executable caches and exact temporary SSH exception were removed. [Ledger](ledger.json) · [Cache cleanup](cache-cleanup.json) · [SSH exception removal](lease-clean)

From the repository root, run `python3 docs/validation/evidence/t2-carrier-wake-abba/compare.py docs/validation/evidence/t2-carrier-wake-abba` to reproduce the comparison. The previous `measure.py`, `diagnose.py` and `verdict.py` results were also replayed for all four slots from the archived compressed files. Each trial directory retains the raw captures, application records, route/clock witnesses and restoration receipts. The later accepted-event logging build was tested separately in an OpenWrt guest and was never used in these physical slots.
