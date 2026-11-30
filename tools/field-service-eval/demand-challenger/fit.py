"""Fit a peer-direction invariant challenger from verified previous field campaigns."""
import hashlib
import json
import math
import sys
import tarfile
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from native_demand import inputs, service_windows
from causal_demand import raw

def features(a):
    tx, rx, prior, change = a
    return [max(tx, rx), min(tx, rx), prior, max(0, change)]

def fit(sessions):
    groups, digests = [], []
    for rf, oracle in sessions:
        _, labels, vectors = inputs(rf, oracle)
        rows = [(features(vectors[r["sequence"]][0]), int(r["outcome"] == "positive"))
                for r in service_windows(labels) if r["sequence"] in vectors and r["outcome"] in ("positive", "negative")]
        counts = [sum(y == c for _, y in rows) for c in (0, 1)]
        if min(counts) < 2:
            raise ValueError("missing classes")
        groups.append([(x, y, 1/(2*len(sessions)*counts[y])) for x,y in rows])
        digests.append([labels["rf_sha256"],labels["service_sha256"]])
    flat = sum(groups, [])
    means = [sum(w*x[i] for x,_,w in flat) for i in range(4)]
    scales = [max(.05, math.sqrt(sum(w*(x[i]-means[i])**2 for x,_,w in flat))) for i in range(4)]
    z = [([1]+[(x[i]-means[i])/scales[i] for i in range(4)],y,w) for x,y,w in flat]
    coef = [0.]*5
    for _ in range(600):
        grad = [0.] + [.1*v for v in coef[1:]]
        for a,y,w in z:
            err = w*(1/(1+math.exp(-sum(v*c for v,c in zip(a,coef))))-y)
            for i,v in enumerate(a):
                grad[i] += err*v
        coef = [v-.15*g for v,g in zip(coef,grad)]
    weights = [c/s for c,s in zip(coef[1:],scales)]
    bias = coef[0]-sum(c*m for c,m in zip(weights,means))
    # Allow <=10% quiet-window warnings in EACH training capture.
    def quiet_boundary(group):
        values=sorted(bias+sum(c*v for v,c in zip(x,weights)) for x,y,_ in group if not y)
        return math.nextafter(values[math.ceil(.90*len(values))-1], math.inf)
    return dict(features=["log1p_busier_mbps","log1p_quieter_mbps","prior_log1p_total_mbps","positive_change_log1p_total_mbps"],
                coefficients=weights,intercept=bias,threshold=max(map(quiet_boundary,groups)),training=digests)

if __name__=="__main__":
    base=Path(__file__).resolve().parents[3]/"docs/validation/evidence"
    five=base/"t2-native-demand-5g/development"
    with tempfile.TemporaryDirectory() as tmp:
        sessions=[(five/"rf.jsonl.gz",five/"oracle.json.gz")]
        for name in ("t2-native-demand-6ghz-transfer","t2-native-mixed-demand"):
            d=base/name
            with tarfile.open(d/"capture.tgz") as t:
                p=Path(tmp)/name; p.write_bytes(t.extractfile("raw/rf.jsonl").read())
            sessions.append((p,d/"oracle.json.gz"))
        print(json.dumps(fit(sessions),indent=2))
