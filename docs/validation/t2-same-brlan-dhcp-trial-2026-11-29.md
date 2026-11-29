# T2 same-bridge DHCP and routed-client trial (29 November 2026)

## Scope and result

One guarded trial (`sb29c`) attached a disposable virtual Ethernet client to the relay's **actual `br-lan`**. The relay kept its `192.168.200.2` management address and 6 GHz `wmbhsta0` backhaul while it temporarily served a `192.168.201.0/24` client prefix. The virtual client obtained `192.168.201.10`, gateway and DHCP server ID `192.168.201.1`, and reached root `10.98.98.1` in both directions. The raw 100 ms probes each received 100 of 100 replies over approximately ten seconds. This is a short packet-path proof, **not a passed 60-second stability trial**.

The relay watchdog recorded `drift` and `watchdog_cleanup` at 17:59:03 UTC, approximately one second after the trace summary was written; it restored stock state by 17:59:11. The wrapper also began explicit cleanup after collecting traces. The deployed watcher checked whether cleanup had started *before* running `trial_ok`; a concurrent cleanup could make `trial_ok` fail and cause a false drift event. The saved event log did not record which predicate failed, so that race is plausible but unproven. Treat the sustained trial as **failed or indeterminate**. The checked-in guard now rechecks the `cleaning` marker after a failed `trial_ok`, but this change was made after `sb29c` and has not been tested live.

## Observations

| Gate | Observed result |
| --- | --- |
| Known virtual client DHCP | `192.168.201.10/24`, router and server ID `192.168.201.1`; packet capture shows one Offer and one ACK from `.201.1` with those options. |
| Second unknown client | MAC `02:11:22:33:44:56` sent two Discover packets; capture has no reply to it and no `.200` offer during the observation window. This bounds the claim to captured packets, rather than proving every possible DHCP client. |
| Advertised DNS | `192.168.200.2` answered a disposable-client lookup for `localhost` with `127.0.0.1`. |
| Client → root | `192.168.201.10` to `10.98.98.1`: 100/100, p50 2.122 ms, p95 3.203 ms, maximum 4.456 ms. |
| Root → client | `10.98.98.1` to `192.168.201.10`: 100/100, p50 2.323 ms, p95 3.417 ms, maximum 4.296 ms. |
| Rollback | At 18:01:51 UTC, both boot IDs and network, DHCP, and `wmeshd` hashes matched the snapshots; relay had only `.200.2` on `br-lan`, stock DHCP range `.200.127–.251`, one stock dnsmasq, associated 6 GHz backhaul, no namespace, trial rules, marker, or boot hooks. Root had no `.201/24` return route. |

Raw traces, packet capture and decoded packets, lease and DNS results, guard event files, deployed relay guard, and postcleanup readbacks are in [`evidence/t2-same-brlan-sb29c/`](evidence/t2-same-brlan-sb29c/). The deployed relay guard SHA-256 was `0f3903d7eee64a92fda3c5839505cffc903b5eec4da886ca0781b883025d2541`; the root guard SHA-256 was `a42ffdef15c3e17b93b100ba211caf77b8516bb1d846a72dff3c6d60d66a43a2`. The deployed relay script is retained exactly in the evidence directory, separate from the subsequently revised source script.

Two earlier IDs did not reach this trial: `sb29a` stopped after root guard arm because a later host SSH authentication failed, before the root route was installed; `sb29b` stopped before relay alias or DHCP mutation when a known disposable `.200.215` lease expired and changed the baseline lease-file hash. Both guards cleaned. The guard now accepts deletion or expiration of exact snapshotted leases while still rejecting new or changed leases.

This uses a veth on `br-lan`; it does not prove an over-the-air `ath3` client, four-address bridging, MLO single-link survival, roaming, throughput, or a production DHCP migration. The six Docker isolated shell fault tests exercise watcher and boot rollback behavior but do not emulate QSDK DHCP or radio behavior. No further live trial was run after the watchdog event.
