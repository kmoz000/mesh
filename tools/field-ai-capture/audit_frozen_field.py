"""Offline field audit. Build field-v2-score and predict-v2-replay before running."""
import argparse
from collections import Counter
from datetime import datetime
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess

from audit import audit, load_capture, outage_events
from audit_injected_campaign import campaign_audit, read_faults

ROOT = Path(__file__).resolve().parents[2]
MODEL = ROOT / "docs/validation/evidence/v2-trained/synthetic.bundle"
WEIGHTS = "5431a4f5d13947360ce5b4618f6fdd0913119cfa703486d782a7e3e97253266e"
SCHEMA = "dd54c7bc65ca26c884e9b303881d54059caf18cc03026ccd0a4205c0f5add8c7"


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


live = module("live_quiet", ROOT / "tools/predict-v2-training/live_quiet.py")
iw = module("aba_negative", ROOT / "tools/analysis/field-ai-negative-replay.py")


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def readlines(path):
    return [json.loads(line) for line in path.read_text().splitlines()]


def utc(stamp):
    return datetime.fromisoformat(stamp.replace("Z", "+00:00")).timestamp()


def score(tool, rows):
    data = "".join(json.dumps(row)+"\n" for row in rows)
    proc = subprocess.run([tool, MODEL], input=data, text=True, check=True, capture_output=True)
    result = [json.loads(line) for line in proc.stdout.splitlines()]
    if len(result) != len(rows):
        raise ValueError("lost score rows")
    return result


def counts(values):
    return dict(sorted(Counter(map(str, values)).items()))


def dated_trace(capture, probe_path, replay, scores):
    history = load_capture(capture)
    probe = json.loads(probe_path.read_bytes())
    if (probe["source"],probe["target"]) != ("10.98.98.2","10.98.98.1"):
        raise ValueError("unexpected relay traffic path")
    _, labels = audit(history, probe)
    events = outage_events(probe,history[0]["kernel_boot_id"])[0]
    cmd=[replay,"-input",capture,"-model",MODEL,"-output",scores]
    check=json.loads(subprocess.run(cmd,capture_output=True,check=True).stdout)
    if check["schema_hash"]!=SCHEMA or check["model_weights_sha256"]!=WEIGHTS:
        raise ValueError("model identity changed")
    by_time={(lab["capture_uptime_ms"], lab["peer_mac"]):lab for lab in labels}
    originals={row["sequence"]:row for row in history[1]}
    classes,flags,positive_classes=[],[],[]
    hits,rule_hits=set(),set()
    prev=None
    next_alert=0
    alarms=0
    for row in readlines(scores):
        klass=row.get("class")
        if klass is None:
            prev=None
            continue
        key=(row["uptime_ms"],row["link"].split("/")[1])
        lab=by_time.get(key)
        consecutive=prev is not None and row["sequence"]==prev["sequence"]+1 and row["generation"]==prev["generation"]
        fired=consecutive and klass==2 and prev["class"]==2 and row["uptime_ms"]>=next_alert
        if fired:next_alert=row["uptime_ms"]+30000
        prev=row
        if lab is None:continue
        status=originals[row["sequence"]]["status"]
        links=[link for link in status.get("links",[]) if link["peer_mac"]==key[1] and link["radio"]==lab["link_telemetry"]["radio"]]
        flag=None
        if len(links)==1 and all(isinstance(links[0].get(k),bool) for k in ("anomaly","degrading")):
            flag=links[0]["anomaly"] or links[0]["degrading"]
        pos=lab["traffic_outage_within_2_to_10_s"]
        classes.append(klass)
        if flag is not None:flags.append(flag)
        if pos:
            positive_classes.append(klass)
            matches=[e["start_ms"] for e in events if 2000<=e["start_ms"]-lab["uptime_ms"]<=10000]
            if fired:hits.update(matches)
            if flag:rule_hits.update(matches)
        alarms+=int(bool(fired) and not pos)
    return dict(capture_sha256=sha(capture),probe_sha256=sha(probe_path),
                begin=history[1][0]["captured_at"],end=history[1][-1]["captured_at"],
                sent=probe["sent"],received=probe["received"],outages=len(events),
                scored_and_labelled=len(classes),classes=counts(classes),scored_precursors=counts(positive_classes),
                model_precursor_event_hits=len(hits),negative_label_alarms=alarms,
                observed_deterministic_rows=len(flags),rows_with_anomaly_or_degrading=sum(flags),
                deterministic_precursor_event_hits=len(rule_hits))


def paired(directory,host,tool):
    radio,device,peer,src,dst=(("wmbh0","br-lan","00:03:7f:12:1b:1b","10.98.98.1","10.98.98.2") if host=="38" else
                                ("wmbhsta0","wmbhsta0","02:03:7f:12:dd:df","10.98.98.2","10.98.98.1"))
    trace,probe=(directory/f"{host}-paired-{name}" for name in ("rf.jsonl","probe.json"))
    integrity=live.summarize(trace,probe,radio,device,peer,src,dst)
    if integrity["weights_sha256"]!=WEIGHTS or integrity["schema_sha256"]!=SCHEMA:
        raise ValueError("unfrozen trace")
    p=json.loads(probe.read_bytes())
    if utc(p["started_at"])<=utc("2026-11-29T20:54:26Z"):
        raise ValueError("measurement predates bundle commit")
    start=p["samples"][0]["sent_uptime_ms"]+p["uptime_anchor_error_ms"]
    end=p["samples"][-1]["sent_uptime_ms"]-p["uptime_anchor_error_ms"]
    rows=[row for row in readlines(trace) if row["rf"]["score_available"] and
          start<=row["uptime_ms"]-row["uptime_error_ms"] and row["uptime_ms"]+row["uptime_error_ms"]+12000<=end]
    scores=score(tool,[{"features":row["rf"]["features_q8_8"]} for row in rows])
    if scores!=[r["rf"]["predicted_class"] for r in rows] or any(b["rf"]["trace_sequence"]!=a["rf"]["trace_sequence"]+1 for a,b in zip(rows,rows[1:])):
        raise ValueError("offline replay or contiguous trace disagrees with live receipt")
    return dict(trace_sha256=sha(trace),probe_sha256=sha(probe),probe_started=p["started_at"],received=p["received"],
                scored_future_covered=len(rows),classes=counts(scores),teacher_severities=counts(r["local_rules"]["Severity"] for r in rows if "local_rules" in r),
                eligible_elapsed_seconds=(rows[-1]["uptime_ms"]-rows[0]["uptime_ms"])/1000)


def older_capture(directory,tool):
    manifest=json.loads((directory/"manifest.json").read_bytes())
    for item in manifest["raw_files"].values():
        if sha(directory/item["name"])!=item["sha256"]:
            raise ValueError("November 26 raw hash mismatch")
    cap=directory/"capture.jsonl"; p=json.loads((directory/"probe.json").read_bytes()); rows=readlines(cap)[1:]
    if (p["source"],p["target"],p["received"],p["sent"])!=("10.98.98.2","10.98.98.1",18120,18120) or manifest["event_names"] or manifest["run_excluded"]:
        raise ValueError("legacy quiet capture not attributable")
    first,last=(utc(p["samples"][i]["sent_at"]) for i in (0,-1))
    observations=[];previous=None
    for i,r in enumerate(rows,1):
        s=r["station"]
        if r["sequence"]!=i or r["association_state"]!="COMPLETED" or r["run_id"]!=manifest["run_id"] or not s["HaveSignal"]:
            raise ValueError("station history changed")
        obs=dict(RSSI=s["SignalDBm"],InactiveMs=s["InactiveMs"],TXRate100Kbps=s["TxBitrate100kbps"],RXRate100Kbps=s["RxBitrate100kbps"],
                 HasTXRate=s["HaveTx"],HasRXRate=s["HaveRx"],DeltaMs=0 if previous is None else r["uptime_ms"]-previous)
        if s["HaveTxDuration"] or s["HaveRxDuration"] or "survey" in r:
            raise ValueError("unexpected counter profile")
        for key in ("TxBytes","RxBytes","TxPackets","TxRetries","TxFailed"):
            target=key[:2].upper()+key[2:]
            obs["Has"+target]=s["Have"+key];obs[target]=s[key]
        obs.update(TXBytesBits=s["TxBytesBits"],RXBytesBits=s["RxBytesBits"])
        observations.append({"observation":obs,"reset":r.get("history_reset",False)})
        previous=r["uptime_ms"]
    classes=[klass for r,klass in zip(rows,score(tool,observations)) if klass is not None and first<=utc(r["at_utc"])<=last-12]
    return dict(capture_sha256=sha(cap),probe_sha256=sha(directory/"probe.json"),count=len(classes),classes=counts(classes),
                alignment="UTC and recorded route trace only; historical probe lacks a kernel boot identity")


def traffic_only_root(directory, tool):
    # Raw iw snapshots omit byte counter width. Evaluate both legal widths independently.
    # Accept a class only when both histories are window-ready and yield the same class.
    assessment=iw.aba(directory)
    path=directory/"root-host-sample.txt"
    rows=iw.parse_host(path,"root")
    probes=[json.loads((directory/f"root-{kind}.json").read_bytes()) for kind in ("radio","overlay")]
    start=max(p["samples"][0]["sent_uptime_ms"]+p["uptime_anchor_error_ms"] for p in probes)
    end=min(p["samples"][-1]["sent_uptime_ms"]-p["uptime_anchor_error_ms"] for p in probes)
    ticks=[]; due=rows[0]["uptime_ms"]
    for row in rows:
        now=row["uptime_ms"]
        if now<due:continue
        if now-due>=1000:raise ValueError("cannot resample a stale iw snapshot")
        ticks.append(row);due+=2000
    answers=[]
    for width in (32,64):
        stream=[]
        previous=ticks[0]["uptime_ms"]
        for row in ticks:
            now=row["uptime_ms"]
            obs=dict(RSSI=int(row["signal"]),InactiveMs=int(row["inactive_ms"]),TXBytesBits=width,RXBytesBits=width,
                     TXRate100Kbps=round(10*row["tx_mbps"]),RXRate100Kbps=round(10*row["rx_mbps"]),HasTXRate=True,HasRXRate=True,
                     DeltaMs=round(now-previous))
            for key,source in (("TXPackets","tx_packets"),("TXFailed","tx_failed"),("TXRetries","tx_retries"),("TXBytes","tx_bytes"),("RXBytes","rx_bytes")):
                obs[key]=int(row[source]);obs["Has"+key]=True
            stream.append({"observation":obs});previous=now
        answers.append(score(tool,stream))
    verified=[]; uncertain=0
    for row,a,b in zip(ticks,*answers):
        if start+1000<=row["uptime_ms"]<=end-13000:
            if a is not None and a==b:verified.append(a)
            else:uncertain+=1
    return dict(host_sha256=sha(path), radio_probe_sha256=sha(directory/"root-radio.json"),overlay_probe_sha256=sha(directory/"root-overlay.json"),
                source_samples=len(rows),resampled=len(ticks),classes=counts(verified),incomplete_or_width_ambiguous_rows=uncertain,
                root_probe_healthy_samples=assessment["sides"]["root"]["negative_probe_aligned_samples"],
                relay_probe_healthy_samples=assessment["sides"]["relay"]["negative_probe_aligned_samples"],
                excluded_relay_reason="iw link output does not report inactivity; V2 feature 10 has no missingness indicator")



def run(args):
    if sha(MODEL)!="7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4":raise ValueError("wrong model")
    build=args.integration/"build"
    campaign=build/"deauth-campaign/build"
    paths={tag:(campaign/tag/"relay-status.jsonl",campaign/tag/"relay-probe.json") for tag in ("live2927","live2928","live2929","c22nov29b")}
    hour=build/"field-captures/2026-11-29";brief=ROOT/"docs/validation/evidence/t2-ai-brief-20261129"
    paths.update(hour=(hour/"relay.jsonl",hour/"relay-probe.json"),brief=(brief/"capture.jsonl",brief/"probe.json"))
    historical={k:dated_trace(c,p,args.replay,args.temp/f"{k}.jsonl") for k,(c,p) in paths.items()}
    for tag,marker,count in (("live2927",campaign/"live2927-root-events",1),
                             ("live2928",campaign/"live2928/events",7),
                             ("live2929",campaign/"live2929/events",2),
                             ("c22nov29b",campaign/"c22nov29b/root-events",10)):
        commands,_=read_faults(marker,count)
        record=historical[tag]
        if not all(utc(record["begin"])<date.timestamp()<utc(record["end"]) for date in commands.values()):
            raise ValueError("injection outside status capture")
        record["injected_commands"]=len(commands)
        record["root_markers_sha256"]=sha(marker)
    d=campaign/"c22nov29b"
    fault=campaign_audit(d/"relay-status.jsonl",d/"relay-probe.json",d/"root-events")
    train=build/"v2-trained"
    post={tag:{host:paired(path,host,args.scorer) for host in ("38","39")} for tag,path in
          (("paired-first",train/"paired-first"),("paired-teacher",train/"paired-teacher"),("paired-corrected",train))}
    expected=ROOT/"docs/validation/evidence/v2-trained"
    manifests=[json.loads((expected/f).read_bytes()) for f in ("live-pair.json","teacher-pair.json")]
    for tag,receipt in zip(post,(manifests[0],manifests[1]["original_teacher"],manifests[1]["corrected_teacher"])):
        for host,side in (("38","root"),("39","relay")):
            for key in ("trace_sha256","probe_sha256"):
                if post[tag][host][key]!=receipt[side][key]:raise ValueError("paired published digest mismatch")
    return dict(bundle_sha256=sha(MODEL),schema_sha256=SCHEMA,post_freeze=post,historical=historical,
                injected_fault_commands=fault["fault_commands"],injected_matched_trials=fault["matched_trial_numbers"],
                traffic_only_aba=traffic_only_root(ROOT/"raw/t2-capability-queue-20261129T165328Z",args.scorer),
                older_utc_only=older_capture(args.workspace/"docs/validation/rf-relay23a-20261126-single-baseline",args.scorer))


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    for arg in ("integration","workspace","replay","scorer","temp"):parser.add_argument("--"+arg,type=Path,required=True)
    options=parser.parse_args();options.temp.mkdir(exist_ok=True,parents=True)
    print(json.dumps(run(options),indent=2,sort_keys=True))
