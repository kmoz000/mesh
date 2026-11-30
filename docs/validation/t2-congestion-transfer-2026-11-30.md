# Learning a service-congestion forecast from measured outcomes

The first T2 congestion run recorded three independently measured episodes while the RF model and rule-trained student stayed healthy. For a separate service-congestion model, the same capture supplies development labels. It contains 12 positive windows, 40 negative windows and 35 censored windows. Censored examples do not enter the fit. [Source measurements](t2-backhaul6-ai-congestion-root-2026-11-30.md)

The new model keeps the two hidden layers of the synthetic V2 network. Its output head fits a class-balanced ridge regression to the final eight integer activations, with a unit ridge penalty on standardized features. The trainer checks the reconstructed base logits against every selected device prediction before fitting. The router runs its existing integer forward pass with the new 1,302-byte bundle. Class 1 is an advisory congestion warning. Class 0 is healthy. The regular link-health model retains its original weights and meanings.

The fitting run covered a single AP, peer and firmware profile. On its own development examples, the head warned before all three episodes and on four of 40 healthy windows. A baseline that simply warns on any measurable byte rate also anticipated all three episodes and warned on three healthy windows. The fixed schedule makes same-run scores especially easy to fit. The prospective challenge includes steady moderate traffic without escalation and unpaced traffic beginning directly from idle. [Frozen model and training digests](evidence/t2-congestion-transfer-2026-11-30/fit.json) · [Prospective challenge](evidence/t2-congestion-transfer-2026-11-30/holdout-plan.md)

Reproduce the model from the repository root with Go, Python and NumPy.

```sh
d=docs/validation/evidence/t2-backhaul6-ai-congestion-root-2026-11-30
python3 tools/predict-v2-training/fit_congestion.py \
  --rf "$d/raw/rf.jsonl" --service "$d/raw/service.jsonl" \
  --model docs/validation/evidence/v2-trained/synthetic.bundle \
  --service-interface br-lan --source 10.98.98.1 --destination 10.98.98.2:5206 \
  --output /tmp/cameshd-congestion.bundle
```
