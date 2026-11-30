"""Fit a small native-rate demand head, then score an independent capture without refitting."""
import argparse
import hashlib
import json
import math
from pathlib import Path

from causal_demand import boundary, raw
from transfer_5g import older_scores


def features(rows):
    """Yield only causally available, consecutive bidirectional station deltas."""
    previous = None
    out = {}
    for row in rows:
        rf = row.get("rf", {})
        traffic = row.get("station_traffic", {})
        elapsed = traffic.get("interval_ns", 0)
        rates = []
        for key in ("tx", "rx"):
            v = traffic.get(key)
            if v is None or not 1_500_000_000 <= elapsed <= 2_500_000_000:
                break
            value = v.get("bits_per_second")
            delta = v.get("delta_bytes")
            if (not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0 or
                not isinstance(delta,int) or delta < 0 or v.get("counter_bits") not in (32,64) or
                not math.isclose(value, delta*8e9/elapsed,rel_tol=1e-12,abs_tol=1e-12)):
                raise ValueError("inconsistent native counter rate")
            rates.append(value/1e6)
        if len(rates) != 2 or "trace_sequence" not in rf:
            previous = None
            continue
        identity = (row["kernel_boot_id"],row["interface"],row["ifindex"],rf["radio"],rf["peer"])
        seq = rf["trace_sequence"]
        total = math.log1p(sum(rates))
        if previous is not None:
            p_id,p_seq,p_time,p_total = previous
            if (identity==p_id and seq==p_seq+1 and 1500<=row["uptime_ms"]-p_time<=2500
                    and rf["score_available"]):
                out[seq] = ([math.log1p(rates[0]), math.log1p(rates[1]), p_total, total-p_total],sum(rates))
        previous = identity,seq,row["uptime_ms"],total
    return out


def inputs(rfpath, oraclepath):
    data = raw(rfpath)
    oracle = json.loads(raw(oraclepath))
    if oracle["rf_sha256"]!=hashlib.sha256(data).hexdigest() or oracle["outcome"]!="rolling_congestion":
        raise ValueError("label/input mismatch")
    rows = [json.loads(line) for line in data.splitlines()]
    vectors = features(rows)
    return rows,oracle,vectors


def train(rfpath, oraclepath):
    _,oracle,vectors = inputs(rfpath,oraclepath)
    if oracle["role"]!="development":
        raise ValueError("model fitting requires development labels")
    training = [(vectors[r["sequence"]],int(r["outcome"]=="positive")) for r in oracle["window_rows"]
                if r["sequence"] in vectors and r["outcome"] in ("positive","negative")]
    x = [v[0] for v,y in training]
    y = [y for v,y in training]
    counts = [y.count(0),y.count(1)]
    if min(counts)<2:
        raise ValueError("insufficient observed positive/quiet development windows")
    mean=[sum(a[i] for a in x)/len(x) for i in range(4)]
    scale=[max(.05,math.sqrt(sum((a[i]-mean[i])**2 for a in x)/len(x))) for i in range(4)]
    z=[[1]+[(v-m)/s for v,m,s in zip(a,mean,scale)] for a in x]
    weights=[0.]*5
    for _ in range(600):
        grad=[0.]+[.1*w for w in weights[1:]]
        for a,label in zip(z,y):
            p=1/(1+math.exp(-sum(v*w for v,w in zip(a,weights))))
            residual=.5*(p-label)/counts[label]
            for i,v in enumerate(a):
                grad[i]+=residual*v
        weights=[w-.15*g for w,g in zip(weights,grad)]
    slopes=[w/s for w,s in zip(weights[1:],scale)]
    intercept=weights[0]-sum(w*m for w,m in zip(slopes,mean))
    logits=[intercept+sum(w*v for w,v in zip(slopes,a)) for a in x]
    return dict(version=1,features=["log1p_tx_mbps","log1p_rx_mbps","prior_log1p_total_mbps","change_log1p_total_mbps"],
                intercept=intercept,coefficients=slopes,threshold=boundary(logits,y),
                native_load_threshold_mbps=boundary([v[1] for v,label in training],y),
                development_counts=dict(quiet=counts[0],positive=counts[1]),development_rf_sha256=oracle["rf_sha256"],
                development_service_sha256=oracle["service_sha256"])


def score(model,rfpath,oraclepath):
    rows,oracle,vectors=inputs(rfpath,oraclepath)
    if oracle["role"]=="holdout" and (model["development_rf_sha256"]==oracle["rf_sha256"] or
                                      model["development_service_sha256"]==oracle["service_sha256"]):
        raise ValueError("development data cannot be reused as holdout")
    active=[r for r in rows if "rf" in r]
    old=older_scores(active)
    events={}
    for r,earlier in zip(active,old,strict=True):
        seq=r["rf"]["trace_sequence"]
        if seq not in vectors:
            continue
        x,demand=vectors[seq]
        logit=model["intercept"]+sum(v*w for v,w in zip(x,model["coefficients"]))
        advice=r.get("service_congestion_advisory")
        if advice is None:
            continue
        events[seq]=dict(native=logit>=model["threshold"],native_load=demand>=model["native_load_threshold_mbps"],
                         seven_feature=advice["warning"],earlier_head=earlier>0,no_alarm=False)
    result={}
    for key in ("native","native_load","seven_feature","earlier_head","no_alarm"):
        tp=fp=positives=negatives=0
        eligible=set()
        warned={}
        for r in oracle["window_rows"]:
            if r["sequence"] not in events:
                continue
            alarm=events[r["sequence"]][key]
            if r["outcome"]=="positive":
                positives+=1
                onset=r["onset_uptime_ms"]
                eligible.add(onset)
                if alarm:
                    tp+=1
                    warned[onset]=max(warned.get(onset,0),onset-r["uptime_ms"])
            elif r["outcome"]=="negative":
                negatives+=1
                fp+=alarm
        result[key]=dict(positive_warnings=tp,positive_windows=positives,false_warnings=fp,quiet_windows=negatives,
                         eligible_episodes=len(eligible),warned_episodes=len(warned),earliest_leads_ms=warned)
    return dict(results=result,role=oracle["role"],forecast_rows=len(events),all_rf_rows=len(rows),
                independent_congestion_onsets=oracle["service_onset_uptime_ms"],outright_outages=oracle["service_outage_onset_uptime_ms"],
                windows=oracle["windows"],service_attempts=oracle["service_attempts"],rf_sha256=oracle["rf_sha256"],
                service_sha256=oracle["service_sha256"])


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action",choices=["fit","score"])
    for name in ("rf","oracle"):
        parser.add_argument("--"+name,type=Path,required=True)
    parser.add_argument("--model",type=Path)
    args=parser.parse_args()
    if args.action=="score" and not args.model:
        parser.error("use --model with score")
    output=train(args.rf,args.oracle) if args.action=="fit" else score(json.loads(raw(args.model)),args.rf,args.oracle)
    print(json.dumps(output,indent=2))
