# Parent candidate retry hold-down: disposable OpenWrt comparison

The same `tools/vlab/parent-switch.sh parent-rollback` fixture ran twice in the
OpenWrt hwsim guest on port 2222. The leaf began on the relay AP
`42:00:00:00:03:00`; the candidate root AP was `42:00:00:00:00:00`. Before the
trial, the leaf reached the root through the relay. An exact NFT rule dropped
leaf echo requests only after arrival by the candidate ingress. The rule
remained active throughout each 115 second observation. Both agents retained
the original relay association after each candidate rollback.

The stock executable SHA-256 was
`b9cc897cf275bb82975ef2a34cc9aecfd0fed1166be1934c1842f19837e63539`
(source at `a21054e6`); the patched executable SHA-256 was
`edd42d9cc06544dd5555c9d36c5de7b9edbfe06360c523a151d21ef2bb44b64d`.
The fixture source `tools/vlab/parent-switch.sh` and runner `vlab.py` have
the same SHA-256 at the stock source and in the checkout used to drive the
guest: `5ea2aa90…` and `93951ece…`, respectively. Each arm reset the lab,
uploaded its own binary, reconciled the first failed candidate trial, then
ran a separate source-bound `10.77.0.3`→`10.77.0.1` 50 ms ICMP probe for
115 seconds. The guest was taken down between arms and after the comparison.

| Measure | Stock | Patched |
| --- | ---: | ---: |
| Host observation after first rollback | 116.047 s | 116.032 s |
| Candidate `join` calls in leaf action journal | 11 | 3 |
| Reconciled failed candidate trials in root snapshot | 11 | 2; third queued at snapshot |
| Exact original relay still associated at end | Yes | Yes |
| Source-bound probes received / sent | 1561 / 1851 | 1773 / 1843 |
| Lost probes | 290 (15.667%) | 70 (3.798%) |
| Maximum inter-reply gap | 1.931 s | 2.688 s |
| Candidate NFT ingress drops | 221 | 75 |

Using the first `restore returned` event as zero, later leaf `join begin`
events occurred at these seconds:

| Arm | Relative start times of subsequent candidate attempts |
| --- | --- |
| Stock | 8.11, 18.21, 29.82, 39.94, 52.02, 64.09, 76.16, 87.78, 99.91, 110.01 |
| Patched | 39.89, 115.84 |

The patch reduced repeated moves into a persistently faulty candidate and
the aggregate probe loss by 75.8%. It did **not** improve the worst single
outage: the patched arm had one 2.688 second gap versus the stock maximum of
1.931 seconds. The third patched trial was queued near the end of the root
log snapshot; the leaf action journal contains its later `restore returned`
event. These are hwsim ICMP results, not physical RF or TCP goodput results.

The four compressed JSON receipts retain the first-trial proof, root trial
IDs/outcomes, exact leaf action journal events, full timestamped ICMP replies,
candidate NFT counter and final station readback. The runner is
[`tools/vlab/parent-holddown-compare.py`](../../tools/vlab/parent-holddown-compare.py).
