"""Fit or score a fixed small logistic service forecaster from aligned device RF."""
import argparse
import collections
import gzip
import hashlib
import json
import math
from pathlib import Path


def raw(path):
    data = Path(path).read_bytes()
    return gzip.decompress(data) if str(path).endswith(".gz") else data


def observations(path, interface="wmbh0", peer="00:03:7f:12:1b:1b", require_retry_counter=False):
    history = []
    values = {}
    for line in raw(path).splitlines():
        row = json.loads(line)
        rf = row.get("rf", {})
        f = rf.get("features_q8_8", [])
        if (len(f) != 27 or not all(f[i] for i in (17, 18, 22, 25, 26))
                or (require_retry_counter and not f[23])
                or row["interface"] != interface or rf.get("peer") != peer):
            history = []
            continue
        step = rf["trace_sequence"]
        now = row["uptime_ms"]
        identity = (row["kernel_boot_id"], row["ifindex"], rf["radio"])
        if history and (step != history[-1][0]+1 or identity != history[-1][1] or not 1500 <= now-history[-1][2] <= 2500):
            history = []
        demand = f[11] + f[12]
        load = math.log1p(demand)
        if len(history) >= 2 and rf["score_available"]:
            previous = history[-1][3]
            # Only features already emitted by this sample or earlier samples.
            values[step] = ([load, previous, load-previous, previous-history[-2][3],
                             f[7]/256, f[9]/256, f[4]/256], demand)
        history = (history+[(step, identity, now, load)])[-2:]
    return values


def aligned(rf, score):
    report = json.loads(raw(score))
    if report["outcome"] != "rolling_congestion" or hashlib.sha256(raw(rf)).hexdigest() != report["rf_sha256"]:
        raise ValueError("forecast rows and independent outcome report do not match")
    values = observations(rf)
    return [(r, *values[r["sequence"]]) for r in report["window_rows"] if r["sequence"] in values], report


def boundary(scores, labels):
    thresholds = sorted(set(scores))
    thresholds.append(max(thresholds)+1)
    positives = sum(labels)
    negatives = len(labels)-positives
    def objective(t):
        tp = sum(y == 1 and s >= t for s, y in zip(scores, labels))
        fp = sum(y == 0 and s >= t for s, y in zip(scores, labels))
        return tp*negatives-fp*positives, -fp, t
    return max(thresholds, key=objective)


def fit(pairs):
    rows = []
    for rf, score in pairs:
        data, _ = aligned(rf, score)
        rows += [r for r in data if r[0]["outcome"] in ("negative", "positive")]
    labels = [int(r[0]["outcome"] == "positive") for r in rows]
    x = [r[1] for r in rows]
    n, k = len(rows), len(x[0])
    mean = [sum(a[j] for a in x)/n for j in range(k)]
    scale = [max(.05, math.sqrt(sum((a[j]-mean[j])**2 for a in x)/n)) for j in range(k)]
    z = [[1]+[(v-m)/s for v,m,s in zip(a,mean,scale)] for a in x]
    counts = collections.Counter(labels)
    if min(counts[0], counts[1]) < 2:
        raise ValueError("insufficient labeled development windows")
    w = [0.]*(k+1)
    for _ in range(600):
        grad = [0.] + [.1*c for c in w[1:]]
        for a,y in zip(z, labels):
            p = 1/(1+math.exp(-sum(v*c for v,c in zip(a,w))))
            residual = .5*(p-y)/counts[y]
            for j,v in enumerate(a):
                grad[j] += residual*v
        w = [c-.15*g for c,g in zip(w,grad)]
    coefficients = [c/s for c,s in zip(w[1:],scale)]
    intercept = w[0]-sum(c*m for c,m in zip(coefficients,mean))
    scores = [intercept+sum(v*c for v,c in zip(a,coefficients)) for a in x]
    return dict(feature_names=["log1p_total_bytes_q8","prior_log_load","change_log_load","prior_change_log_load",
                              "tx_phy_q8_div256","rx_phy_q8_div256","tx_retry_fraction_q8_div256"],
                intercept=intercept, coefficients=coefficients, threshold=boundary(scores,labels),
                load_threshold=boundary([r[2] for r in rows], labels), development_counts=dict(counts),
                development_inputs=[hashlib.sha256(raw(p)).hexdigest() for pair in pairs for p in pair])


def evaluate(model, rf, score):
    rows, report = aligned(rf, score)
    results = {}
    for name in ("causal_logistic","tuned_load","traffic_present","earlier_head","no_alarm"):
        pos = neg = hits = false = 0
        leads = {}
        eligible = set()
        for row, x, demand in rows:
            logits = model["intercept"]+sum(v*c for v,c in zip(x,model["coefficients"]))
            warn = {"causal_logistic":logits>=model["threshold"],"tuned_load":demand>=model["load_threshold"],
                    "traffic_present":demand>0,"earlier_head":row["scores"]["frozen"]>0,"no_alarm":False}[name]
            if row["outcome"] == "positive":
                pos += 1
                onset = row["onset_uptime_ms"]
                eligible.add(onset)
                if warn:
                    hits += 1
                    leads[onset] = max(leads.get(onset,0),onset-row["uptime_ms"])
            elif row["outcome"] == "negative":
                neg += 1
                false += warn
        results[name] = dict(eligible_episodes=len(eligible), warned_episodes=len(leads), false_warnings=false,
                             negative_windows=neg, positive_hits=hits, positive_windows=pos,
                             earliest_leads_ms=[round(leads[t],2) for t in sorted(leads)])
    return dict(results=results, observed_onsets=report["service_onsets"], service_attempts=report["service_attempts"],
                eligible_rf=len(rows), rf_sha256=report["rf_sha256"], service_sha256=report["service_sha256"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["fit","score"])
    parser.add_argument("--pair",nargs=2,action="append",required=True,metavar=("RF","SCORE"))
    parser.add_argument("--model")
    args=parser.parse_args()
    if args.action == "score" and (not args.model or len(args.pair)!=1):
        parser.error("scoring requires one capture and a frozen --model")
    result = fit(args.pair) if args.action=="fit" else evaluate(json.loads(raw(args.model)),*args.pair[0])
    print(json.dumps(result,indent=2))
