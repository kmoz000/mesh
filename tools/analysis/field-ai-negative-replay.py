#!/usr/bin/env python3
"""Audit source-bound negative conditions and radio feature provenance.

No model is loaded, trained, or actuated. A/B/A host samples are partial RF
observations, not production V2 shadow traces.
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import importlib.util
import json
from pathlib import Path
import re


def sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def stamp(s: str) -> float:
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()


def load_audit(root: Path):
    path = root / "tools/field-ai-capture/audit.py"
    spec = importlib.util.spec_from_file_location("field_ai_audit", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def one_hour(root: Path, capture: Path, probe: Path) -> dict:
    audit = load_audit(root)
    probe_data=json.loads(probe.read_text())
    if probe_data.get("source")!="10.98.98.2" or probe_data.get("target")!="10.98.98.1":
        raise ValueError("one-hour probe source/target mismatch")
    report, labels = audit.audit(audit.load_capture(capture), probe_data)
    if report["positive_rows"] or report["independent_probe_outage_events"]:
        raise ValueError("one-hour trace is not a pure negative condition")
    negative = [row for row in labels if not row["traffic_outage_within_2_to_10_s"]]
    flags = {"anomaly": 0, "degrading": 0}
    # Labels carry telemetry; link flags come from matching raw status hashes.
    _, rows = audit.load_capture(capture)
    by_hash = {row.get("status_sha256"):row for row in rows if row.get("status_sha256")}
    for row in negative:
        raw = by_hash[row["status_sha256"]]
        for key in flags:
            if any(link.get(key) is True for link in raw["status"].get("links", [])):
                flags[key] += 1
    return {"capture_sha256": sha(capture), "probe_sha256": sha(probe),
            "probe_boot": audit.load_capture(capture)[0]["kernel_boot_id"],
            "probe_path_binding":"source address only; original trace has no interface field",
            "source_bound_negative_rows": len(negative),
            "observed_live_deterministic_false_alarm_rows": flags,
            "observed_live_deterministic_false_alarm_rate": {k: flags[k]/len(negative) if negative else None for k in flags},
            "missing_duration_rows": report["samples_with_missing_duration"],
            "complete_v1_model_input_rows": report["samples_with_complete_v1_model_input"],
            "positive_rows": 0, "v2_classifier_false_alarm_rate": None,
            "v2_limit": "capture predates 27-channel V2 trace and no qualified V2 classifier was run"}


def valid_probe(path: Path, source: str, target: str, interface: str, boot: str) -> dict:
    p = json.loads(path.read_text())
    samples = p.get("samples", [])
    if p.get("source") != source or p.get("target") != target or p.get("interface") != interface or p.get("boot_id") != boot or \
       p.get("interval_ms") != 100 or \
       p.get("timing_valid") is not True or p.get("scheduler_misses") != 0 or p.get("late_replies") != 0 or \
       p.get("sent") != len(samples) or p.get("transmitted") != len(samples) or p.get("received") != len(samples) or p.get("lost") != 0:
        raise ValueError(f"invalid source/device-bound negative probe: {path}")
    for n,s in enumerate(samples,1):
        if s.get("sequence") != n or s.get("error") or "reply_uptime_ms" not in s or \
           s["reply_uptime_ms"] < s["sent_uptime_ms"] or (n>1 and s["sent_uptime_ms"] <= samples[n-2]["sent_uptime_ms"]):
            raise ValueError(f"bad probe sample {n}: {path}")
    return p


def parse_host(path: Path, side: str) -> list[dict]:
    raw = path.read_text()
    blocks = re.findall(r"(?ms)^SAMPLE (\d+) uptime=([\d.]+)\n(.*?)^END_SAMPLE \1\s*$", raw)
    if len(blocks) != raw.count("\nSAMPLE ") + int(raw.startswith("SAMPLE ")):
        raise ValueError(f"incomplete host samples: {path}")
    out = []
    for i,(number,uptime,body) in enumerate(blocks,1):
        if int(number)!=i or "6595 MHz" not in body or "width: 160 MHz" not in body:
            raise ValueError(f"host sample identity or radio drift: {path}:{i}")
        if side=="relay" and "Connected to 02:03:7f:12:dd:df" not in body or \
           side=="root" and "Station 00:03:7f:12:1b:1b" not in body:
            raise ValueError(f"host sample peer drift: {path}:{i}")
        def get(pattern: str):
            m=re.search(pattern,body,re.M)
            return float(m.group(1)) if m else None
        sample={"sequence":i,"uptime_ms":float(uptime)*1000}
        # UTC is a string in these logs; preserve its 1-second resolution.
        utc=re.search(r"^UTC (\S+)",body,re.M)
        sample["utc_s"]=stamp(utc.group(1)) if utc else None
        sample.update(signal=get(r"^\s*signal:\s*(-?\d+) dBm"),
                      tx_mbps=get(r"^\s*tx bitrate:\s*([\d.]+) MBit/s"),
                      rx_mbps=get(r"^\s*rx bitrate:\s*([\d.]+) MBit/s"))
        if side=="root":
            sample.update(tx_packets=get(r"^\s*tx packets:\s*(\d+)"),
                          tx_retries=get(r"^\s*tx retries:\s*(\d+)"),
                          tx_failed=get(r"^\s*tx failed:\s*(\d+)"),
                          tx_bytes=get(r"^\s*tx bytes:\s*(\d+)"),
                          rx_bytes=get(r"^\s*rx bytes:\s*(\d+)"),
                          inactive_ms=get(r"^\s*inactive time:\s*(\d+) ms"))
        else:
            sample.update(tx_packets=get(r"^\s*TX:\s*\d+ bytes \((\d+) packets\)"),
                          rx_packets=get(r"^\s*RX:\s*\d+ bytes \((\d+) packets\)"),
                          tx_bytes=get(r"^\s*TX:\s*(\d+) bytes"),
                          rx_bytes=get(r"^\s*RX:\s*(\d+) bytes"),
                          tx_retries=None,tx_failed=None,inactive_ms=None)
        out.append(sample)
    return out


def covered_at(ms: float, probe: dict) -> bool:
    samples=probe["samples"]
    # Require a full 1-second local probe envelope. All samples have valid
    # replies, so this proves a negative traffic condition at the RF sample.
    near=[s for s in samples if ms-500 <= s["sent_uptime_ms"] <= ms+500]
    return len(near)>=8 and near[0]["sent_uptime_ms"] <= ms-350 and near[-1]["sent_uptime_ms"] >= ms+350


def root_rule_replay(rows: list[dict]) -> dict:
    # Counterfactual on AP-side iw snapshots. This does not replicate the
    # relay's production rule cadence or counter availability contract.
    triggers={"rssi_drop":0,"retry_spike":0,"fail_spike":0,"mcs_collapse":0,"silence":0,"weak_rssi":0}
    eligible=0
    any_alert=0
    prior=None
    ring=[]
    for cur in rows:
        if not all(cur.get(k) is not None for k in ("signal","tx_mbps","tx_packets","tx_retries","tx_failed","inactive_ms")):
            prior=None;ring=[];continue
        if prior is None:
            prior=cur;ring=[cur];continue
        if cur["uptime_ms"]-prior["uptime_ms"]>1000 or cur["tx_packets"]<prior["tx_packets"]:
            prior=cur;ring=[cur];continue
        ring.append(cur);ring=ring[-8:]
        maximum=max(x["tx_mbps"] for x in ring)
        dp=cur["tx_packets"]-prior["tx_packets"]
        fires={"rssi_drop":prior["signal"]-cur["signal"]>12,
               "retry_spike":dp>=10 and (cur["tx_retries"]-prior["tx_retries"])*1000/dp>400,
               "fail_spike":dp>=10 and (cur["tx_failed"]-prior["tx_failed"])*1000/dp>100,
               "mcs_collapse":cur["tx_mbps"] < int(maximum*10)*0.25/10,
               "silence":cur["inactive_ms"]>4000,
               "weak_rssi":cur["signal"]<=-75}
        for key,fired in fires.items(): triggers[key]+=int(fired)
        any_alert+=int(any(fires.values()))
        eligible+=1;prior=cur
    return {"eligible_pairs":eligible,"trigger_rows":triggers,
            "counterfactual_any_alert_rows":any_alert,
            "limitation":"AP-side inactive time and station counters are not relay live rule inputs; no production false-alarm rate follows"}


def aba(raw: Path, labels_output: Path | None = None) -> dict:
    summary=json.loads((raw/"summary.json").read_text())
    if not summary.get("diagnostic_valid") or (raw/"method.json").read_text().find('traffic only')<0:
        raise ValueError("A/B/A campaign not a valid traffic-only diagnostic")
    boots={"root":"f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35","relay":"ca6c9a17-1b59-4e82-9844-dee69d2c5a70"}
    endpoints={"root":("10.98.98.1","10.98.98.2","br-lan","10.255.255.38","10.255.255.39"),
               "relay":("10.98.98.2","10.98.98.1","wmbhsta0","10.255.255.39","10.255.255.38")}
    counts={}
    all_root=[]
    labels=[]
    for side in ("root","relay"):
        host=raw/f"{side}-host-sample.txt"
        rows=parse_host(host,side)
        ep=endpoints[side]
        probes={kind:valid_probe(raw/f"{side}-{kind}.json",ep[0] if kind=="radio" else ep[3],ep[1] if kind=="radio" else ep[4],ep[2] if kind=="radio" else "wantastic0",boots[side]) for kind in ("radio","overlay")}
        probe_shas={kind:sha(raw/f"{side}-{kind}.json") for kind in ("radio","overlay")}
        epoch_anchor=stamp(probes["radio"]["started_at"])-probes["radio"]["started_uptime_ms"]/1000
        if any(r["utc_s"] is None or abs((r["utc_s"]-r["uptime_ms"]/1000)-epoch_anchor)>2 for r in rows):
            raise ValueError(f"{side} host UTC and probe uptime disagree")
        eligible=[r for r in rows if all(covered_at(r["uptime_ms"],p) for p in probes.values())]
        phases={}
        for label,phase in summary["rows"].items():
            matched=[r for r in eligible if r["utc_s"] is not None and phase["start"]+1<=r["utc_s"]<phase["end"]-1]
            phases[label]=len(matched)
            if side=="root": all_root.extend(matched)
            for r in matched:
                names=("signal","tx_mbps","rx_mbps","tx_packets","tx_retries","tx_failed","tx_bytes","rx_bytes","inactive_ms")
                labels.append({"label":"source_bound_radio_and_overlay_traffic_healthy", "side":side,"phase":label,
                               "kernel_boot_id":boots[side],"host_sample_sequence":r["sequence"],"host_uptime_ms":r["uptime_ms"],
                               "host_utc_resolution_ms":1000,"radio_probe_sha256":probe_shas["radio"],
                               "overlay_probe_sha256":probe_shas["overlay"],
                               "feature_values":{k:r.get(k) for k in names},
                               "feature_present":{k:r.get(k) is not None for k in names},
                               "duration_present":False,"survey_present":False})
        counts[side]={"host_sha256":sha(host),"host_samples":len(rows),"negative_probe_aligned_samples":len(eligible),
                      "negative_under_load_by_phase":phases,
                      "feature_presence":{k:sum(r.get(k) is not None for r in eligible) for k in ("signal","tx_mbps","rx_mbps","tx_packets","tx_retries","tx_failed","tx_bytes","rx_bytes","inactive_ms")},
                      "missing_duration":len(eligible),"missing_survey":len(eligible),
                      "radio_probe_sha256":probe_shas["radio"],"overlay_probe_sha256":probe_shas["overlay"]}
    counts["root"]["counterfactual_rule_replay_under_load"]=root_rule_replay(all_root)
    if labels_output is not None:
        with labels_output.open("x") as out:
            for row in labels:
                out.write(json.dumps(row,separators=(",",":"))+"\n")
    return {"campaign":str(raw),"summary_sha256":sha(raw/"summary.json"),"sides":counts,
            "negative_under_load_label_rows":len(labels),
            "observed_live_deterministic_false_alarm_rate":None,
            "v2_classifier_false_alarm_rate":None,
            "limits":["no concurrent relay agent status or V2 shadow trace; 500 ms iw text is a partial feature snapshot",
                      "relay iw link lacks retries, failed, inactive time, durations, survey and availability flags",
                      "root AP iw inactive time is not relay agent status; AP counterfactual is diagnostic only",
                      "zero probe losses establish negatives, not positive recall or model calibration"]}


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--capture",required=True,type=Path)
    p.add_argument("--hour-probe",required=True,type=Path)
    p.add_argument("--aba",required=True,type=Path)
    p.add_argument("--labels-output",type=Path,help="new per-sample A/B/A negative-label JSONL")
    args=p.parse_args()
    root=Path(__file__).resolve().parents[2]
    print(json.dumps({"one_hour":one_hour(root,args.capture,args.hour_probe),"aba":aba(args.aba,args.labels_output)},indent=2))

if __name__=="__main__":
    main()
