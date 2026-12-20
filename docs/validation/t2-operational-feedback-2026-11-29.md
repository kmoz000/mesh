# Deterministic feedback on the relay

**The deployed daemon scores frozen weights.** Its optional evidence stream emits measured local rule verdicts. A measured verdict alone cannot label a future outage. The current daemon has no complete local action journal or training call, so it cannot attest that a field example was independent of a network intervention.

The new `cameshd predict-feedback` command checks an RF sampling session against a separate strict, source-bound traffic run. It replays the frozen integer model, verifies every scored row against its recorded logits and class, checks exact route and radio interfaces, kernel boot, peer, capture sequence, ifindex, cadence and time uncertainty. It counts deterministic and model classes separately for zero-loss windows and windows preceding the first recovered three-miss outage. Outage cause, incident independence and whether a field update should be accepted still require separate evidence. A degradation verdict can reflect real RF conditions while traffic continues.

## Archived relay results

The Linux/ARM64 binary ran offline in a network-disabled, read-only container against three observed T2 relay sessions. Each strict traffic run returned all 600 requests. The two sessions with a deterministic teacher produced **34 future-covered zero-loss observations**. The teacher classified all 34 as healthy. The model classified 18 as healthy and 16 as degrading.

| Session | Ready rows with teacher | Eligible zero-loss rows | Model healthy / degrading / failing |
| --- | ---: | ---: | --- |
| 21:20:13 UTC | 0 | 0 | — |
| 21:24:47 UTC | 18 | 17 | 14 / 3 / 0 |
| 21:27:35 UTC | 18 | 17 | 4 / 13 / 0 |

Each session sampled the same relay, peer and site. The first capture had 18 complete model windows but no teacher records. Each later capture's final ready window lacked sufficient future traffic. The root-side probes used a routed bridge interface and need separate radio forwarding evidence. This command requires the same radio and probe interface, so these numbers cover the relay only. [Digests and command outputs](evidence/v2-operational-feedback/relay.jsonl) · [Earlier two-ended field audit](t2-frozen-field-gate-2026-11-29.md)

To reproduce one relay session, supply its original matched filenames and the frozen model.

```sh
cameshd predict-feedback \
  -model synthetic.bundle -rf 39-paired-rf.jsonl -probe 39-paired-probe.json \
  -peer 02:03:7f:12:dd:df -interface wmbhsta0 \
  -source 10.98.98.2 -target 10.98.98.1
```

## Shadow update acceptance

The earlier adapter screened its frozen holdout by pooling healthy and outage loss and comparing only those two logits. A candidate could move the degradation logit above a correct healthy prediction and pass. It could also trade lost healthy decisions for better outage decisions.

The updated comparison uses all three logits and checks both holdout classes independently. A proposed head must preserve each class's correct classification count, false outage count and hinge loss. The strict probe verifier now checks the 100 ms producer profile, per-packet reply deadlines and uncertainty from both the RF and probe clocks. The action journal must explicitly contain an empty event list. Regression tests exercise each of these rejection paths. The original synthetic shadow simulation still accepts three bounded updates with 4/4 correct on its clean holdout. No archived field row was used to update a weight. [Synthetic shadow-adapter results](evidence/ai-online-shadow-sim/report.json)
