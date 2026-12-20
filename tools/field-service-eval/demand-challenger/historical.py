"""Replay both frozen heads on the three 5 GHz sessions excluded from challenger fitting."""
import json
from pathlib import Path
from fit import features as challenger_inputs
from native_demand import ARCHIVED_FIXED_PROFILE, features, service_windows
from paired_native_holdouts import sessions, independent_windows, digest

def replay():
    here=Path(__file__).resolve().parent
    new=json.loads((here/"weights.json").read_text())
    old=json.loads((here.parents[2]/"internal/predict/native_demand_v2.json").read_text())
    results={}
    for name, rf, service, archived in sessions():
        if name=="development":
            continue
        hashes=(digest(rf),digest(service))
        if any(set(hashes).intersection(pair) for pair in new["training"]):
            raise ValueError("training session cannot be used in replay")
        rows,oracle,_=independent_windows(rf,service,archived,"holdout")
        vectors=features(rows,archived=hashes[0] in ARCHIVED_FIXED_PROFILE,strict=True)
        scores={}
        for model_id,m in (("v2",old),("challenger",new)):
            eligible, warned,quiet,false=set(),set(),0,0
            for r in service_windows(oracle):
                if r["sequence"] not in vectors:continue
                x=vectors[r["sequence"]][0]
                if model_id=="challenger": x=challenger_inputs(x)
                prediction=m["intercept"]+sum(a*b for a,b in zip(x,m["coefficients"],strict=True))>=m["threshold"]
                if r["outcome"]=="positive":
                    eligible.add(r["onset_uptime_ms"])
                    if prediction:warned.add(r["onset_uptime_ms"])
                elif r["outcome"]=="negative":
                    quiet+=1;false+=prediction
            scores[model_id]=dict(warned_episodes=len(warned),eligible_episodes=len(eligible),quiet_warnings=false,quiet_windows=quiet)
        results[name]=dict(rf_sha256=hashes[0],service_sha256=hashes[1],scores=scores)
    return results

if __name__=="__main__":
    print(json.dumps(replay(),indent=2))
