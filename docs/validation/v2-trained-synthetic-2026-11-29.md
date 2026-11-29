# V2 training and integer holdout results

A 27→16→8→3 network trained on 216,000 synthetic observations warned before **53 of 223 fading outage onsets (23.8%)** and **0 of 100 abrupt onsets** in a separately seeded simulation. It raised 35 false alerts during 123,364 seconds of healthy simulated exposure, or 24.51 per router-day. Median warning time among the 53 hits was four seconds. The earlier game aimed for at least 50% fading recall and at most five false alerts per simulated router-day. This model stays offline.

The generator reused the six scenarios in the existing RF game. Each 120-tick episode varied hardware capabilities and link conditions. The Go tool translated raw rates, signal and traffic into the runtime observation type, accumulating packet, byte and airtime counters with a symmetric 1,200-byte payload assumption. Firmware counter masks varied between episodes. The production feature extractor built causal eight-sample windows with two seconds per sample.

The trainer used 184,098 eligible rows across 1,800 episodes. It excluded ongoing outages, incomplete windows and the final five ticks in each episode. Class 2 denotes a simulated outage in the next two to ten seconds. Class 1 denotes current simulated failure fraction of at least 10% outside that warning window. A seeded minibatch gradient descent fit all three layers for 20 epochs with inverse-square-root frequency weights. The export rounds 611 parameters to Q8.8 and packages them with the production schema hash.

After the fit, 600 fresh-seed episodes supplied 67,800 complete windows to the Go integer scorer. Two consecutive class 2 predictions raised an alert with a 30-second cooldown. The alarm policy observes only the predicted class and its cooldown. Outcome scoring counted 109 alarms during active outages as late. Scoring matched each early alert to at most one ensuing outage onset. Separate loss runs within an episode count as separate onsets. The interference, congestion, stable and idle simulations produced zero qualifying onsets in this holdout. The evaluation uses the same simulator family as training. Episode-number masks correlate with the fixed scenario ordering. Survey was missing in 40 of 100 stable and congestion episodes and 30 of 100 in each other scenario. RX rate was missing in seven or eight episodes per scenario, and TX failures in 50 per scenario. Reporting-profile generalization across hardware remains unverified.

The frozen bundle scored the existing quiet T2 relay interval. All 36,000 traffic probes returned. Among 1,793 eligible predictions over 3,584 seconds, 1,219 were class 0, 574 were class 1 and zero were class 2. This produced zero class 2 alerts. The 574 degradation proposals occurred against a quiet traffic label. A blinded device/time holdout with natural incidents is still needed for field recall and calibration. The bundle has no installation path in this change.

## Reproduction

Run from the repository root with Go and Python with NumPy 2.5.5.

```sh
mkdir -p build/v2-trained
go build -o build/v2-trained/training ./tools/predict-v2-training
OPENBLAS_NUM_THREADS=1 VECLIB_MAXIMUM_THREADS=1 python3 tools/predict-v2-training/train.py \
  --exe build/v2-trained/training --work build/v2-trained --out build/v2-trained/result
go run ./tools/predict-v2-replay -model build/v2-trained/result/synthetic.bundle \
  -input build/field-captures/2026-11-29/relay.jsonl -output build/v2-trained/field.jsonl > build/v2-trained/field-report.json
python3 tools/field-ai-capture/audit.py build/field-captures/2026-11-29/relay.jsonl \
  --probe build/field-captures/2026-11-29/relay-probe.json --labels-output build/v2-trained/labels.jsonl
python3 tools/predict-v2-training/quiet.py build/v2-trained/labels.jsonl build/v2-trained/field.jsonl build/v2-trained/field-report.json
```

The [holdout report](evidence/v2-trained/report.json) records seeds and per-scenario counts. The [field report](evidence/v2-trained/quiet.json) records the score and label hashes. The [frozen bundle](evidence/v2-trained/synthetic.bundle) has SHA-256 `7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4`.

## Live scoring at both ends of the T2 backhaul

The frozen bundle ran directly against local nl80211 station measurements on
both T2s. Each sampler ran from a private tmpfs directory, observed 25 samples
at two-second cadence, and emitted 18 complete windows after warmup. Each
router independently sent 600 source-bound ICMP requests at 100 ms cadence.
All 1,200 returned. On root, the source belonged to br-lan and the relay MAC
mapped to wmbh0 in the bridge forwarding table before and after capture. On
relay the source and route both resolved to wmbhsta0. Both devices completed
their 60-second traffic measurements without a timing violation.

| Local radio | Healthy proposals | Degrading proposals | Failing proposals |
| --- | ---: | ---: | ---: |
| Root AP wmbh0 | 18 | 0 | 0 |
| Relay STA wmbhsta0 | 4 | 14 | 0 |

The two radios observe different directional counters on the same association.
The relay proposed degradation on 14 windows while the independent probes
continued to return. This interval contains zero observed outages, so it
cannot estimate incident recall. No weights or radio settings changed.

The first sampling attempt collected live features but failed to bind the
traffic evidence. QSDK emitted the selected source as `from`, and the root
source address belonged to the bridge. The repeat used verified source and
interface lookups on both routers. The [paired report](evidence/v2-trained/live-pair.json)
includes boot, binary, bundle, schema and raw trace digests and forwarding
readbacks. Each direction can be independently checked with
`tools/predict-v2-training/live_quiet.py` on the original capture files.

## Correcting the deterministic silence rule

A second paired live run recorded the same local rules that supply the
model's deterministic teacher. On the root AP the silence bit classified all
18 complete windows as failing. The root received all 600 bound traffic
probes. On the relay the rule classified all 18 windows as healthy.

A corrected sampler compared each peer's receive byte counter across fresh
observations. When a present counter of the same width increases within
four seconds, a larger reported inactivity time contradicts measured receive
traffic. In that case only the silence bit is suppressed. A missing counter,
changed width, decrease, long interval or flat counter preserves the original
rule. Other RF rules still apply.

On the repeat run the root reported exactly 300,000 ms of inactivity while
its peer RX bytes increased in all 24 sample intervals. The corrected rule
classified all 18 eligible windows as healthy. Both routers again received
600/600 requests. On relay, deterministic rules reported healthy on all 18
windows, while the frozen network proposed degradation on 14. The results
support correcting the rule and collecting more labelled model data.
Neither run contains a traffic outage. The two production services kept their
original binaries throughout. The [teacher comparison](evidence/v2-trained/teacher-pair.json)
records all class combinations, binary and trace digests, and source paths.
