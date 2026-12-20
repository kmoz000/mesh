"""Build a complete application-deadline campaign from verified T2 captures."""
import argparse
import importlib.util
import json
from pathlib import Path
import tarfile

def campaign(directory, budget):
    spec = importlib.util.spec_from_file_location("physical_score", directory / "score.py")
    scorer = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(scorer)
    requirement = {"kind":"tcp_echo", "deadline_ms":80}
    condition = "T2-6595-160MHz-down-4xP2-18s-128KiB-writes-1KiB-echo-100ms"
    baseline = {"profile":"stock", "unpaced":True, "offered_bps":None}
    runs = []
    def include(slot, archive, offer):
        field = scorer.score(slot, archive, per_stream_offer=offer//8)
        point = baseline if offer==0 else {"profile":"bilateral-rps", "offered_bps":offer}
        window = dict(point, run_id=slot, condition=condition, receiver_bytes=field["receiver_bytes"],
                      receiver_bps=field["receiver_bps"], sender_tcp_retransmits=field["retransmits"])
        if field["timing_valid"]:
            with tarfile.open(archive) as raw:
                rows = [json.loads(line) for line in raw.extractfile(slot + ".service.jsonl")]
            if [r["seq"] for r in rows] != list(range(160)):
                raise ValueError(f"{slot}: incomplete or unordered schedule")
            window["application_probe"] = dict(requirement, scheduled=160,
                elapsed_ms=[r["elapsed_ms"] if r["echo_ok"] else None for r in rows])
        runs.append(window)
    for slot in ("a1", "b1", "b2", "a2"):
        include(slot, directory/(slot+".tgz"), 2100000000 if slot.startswith("b") else 0)
    if budget != "abba":
        search = directory/"search"
        planned = json.loads((search/"results.json").read_text())
        observed = {p.stem for p in search.glob("s[0-9].tgz")}
        if {s["slot"] for s in planned} != observed or len(planned)!=len(observed):
            raise ValueError("search manifest does not cover each capture once")
        for row in planned:
            include(row["slot"], search/(row["slot"]+".tgz"), row["offer_bps"])
    limits = {"max_p95_ms":10,"max_loss_pct":0,"min_probes":160,"min_repeats":2,
              "min_receiver_bps":2000000000, "min_gain_pct":0,
              "max_tcp_retransmits_per_gib":0, "application_probe":requirement}
    if budget == "fallback":
        limits.update(min_receiver_bps=0,min_offered_delivery_pct=98)
    return {"condition":condition,"limits":limits,"directions":{"down":{"baseline":baseline,"runs":runs}}}

if __name__ == "__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence",type=Path)
    parser.add_argument("budget",choices=["abba","joint","fallback"])
    args=parser.parse_args()
    print(json.dumps(campaign(args.evidence,args.budget),separators=(",",":")))
