"""Reproduce the preregistered external-profile specificity check from archived evidence."""
import bisect
import hashlib
import json
import re
import statistics
import subprocess
import tarfile
import tempfile
from pathlib import Path

from causal_demand import observations
from evaluate import congestion_coverage, congestion_events, congestion_outages, validate_service

ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / "docs/validation/evidence"
CLIENT = EVIDENCE / "t2-ai5-controlled-root-2026-11-30"
AP = EVIDENCE / "t2-ai-real-5g-client-2026-11-30/relay-raw.tar.gz"
MODEL = EVIDENCE / "t2-congestion-third-2026-11-30/frozen.json"
OLDER = EVIDENCE / "t2-congestion-transfer-2026-11-30/congestion.bundle"
PEER = "0e:03:7f:12:41:41"
NAMES = ("causal_logistic", "tuned_load", "traffic_present", "earlier_head", "no_alarm")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def older_scores(rows):
    request = "".join(json.dumps({"features": r["rf"]["features_q8_8"]}) + "\n" for r in rows)
    proc = subprocess.run(["go", "run", "./tools/field-v2-score", str(OLDER)],
                          input=request, text=True, cwd=ROOT, capture_output=True, check=True)
    scores = [int(s) for s in proc.stdout.splitlines()]
    if len(scores) != len(rows):
        raise ValueError("incomplete quantized head replay")
    return scores


def quiet_interval(probes, states, starts, earliest, latest):
    # The entire continuum of possible sample times and 12-second lookaheads
    # must be observed and healthy, including the most recent closed state.
    i = bisect.bisect_right(starts, earliest) - 1
    j = bisect.bisect_right(starts, latest + 12000)
    return (i >= 0 and j > i and all(state is False for state in states[i:j])
            and congestion_coverage(probes, earliest, latest + 12000))


def main():
    model_data = MODEL.read_bytes()
    if sha(model_data) != "3ded9079753455c7e222da1633049d53e1d1fd64964f2a4377adf9127251ad5c":
        raise ValueError("frozen model mismatch")
    model = json.loads(model_data)
    censor = json.loads((CLIENT / "censor.json").read_text())
    service = (CLIENT / "raw/service.jsonl").read_bytes()
    probes = validate_service(service, censor["station_boot_id"], "cawlan5", "198.18.88.5",
                              "198.18.88.4:5202", congestion=True)
    total_attempts = len(probes)
    probes = [p for p in probes if p["uptime_ms"] < censor["analysis_service_stop_uptime_ms"]]
    onsets, states = congestion_events(probes)
    starts = [p["uptime_ms"] for p in probes]
    client_utc_offset = statistics.median(p["unix_ns"] / 1e6 - p["uptime_ms"] for p in probes)
    link = (CLIENT / "raw/link.log").read_text()
    samples = re.findall(r"--- uptime=([\d.]+) utc_s=\d+\n([^\n]+)", link)
    disconnects = [float(t)*1000 for (_,prev),(t,curr) in zip(samples,samples[1:])
                   if prev.startswith("Connected to 06:03:7f:12:46:46") and curr == "Not connected."]
    if len(disconnects) != 2:
        raise ValueError("unexpected independent station disconnect sequence")
    outage_onsets = congestion_outages(probes)
    removed_onsets = [t for t in onsets if any(abs(t-d) <= 2000 for d in disconnects) and
                      any(0 <= t-o <= 1500 for o in outage_onsets)]
    independent = sorted(set(onsets) - set(removed_onsets))
    report = dict(model_sha256=sha(model_data), earlier_head_sha256=sha(OLDER.read_bytes()),
                  archive_sha256=sha(AP.read_bytes()), service_sha256=sha(service), probes=len(probes), total_probes=total_attempts,
                  rolling_onsets_client_uptime_ms=onsets, outage_onsets_client_uptime_ms=outage_onsets,
                  sampled_disconnects_client_uptime_ms=disconnects, nonremoval_onsets=independent,
                  clock_sensitivity_ms=2000, per_segment=[], counters={name:0 for name in NAMES})
    total_quiet = total_positive = total_censored = 0
    with tarfile.open(AP) as tar, tempfile.TemporaryDirectory() as tmp:
        def member(name):
            return tar.extractfile(name).read()
        ap_boot = member("ca-ai-csa/boot-id").decode().strip()
        markers = {name:float(up)*1000 for _,up,name in
                   (line.split() for line in member("ca-ai-fade/events.tsv").decode().splitlines())}
        for n, iface in enumerate(("capmdpabmph1", "capmhonlilo1"), 1):
            raw = member(f"ca-ai-fade/s{n}.jsonl")
            rows = [json.loads(line) for line in raw.splitlines()]
            ap_log = member("camesh-ai5/ap.log" if n==1 else "camesh-ai5/ap-2.log").decode()
            if (f"iface={iface} width_mhz=80" not in ap_log or
                f"iface={iface} bssid=06:03:7f:12:46:46 frequency=5745" not in ap_log or
                any(r["kernel_boot_id"] != ap_boot or r["interface"] != iface or r["rf"]["peer"] != PEER
                    or r["rf"]["radio"] != 2 or r["ifindex"] != rows[0]["ifindex"] for r in rows)):
                raise ValueError("unexpected AP profile or generation")
            path = Path(tmp)/"rf.jsonl"
            path.write_bytes(raw)
            vectors = observations(path, iface, PEER, require_retry_counter=True)
            previous = older_scores(rows)
            segment = dict(segment=n, iface=iface, ifindex=rows[0]["ifindex"], raw_sha256=sha(raw),
                           raw=len(rows), compatible=len(vectors), clock_offset_reference="client_uptime_minus_AP_uptime",
                           observed_rx_bytes_delta=rows[-1]["rx_bytes"]-rows[0]["rx_bytes"], rows=[])
            # A successful client request sent before the first observed disconnect
            # crossed this generation before it was confirmed absent. The observed
            # disconnect followed AP teardown. These causal brackets are conditional
            # on matching the two independently logged, ordered AP shutdowns.
            disc = disconnects[n-1]
            last_request = max(p["uptime_ms"] for p in probes if p["uptime_ms"] < disc and p["echo_ok"])
            stop = markers[f"stop_marker_{n}"]
            absent = markers[f"ap_absent_{n}"]
            segment["matched_clock_bracket_ms"] = [last_request-absent-20, disc-stop+20]
            early,late = segment["matched_clock_bracket_ms"]
            for r,old in zip(rows,previous):
                rf = r["rf"]
                seq = rf["trace_sequence"]
                if seq not in vectors:
                    continue
                x,demand = vectors[seq]
                value = model["intercept"] + sum(c*v for c,v in zip(model["coefficients"],x))
                choices = (value>=model["threshold"], demand>=model["load_threshold"], demand>0,old>0,False)
                warnings = dict(zip(NAMES,choices))
                ap_t = r["uptime_ms"]
                nominal = rf["unix_ms"]-client_utc_offset
                # Include every offset in the preregistered UTC band plus the
                # independent episode bracket, widened for clock quantization.
                lo,hi = min(nominal-2000,ap_t+early), max(nominal+2000,ap_t+late)
                outcome = "censored"
                if ap_t+12000 < stop and hi+12000 < censor["analysis_service_stop_uptime_ms"]:
                    positives = [e for e in independent if 2000 <= e-hi and e-lo <= 10000
                                 and congestion_coverage(probes,lo,e)]
                    if positives:
                        outcome = "positive"
                        total_positive += 1
                    elif quiet_interval(probes,states,starts,lo,hi):
                        outcome = "quiet"
                        total_quiet += 1
                        for name in NAMES:
                            report["counters"][name] += int(warnings[name])
                if outcome == "censored":
                    total_censored += 1
                segment["rows"].append(dict(seq=seq,score=value,byte_demand_q8=demand,decisions=warnings,outcome=outcome))
            report["per_segment"].append(segment)
    report.update(quiet=total_quiet,positive=total_positive,censored=total_censored)
    print(json.dumps(report,indent=2))


if __name__ == "__main__":
    main()
