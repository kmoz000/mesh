"""Verify both on-router models on the same prospective independent service windows."""
import argparse
import collections
import hashlib
import json
import math
import re
from pathlib import Path
from fit import features
from native_demand import inputs, score, service_windows

def verify_load(root, kinds):
    receipts = set()
    for n, kind in enumerate(kinds, 1):
        phases = {"ramp": ["moderate","heavy"], "abrupt": ["heavy"], "decoy": ["moderate"]}[kind]
        for phase in phases:
            moderate = phase == "moderate"
            ports = (5202,) if moderate else range(5202,5206)
            for port in ports:
                f = root / f"{n}-{phase}-{port}.json"
                data = json.loads(f.read_bytes())
                st = data["start"]["test_start"]
                streams = 4 if moderate else 2
                if ("error" in data or st["protocol"] != "TCP" or st["reverse"] != int(n in (1,4,5))
                        or st["num_streams"] != streams or st["duration"] != (10 if moderate else 14)
                        or data["start"].get("target_bitrate",0) != (150000000 if moderate else 0)
                        or len(data["start"]["connected"]) != streams
                        or any((c["local_host"],c["remote_host"],c["remote_port"]) != ("10.98.98.1","10.98.98.2",port)
                               for c in data["start"]["connected"]) or data["end"]["sum_received"]["bytes"] <= 0):
                    raise ValueError(f"invalid traffic receipt {f.name}")
                receipts.add(f)
    if receipts != set(root.glob("[0-9]-*-*.json")):
        raise ValueError("unexpected traffic receipts")
    return len(receipts)


def evaluate(root, oracle_path, weights, baseline):
    model=json.loads(weights.read_bytes())
    rows, oracle, vectors=inputs(root/"rf.jsonl", oracle_path)
    if (oracle["service_sha256"] != hashlib.sha256((root/"service.jsonl").read_bytes()).hexdigest()
            or oracle["role"] != "holdout" or
            any({oracle["service_sha256"],oracle["rf_sha256"]}.intersection(pair) for pair in model["training"])):
        raise ValueError("a fresh holdout independent of all training material is required")
    native=score(json.loads(baseline.read_bytes()),root/"rf.jsonl",oracle_path,
                 live_digest=hashlib.sha256(baseline.read_bytes()).hexdigest())["results"]["native"]
    digest=hashlib.sha256(weights.read_bytes()).hexdigest()
    candidate=[json.loads(s) for s in (root/"challenger.jsonl").read_text().splitlines()]
    labels={r["sequence"]:r for r in service_windows(oracle)}
    marks=[]
    for text in (root/"markers").read_text().splitlines():
        m=re.fullmatch(r"(\d+)-(ramp|abrupt|decoy)\.block-(start|end) utc=\d+ uptime=([\d.]+)",text)
        if m:
            marks.append((int(m[1]),m[2],m[3],float(m[4])*1000))
    expected=["ramp","decoy","abrupt","decoy","abrupt","ramp"]
    receipts = verify_load(root, expected)
    if [(n,k,e) for n,k,e,t in marks]!=[(n,k,e) for n,k in enumerate(expected,1) for e in ("start","end")]:
        raise ValueError("unverified block assignment")
    blocks=[(a[3],b[3],f"{a[0]}-{a[1]}") for a,b in zip(marks[::2],marks[1::2])]
    def at(t): return next((k for a,b,k in blocks if a<=t<b),"outside")
    eligible=set()
    heads={n:{"leads_ms":{},"quiet_warnings":0,"positive_warnings":0,"by_block":collections.Counter()} for n in ("v2","challenger")}
    quiet=positive=covered=0
    for r,v in zip(rows,candidate,strict=True):
        seq=r["rf"]["trace_sequence"]
        if v["sequence"]!=seq or v["model_sha256"]!=digest or v["uptime_ms"]!=r["uptime_ms"]:
            raise ValueError(f"unaligned challenger at {seq}")
        if seq not in vectors:
            if "score" in v or "warning" in v:raise ValueError(f"unwarranted output at {seq}")
            continue
        covered+=1
        x=features(vectors[seq][0]); expected_score=model["intercept"]+sum(a*b for a,b in zip(x,model["coefficients"],strict=True))
        if (not math.isclose(v["score"],expected_score,rel_tol=1e-12,abs_tol=1e-12)
                or v["warning"] is not (expected_score>=model["threshold"])):
            raise ValueError(f"live model mismatch at {seq}")
        label=labels.get(seq)
        if label is None or label["outcome"] not in ("positive","negative"): continue
        onset=label.get("onset_uptime_ms")
        if label["outcome"]=="positive":
            positive+=1;eligible.add(onset)
        else: quiet+=1
        for k,warn in (("v2",r["native_service_congestion_advisory"]["warning"]),("challenger",v["warning"])):
            if not warn: continue
            h=heads[k]
            if label["outcome"]=="positive":
                h["positive_warnings"]+=1
                h["leads_ms"][onset]=max(h["leads_ms"].get(onset,0),onset-r["uptime_ms"])
            else:
                h["quiet_warnings"]+=1;h["by_block"][at(r["uptime_ms"])]+=1
    old,new=heads.values()
    if (len(eligible),len(old["leads_ms"]),quiet,old["quiet_warnings"])!=(native["eligible_episodes"],native["warned_episodes"],native["quiet_windows"],native["false_warnings"]):
        raise ValueError("coverage differs from incumbent independent evaluator")
    advance=(len(new["leads_ms"])>=max(1,len(old["leads_ms"])) and new["quiet_warnings"]<old["quiet_warnings"]
             and all(new["by_block"][k]<=old["by_block"][k] for k in ("2-decoy","4-decoy")))
    return dict(verified_traffic_processes=receipts,shared_predictions=covered,rf_rows=len(rows),eligible_episodes=len(eligible),all_observed_onsets=oracle["service_onset_uptime_ms"],
                eligible_onsets=sorted(eligible),positive_windows=positive,quiet_windows=quiet,heads=heads,passes_comparison=advance)

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("raw",type=Path);p.add_argument("oracle",type=Path)
    args=p.parse_args();here=Path(__file__).resolve().parent
    print(json.dumps(evaluate(args.raw,args.oracle,here/"weights.json",here.parents[2]/"internal/predict/native_demand_v2.json"),indent=2))
