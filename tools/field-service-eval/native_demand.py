"""Fit a small native-rate demand head, then score an independent capture without refitting."""
import argparse
import hashlib
import json
import math
from pathlib import Path

from causal_demand import boundary, raw
from transfer_5g import older_scores


# Before native_context was recorded, these fixed-profile experiments archived
# external AP/channel readbacks. Their RF score was available on every warmed
# interval. This only reproduces their published rows; no per-row RF geometry
# can be inferred for an arbitrary older recording.
ARCHIVED_FIXED_PROFILE = {
    "ce617cacb1cccc681cd8e2753eb43b6831ca3649e974bfa19a6b8f1fb9365680",
    "70760cb91759bdeda91b02d5dded850efdfed802cadf509c71c707e3a938f110",
    "4c0542ed7411008c0171a1aeefbe910dc03ea5b738c98455678c98c0e77bd84f",
    "775ef7cd1071815a07f4a1d765175dcf88fc9e576116a806f4a7b023a074517f",
}


def valid_integer(value, low, high):
    return type(value) is int and low <= value <= high


def native_sample(row, archived, strict):
    rf = row.get("rf") or {}
    traffic = row.get("station_traffic") or {}
    seq = rf.get("trace_sequence")
    step = row.get("sample_index")
    context = row.get("native_context")
    if context is None and archived:
        geometry = ("archived_fixed_profile",)
        warm = rf.get("score_available") is True
    elif isinstance(context, dict) and context.get("ap") is True:
        freq, width = context.get("frequency_mhz"), context.get("width_mhz")
        if not valid_integer(freq, 1, 2**32-1) or not valid_integer(width, 1, 65535):
            return None
        geometry = (freq, width)
        warm = context.get("window_ready") is True
    else:
        return None
    peer = rf.get("peer", "")
    try:
        mac = bytes.fromhex(peer.replace(":", "")) if isinstance(peer, str) else b""
    except ValueError:
        return None
    if (len(mac) != 6 or mac == bytes(6) or mac[0] & 1 or not row.get("kernel_boot_id")
            or not row.get("interface") or not valid_integer(row.get("ifindex"), 1, 2**31-1)
            or not valid_integer(rf.get("radio"), 0, 2**31-1)
            or not valid_integer(step, 1, 2**63-1) or not valid_integer(seq, 1, 2**32-1)):
        return None
    identity = (row["kernel_boot_id"], row["interface"], row["ifindex"], rf["radio"], mac, geometry)
    elapsed = traffic.get("interval_ns")
    if not valid_integer(elapsed, 1_500_000_000, 2_500_000_000):
        return None
    rates = []
    for name in ("tx", "rx"):
        counter = traffic.get(name)
        if not isinstance(counter, dict):
            return None
        value, delta, bits = (counter.get(k) for k in ("bits_per_second", "delta_bytes", "counter_bits"))
        if (not valid_integer(bits, 32, 64) or bits not in (32, 64)
                or not valid_integer(delta, 0, 2**bits-1) or type(value) not in (float, int)
                or value < 0 or value > 2**68 or not math.isfinite(value)
                or not math.isclose(value, delta*8/(elapsed/1e9), rel_tol=1e-12, abs_tol=1e-12)):
            if strict:
                raise ValueError("inconsistent native counter rate")
            return None
        rates.append(value / 1e6)
    return identity, step, seq, warm, rates


def features(rows, *, archived=False, strict=False):
    """Native lag follows sampler steps and measured geometry; labels use trace sequence."""
    previous = None
    out = {}
    seen = set()
    for row in rows:
        seq = (row.get("rf") or {}).get("trace_sequence")
        if seq is not None:
            if seq in seen:
                raise ValueError("duplicate RF trace sequence; split captures before evaluation")
            seen.add(seq)
        sample = native_sample(row, archived, strict)
        if sample is None:
            previous = None
            continue
        identity, step, seq, warm, rates = sample
        total = math.log1p(sum(rates))
        if previous is not None:
            old_identity, old_step, old_uptime, old_total = previous
            if (warm and old_identity == identity and step == old_step + 1
                    and 1500 <= row["uptime_ms"] - old_uptime <= 2500):
                out[seq] = ([math.log1p(rates[0]), math.log1p(rates[1]), old_total, total-old_total], sum(rates))
        previous = identity, step, row["uptime_ms"], total
    return out


def inputs(rfpath, oraclepath):
    data = raw(rfpath)
    oracle = json.loads(raw(oraclepath))
    if oracle["rf_sha256"]!=hashlib.sha256(data).hexdigest() or oracle["outcome"]!="rolling_congestion":
        raise ValueError("label/input mismatch")
    rows = [json.loads(line) for line in data.splitlines()]
    archived = oracle["rf_sha256"] in ARCHIVED_FIXED_PROFILE
    if not archived and not any("native_context" in row for row in rows):
        raise ValueError("missing native AP/channel/window context for this capture")
    vectors = features(rows, archived=archived)
    return rows,oracle,vectors


def service_windows(oracle):
    rows = sorted(oracle["window_rows"] + oracle.get("unscored_service_windows", []),
                  key=lambda row: row["sequence"])
    if any(a["sequence"] == b["sequence"] for a, b in zip(rows, rows[1:])):
        raise ValueError("duplicate oracle sequence")
    return rows


def train(rfpath, oraclepath):
    _,oracle,vectors = inputs(rfpath,oraclepath)
    if oracle["role"]!="development":
        raise ValueError("model fitting requires development labels")
    training = [(vectors[r["sequence"]],int(r["outcome"]=="positive")) for r in service_windows(oracle)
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


def verify_emitted(row, model, digest, logit, demand):
    live = row.get("native_service_congestion_advisory")
    rule = row.get("native_total_rate_rule")
    if logit is None:
        if live is not None or rule is not None:
            raise ValueError("device emitted a native advisory without comparable inputs")
        return
    if not isinstance(live, dict) or live.get("model_sha256") != digest:
        raise ValueError("missing device decision or different native model digest")
    device_score = live.get("decision_score")
    if (type(device_score) not in (float, int) or
            not math.isclose(device_score, logit, abs_tol=1e-12, rel_tol=0) or
            live.get("warning_threshold") != model["threshold"] or
            live.get("warning") is not (logit >= model["threshold"])):
        raise ValueError("device congestion score or warning differs from frozen replay")
    if live.get("profile") == "unvalidated_shadow" and rule is None:
        return
    threshold = model["native_load_threshold_mbps"]
    if (live.get("profile") != "matched_local_scheduler_profile_shadow" or
            not isinstance(rule, dict) or rule.get("profile") != live["profile"] or
            rule.get("source_model_sha256") != digest or rule.get("warning_threshold_mbps") != threshold or
            type(rule.get("observed_native_total_mbps")) not in (float, int) or
            not math.isclose(rule["observed_native_total_mbps"], demand, abs_tol=1e-12, rel_tol=1e-12) or
            rule.get("warning") is not (demand >= threshold)):
        raise ValueError("device total-rate rule differs from its profile or frozen replay")


def score(model,rfpath,oraclepath, *, live_digest=None):
    rows,oracle,vectors=inputs(rfpath,oraclepath)
    if oracle["role"]=="holdout" and (model["development_rf_sha256"]==oracle["rf_sha256"] or
                                      model["development_service_sha256"]==oracle["service_sha256"]):
        raise ValueError("development data cannot be reused as holdout")
    active = [r for r in rows if isinstance(r.get("rf"), dict)]
    # Every comparator has its own inputs. A missing readout abstains only
    # that comparator, while independent service labels determine outcomes.
    older_rows = []
    for row in active:
        rf = row["rf"]
        window_ready = ((row.get("native_context") or {}).get("window_ready") is True
                        if "native_context" in row else rf.get("score_available") is True)
        point = rf.get("features_q8_8")
        if (window_ready and isinstance(point, list) and len(point) == 27
                and all(valid_integer(value, -32768, 32767) for value in point)):
            older_rows.append(row)
    old = older_scores(older_rows) if older_rows else []
    previous = {r["rf"]["trace_sequence"]: score > 0 for r, score in zip(older_rows, old, strict=True)}
    events = {}
    for r in active:
        seq = r["rf"]["trace_sequence"]
        alarms = {"no_alarm": False}
        if seq in previous:
            alarms["earlier_head"] = previous[seq]
        logit = demand = None
        if seq in vectors:
            x, demand = vectors[seq]
            logit = model["intercept"] + sum(v*w for v,w in zip(x,model["coefficients"],strict=True))
            alarms["native"] = logit >= model["threshold"]
            alarms["native_load"] = demand >= model["native_load_threshold_mbps"]
        if live_digest:
            verify_emitted(r, model, live_digest, logit, demand)
            if r.get("native_total_rate_rule") is not None:
                alarms["device_native_load"] = r["native_total_rate_rule"]["warning"]
        advice = r.get("service_congestion_advisory")
        if advice is not None and type(advice.get("warning")) is bool:
            alarms["seven_feature"] = advice["warning"]
        events[seq] = alarms
    oracle_rows = service_windows(oracle)
    labels = {r["sequence"]: r for r in oracle_rows}
    by_sequence = {r["rf"]["trace_sequence"]: r for r in active}
    if any(seq not in by_sequence or by_sequence[seq]["uptime_ms"] != r["uptime_ms"] for seq,r in labels.items()):
        raise ValueError("oracle sequence/time does not match RF trace")
    coverage = {}
    oracle_counts = {"positive": 0, "negative": 0, "censored": 0}
    for label in labels.values():
        outcome = label["outcome"]
        oracle_counts[outcome if outcome in ("positive", "negative") else "censored"] += 1
    result={}
    comparators = ["native", "native_load", "seven_feature", "earlier_head", "no_alarm"]
    if live_digest:
        comparators.append("device_native_load")
    for key in comparators:
        tp=fp=positives=negatives=0
        eligible=set()
        warned={}
        for r in labels.values():
            if key not in events.get(r["sequence"], {}):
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
        eligible_sequences = {seq for seq, alarms in events.items() if key in alarms}
        coverage[key] = dict(available_rows=len(eligible_sequences),
                             available_without_oracle=len(eligible_sequences - labels.keys()),
                             oracle_rows_without_prediction=len(labels.keys() - eligible_sequences))
        result[key]=dict(positive_warnings=tp,positive_windows=positives,false_warnings=fp,quiet_windows=negatives,
                         eligible_episodes=len(eligible),warned_episodes=len(warned),earliest_leads_ms=warned)
    return dict(results=result,role=oracle["role"],forecast_rows=len(vectors),all_rf_rows=len(rows),model_coverage=coverage,oracle_windows=oracle_counts,
                context_source=("archived_fixed_profile" if oracle["rf_sha256"] in ARCHIVED_FIXED_PROFILE else "per_sample"),
                independent_congestion_onsets=oracle["service_onset_uptime_ms"],outright_outages=oracle["service_outage_onset_uptime_ms"],
                windows=oracle["windows"],service_attempts=oracle["service_attempts"],rf_sha256=oracle["rf_sha256"],
                service_sha256=oracle["service_sha256"])


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action",choices=["fit","score"])
    for name in ("rf","oracle"):
        parser.add_argument("--"+name,type=Path,required=True)
    parser.add_argument("--model",type=Path)
    parser.add_argument("--verify-emitted", action="store_true",
                        help="require on-device model parity and score the actual scheduler-gated rule separately")
    args=parser.parse_args()
    if args.action=="score" and not args.model:
        parser.error("use --model with score")
    if args.verify_emitted and args.action != "score":
        parser.error("--verify-emitted requires score")
    if args.action == "fit":
        output = train(args.rf, args.oracle)
    else:
        payload = raw(args.model)
        digest = hashlib.sha256(payload).hexdigest() if args.verify_emitted else None
        output = score(json.loads(payload), args.rf, args.oracle, live_digest=digest)
    print(json.dumps(output,indent=2))
