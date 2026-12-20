# Independent 5 GHz native-service cohort: relay receipt

The relay T2 kept its production 6 GHz backhaul and Ethernet management
throughout this new prospective 150-second 5 GHz capture. The stock 5 GHz
AP had no clients at 5580 MHz / 80 MHz. A 300-second locally guarded CSA
moved only that AP to 5745 MHz / 80 MHz; root brought up its private
WPA3-SAE/PMF2 AP at BSSID `0e:03:7f:12:41:41`. The relay associated a
standalone three-address `csta5` (ifindex 351,
`06:03:7f:12:46:46`) and routed `198.18.88.2/30` to root `.88.1`.

The relay bound an exact 1 KiB echo service to `.88.2:5206` and iperf3
to `.88.2:5202`, with INPUT rules scoped to `.88.1` on that private VIF.
The [during-state receipt](evidence/t2-native5-independent-cohort-relay-2026-11-30/during.txt)
verifies SAE completion, both listeners, the private route, scoped packet
counters, production backhaul, and wired carrier. Root independently
captured its 100 ms source-bound echo attempts and 2-second native AP-side
TX/RX byte intervals under a frozen phase schedule. Its 150-second
collector and all seven load steps finished with exit code 0. The relay's
[end counters](evidence/t2-native5-independent-cohort-relay-2026-11-30/end.txt)
were 7,384 echo-port packets / 1.859 MB and 82,026 load-port packets /
104 MB entering the scoped INPUT rules; those ingress counters are not
service labels or throughput. The end readback found the private station
disconnected after the collector finished, so connection continuity should
be judged from root's timestamped capture rather than inferred from this
postcapture snapshot.

The exact scoped [CSA guard](evidence/t2-native5-independent-cohort-relay-2026-11-30/csa-guard.sh),
[standalone station](evidence/t2-native5-independent-cohort-relay-2026-11-30/air-client.sh),
and [service guard](evidence/t2-native5-independent-cohort-relay-2026-11-30/service-guard.sh)
are preserved without credentials. Their respective SHA-256 values are
`7779e3b37635a3e1f29c470bbee2c2b248c66899706e7e926c81d6adb5b13132`,
`b988558386690ef24aa9ec199abba73d5be1df5ebbcf04d2d8099e6ebf1ae971`,
and `045f9aa8908485f42d7fa45d3f1f32d0f16269c95249055f6931a1e967f1c87f`.
The exact echo binary SHA-256 was
`e3653e7740297efc677619630c36a069e1bdab278cf5a553c65ecfda25deb44d`.

After capture, relay stopped the private services and station, and the
guarded CSA returned the stock 5580 MHz / 80 MHz channel. DFS CAC later
read `0`; the [final receipt](evidence/t2-native5-independent-cohort-relay-2026-11-30/restored.txt)
shows stock AP ENABLED with zero clients, no private VIF/address/rules/
listeners, unchanged wireless configuration SHA-256, 6 GHz source-bound
ping 2/2 and Ethernet carrier. The [CSA phase log](evidence/t2-native5-independent-cohort-relay-2026-11-30/csa-phases.txt)
preserves the transition/restore times. All trial key, listener and guard
stages, plus owned watchdogs, were removed. Prediction scores belong to
the separate, frozen root-side raw capture and scorer; this relay receipt
does not report a forecast result.
