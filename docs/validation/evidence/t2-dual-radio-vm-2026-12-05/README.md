# .51 dual-radio probe-loss actor: disposable VM result

Hosted [run 47516884120](https://github.com/kmoz000/mesh/actions/runs/47516884120)
completed successfully from isolated branch commit `59ad8d37` on 5 December
2026. A fresh .51 readback then found the actor's policy parser rejected
healthy IPv6 output. The corrected actor and fixture passed a second hosted
[run 47517881850](https://github.com/kmoz000/mesh/actions/runs/47517881850)
from commit `3fce3589`. The job used an official OpenWrt 24.10.4 armv8 image checked against
its published SHA-256 list, localhost-only QEMU SSH, real procd, and an
isolated real `iptables-nft` chain round-trip. The lifecycle faults used a
mock OUTPUT chain, so this is **not** a T2 firewall or radio test.

The uploaded artifact and copied [corrected raw fault results](vm-fault-results-corrected.txt)
show eight passed markers: real iptables round-trip; stop before start;
arm expiry rejecting injection; cleanup after only the first rule inserted;
watcher SIGKILL and procd respawn; late second insert child drain; hung
second delete quarantine/retry; and foreign policy-rule rejection. The
artifact contained no quarantine or retained-fixture alarm. The exact
[corrected actor/init/fixture hashes](source-sha256-corrected.txt) and
[OpenWrt image hashes](openwrt-sha256.txt) are preserved.

The first run's [raw results](vm-fault-results.txt) and
[source hashes](source-sha256.txt) remain for provenance; its actor hash
is superseded. The corrected fixture models the live three-line IPv4 and
two-line IPv6 `ip rule` output including trailing blanks, rejects extra
rules and failed reads, and passed its positive baseline.

**Live .51 remains NO-GO.** This fixture seeds ownership receipts and does
not exercise the full hardware preflight, installed legacy xtables,
Wantasticd routing, independent root → .51 eth5 rescue, packet capture,
or a fresh off-mesh overlay SSH during both peer-probe drops. A separate
review must decide whether and how to perform a bounded live trial.
