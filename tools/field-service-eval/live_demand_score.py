"""Compare live opt-in demand advisories and fixed baselines against independent service labels."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

from causal_demand import observations, raw


def summarize(oracle, forecasts):
    result = {}
    for name in ("causal_logistic", "tuned_load", "traffic_present", "earlier_head", "no_alarm"):
        hits = false = positives = negatives = 0
        episode_leads = {}
        eligible = set()
        for row in oracle["window_rows"]:
            seq = row["sequence"]
            if seq not in forecasts:
                continue
            warn = forecasts[seq][name]
            if row["outcome"] == "positive":
                positives += 1
                onset = row["onset_uptime_ms"]
                eligible.add(onset)
                if warn:
                    hits += 1
                    episode_leads[onset] = max(episode_leads.get(onset, 0), onset-row["uptime_ms"])
            elif row["outcome"] == "negative":
                negatives += 1
                false += int(warn)
        result[name] = dict(positive_warnings=hits, positive_windows=positives, false_warnings=false,
                            negative_windows=negatives, episodes_eligible=len(eligible),
                            episodes_warned=len(episode_leads), leads_ms=episode_leads)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for field in ("rf","service","model","earlier","oracle"):
        parser.add_argument("--"+field,type=Path,required=True)
    args = parser.parse_args()
    rf = raw(args.rf)
    service = raw(args.service)
    model = json.loads(raw(args.model))
    digest = hashlib.sha256(raw(args.model)).hexdigest()
    if digest != "3ded9079753455c7e222da1633049d53e1d1fd64964f2a4377adf9127251ad5c":
        raise ValueError("frozen model identity mismatch")
    oracle = json.loads(raw(args.oracle))
    if (oracle["outcome"]!="rolling_congestion" or oracle["rf_sha256"]!=hashlib.sha256(rf).hexdigest()
            or oracle["service_sha256"]!=hashlib.sha256(service).hexdigest()):
        raise ValueError("oracle and measurement disagree")
    rows = [json.loads(line) for line in rf.splitlines()]
    active = [r for r in rows if "rf" in r]
    iface,peer = active[0]["interface"],active[0]["rf"]["peer"]
    features = observations(args.rf,iface,peer,require_retry_counter=True)
    data = "".join(json.dumps({"features":r["rf"]["features_q8_8"]})+"\n" for r in active)
    proc = subprocess.run(["go","run","./tools/field-v2-score",str(args.earlier.resolve())],
                          text=True, input=data,check=True,capture_output=True,cwd=Path(__file__).resolve().parents[2])
    previous = [int(x) for x in proc.stdout.splitlines()]
    forecasts = {}
    maximum = 0.
    for r,old in zip(active,previous,strict=True):
        seq = r["rf"]["trace_sequence"]
        live = r.get("service_congestion_advisory")
        if (live is None) != (seq not in features):
            raise ValueError(f"availability mismatch at {seq}")
        if live is None:
            continue
        vector,demand = features[seq]
        score = model["intercept"]+sum(a*b for a,b in zip(vector,model["coefficients"]))
        if (live["profile"]!="unvalidated_shadow" or live["model_sha256"]!=digest or
                live["warning_threshold"]!=model["threshold"] or live["warning"]!=(score>=model["threshold"]) or
                abs(live["decision_score"]-score)>1e-12):
            raise ValueError(f"live parity/profile mismatch at {seq}")
        maximum = max(maximum,abs(live["decision_score"]-score))
        forecasts[seq]=dict(causal_logistic=live["warning"],tuned_load=demand>=model["load_threshold"],
                            traffic_present=demand>0,earlier_head=old>0,no_alarm=False)
    print(json.dumps(dict(rf_rows=len(rows), forecasts=len(forecasts), max_logit_error=maximum,
                          success_echoes=sum(json.loads(line)["echo_ok"] for line in service.splitlines()),
                          service_attempts=oracle["service_attempts"], windows=oracle["windows"],
                          rolling_onsets=oracle["service_onset_uptime_ms"], outages=oracle["service_outage_onset_uptime_ms"],
                          baselines=summarize(oracle,forecasts)),indent=2))


if __name__=="__main__":
    main()
