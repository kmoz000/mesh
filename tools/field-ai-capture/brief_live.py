#!/usr/bin/env python3
"""One bounded, read-only relay RF/status capture during router TCP load.

Requires WMESH_SSH_PASSWORD. Device changes are limited to temporary binaries
and output in one unique /tmp directory; no daemon, radio or route is changed.
"""
from __future__ import annotations

import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time

BASE=Path(__file__).resolve().parents[2]
ROOT="10.255.255.38"
RELAY="10.255.255.39"
BOOTS={ROOT:"f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35",RELAY:"ca6c9a17-1b59-4e82-9844-dee69d2c5a70"}
DAEMON_SHA="921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647"
STAMP=dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
OUT=BASE/"build"/"ai-live-brief"/STAMP
REMOTE=f"/tmp/wmesh-ai-brief-{STAMP}"
SSH_OPTS=["-o","PreferredAuthentications=password","-o","PubkeyAuthentication=no","-o","HostKeyAlgorithms=+ssh-rsa","-o","PubkeyAcceptedAlgorithms=+ssh-rsa","-o","ConnectTimeout=5","-o","StrictHostKeyChecking=accept-new"]

def run(argv:list[str], *, input_bytes:bytes|None=None, timeout:int=20) -> bytes:
    env=os.environ.copy()
    env["SSHPASS"]=env["WMESH_SSH_PASSWORD"]
    p=subprocess.run(argv,input=input_bytes,stdout=subprocess.PIPE,stderr=subprocess.PIPE,env=env,timeout=timeout)
    if p.returncode:
        raise RuntimeError(f"command failed {p.returncode}: {argv[0:3]}: {p.stderr[-400:].decode(errors='replace')}")
    return p.stdout

def ssh(host:str, command:str, *, input_bytes:bytes|None=None, timeout:int=20) -> bytes:
    return run(["sshpass","-e","ssh",*SSH_OPTS,f"root@{host}",command],input_bytes=input_bytes,timeout=timeout)

def sha(data:bytes) -> str:
    return hashlib.sha256(data).hexdigest()

def preflight() -> dict:
    result={}
    for host in (ROOT,RELAY):
        command=("cat /proc/sys/kernel/random/boot_id; sha256sum /usr/sbin/wmeshd; "
                 + ("ip -4 route get 10.98.98.2 from 10.98.98.1; netstat -ltn | grep ':5201 '" if host==ROOT else
                    "ip -4 route get 10.98.98.1 from 10.98.98.2; wpa_cli -i wmbhsta0 status | grep -E 'bssid=|wpa_state='; cat /tmp/wmesh-status.json"))
        raw=ssh(host,command).decode()
        if BOOTS[host] not in raw or DAEMON_SHA not in raw:
            raise RuntimeError(f"{host}: boot or daemon drift")
        if host==ROOT:
            if "from 10.98.98.1 dev br-lan" not in raw or ":5201" not in raw:
                raise RuntimeError("root route or iperf server unavailable")
        else:
            if "from 10.98.98.2 dev wmbhsta0" not in raw or "bssid=02:03:7f:12:dd:df" not in raw or "wpa_state=COMPLETED" not in raw:
                raise RuntimeError("relay backhaul or association drift")
            status=json.loads(raw[raw.index('{'):])
            agent_boot=status.get("boot")
            if status.get("role")!="agent" or not isinstance(agent_boot,str) or len(agent_boot)!=16 or len(status.get("link_telemetry",[]))!=1:
                raise RuntimeError("relay agent status identity or link drift")
        result["root" if host==ROOT else "relay"]={"boot":BOOTS[host],"daemon_sha256":DAEMON_SHA}
        if host==ROOT:
            result["root"].update(route="10.98.98.2 from 10.98.98.1 dev br-lan",iperf_listener_port=5201)
        else:
            result["relay"].update(agent_boot=agent_boot,bssid="02:03:7f:12:dd:df",
                                   wpa_state="COMPLETED",route="10.98.98.1 from 10.98.98.2 dev wmbhsta0")
    return result

def main() -> int:
    if not os.environ.get("WMESH_SSH_PASSWORD"):
        raise RuntimeError("WMESH_SSH_PASSWORD must be set")
    OUT.mkdir(parents=True)
    report={"stamp":STAMP,"remote_tmpfs":REMOTE,"read_only_to_network_configuration":True,
            "capture_duration_s":60,"probe_interval_ms":100,"traffic_duration_s":15}
    staged=False
    try:
        report["preflight"]=preflight()
        built={}
        for name,package in (("field-ai-capture","./tools/field-ai-capture"),("t2-probe","./tools/t2-probe")):
            path=OUT/name
            env=os.environ.copy();env.update(CGO_ENABLED="0",GOOS="linux",GOARCH="arm64")
            subprocess.run(["go","build","-trimpath","-ldflags=-s -w","-o",str(path),package],cwd=BASE,env=env,check=True,timeout=60)
            built[name]=path.read_bytes()
        report["binary_sha256"]={name:sha(data) for name,data in built.items()}
        ssh(RELAY,f"mkdir -m 700 {REMOTE}")
        staged=True
        for name,data in built.items():
            ssh(RELAY,f"cat > {REMOTE}/{name} && chmod 700 {REMOTE}/{name}",input_bytes=data,timeout=30)
            actual=ssh(RELAY,f"sha256sum {REMOTE}/{name}").decode().split()[0]
            if actual!=sha(data): raise RuntimeError(f"remote {name} SHA mismatch")
        ssh(RELAY,f"start-stop-daemon -S -b -m -p {REMOTE}/capture.pid -x {REMOTE}/field-ai-capture -- -role agent -status /tmp/wmesh-status.json -interval 2s -duration 60s -max-bytes 4194304 -output {REMOTE}/capture.jsonl")
        ssh(RELAY,f"start-stop-daemon -S -b -m -p {REMOTE}/probe.pid -x {REMOTE}/t2-probe -- -source 10.98.98.2 -target 10.98.98.1 -interface wmbhsta0 -interval 100ms -duration 60s -wait 1s -output {REMOTE}/probe.json")
        report["started_at"]=dt.datetime.now(dt.timezone.utc).isoformat()
        time.sleep(5)
        ssh(RELAY,f"test -s {REMOTE}/capture.pid && kill -0 $(cat {REMOTE}/capture.pid) && test -s {REMOTE}/probe.pid && kill -0 $(cat {REMOTE}/probe.pid)")
        report["traffic_started_at"]=dt.datetime.now(dt.timezone.utc).isoformat()
        traffic=ssh(RELAY,"iperf3 -c 10.98.98.1 -B 10.98.98.2 -p 5201 -P 2 -t 15 -J",timeout=30)
        (OUT/"traffic.json").write_bytes(traffic)
        if json.loads(traffic).get("error"): raise RuntimeError("iperf3 reported error")
        report["traffic_finished_at"]=dt.datetime.now(dt.timezone.utc).isoformat()
        # The remote tools terminate themselves after 60 seconds. The extra
        # interval covers final probe wait and capture flush before collection.
        time.sleep(45)
        for name in ("capture.jsonl","probe.json"):
            data=ssh(RELAY,f"cat {REMOTE}/{name}",timeout=30)
            if not data: raise RuntimeError(f"missing {name}")
            (OUT/name).write_bytes(data)
        report["postflight"]=preflight()
        if report["postflight"]["relay"]["agent_boot"]!=report["preflight"]["relay"]["agent_boot"]:
            raise RuntimeError("relay agent restarted during capture")
        lines=(OUT/"capture.jsonl").read_text().splitlines()
        probe=json.loads((OUT/"probe.json").read_text())
        if len(lines)!=31 or probe.get("sent")!=600 or probe.get("timing_valid") is not True or probe.get("source")!="10.98.98.2" or probe.get("interface")!="wmbhsta0" or probe.get("boot_id")!=BOOTS[RELAY]:
            raise RuntimeError("capture/probe completion or identity failed")
        statuses=[json.loads(line) for line in lines[1:]]
        report["capture_rows"]=len(statuses)
        report["probe_summary"]={k:probe.get(k) for k in ("sent","transmitted","received","lost","scheduler_misses","timing_valid","max_send_lateness_ms")}
        report["status_flags"]={k:sum(any(x.get(k) for x in r.get("status",{}).get("links",[])) for r in statuses) for k in ("anomaly","degrading")}
        report["telemetry_presence"]={k:sum(any(x.get(k) is True for x in r.get("status",{}).get("link_telemetry",[])) for r in statuses) for k in ("tx_rate_available","rx_rate_available","tx_packets_available","tx_retries_available","tx_failed_available","tx_bytes_available","rx_bytes_available","tx_duration_available","rx_duration_available")}
        report["raw_sha256"]={name:sha((OUT/name).read_bytes()) for name in ("capture.jsonl","probe.json","traffic.json")}
        report["completed"]=True
        return 0
    except Exception as exc:
        report["error"]=f"{type(exc).__name__}: {exc}"
        return 1
    finally:
        if staged:
            try:
                ssh(RELAY,f"for p in capture probe; do if test -s {REMOTE}/$p.pid; then pid=$(cat {REMOTE}/$p.pid); if test -r /proc/$pid/cmdline && tr '\\000' ' ' < /proc/$pid/cmdline | grep -Fq {REMOTE}/$p; then kill $pid 2>/dev/null || true; fi; fi; done; rm -rf {REMOTE}")
                report["cleanup"]="remote trial directory removed"
            except Exception as exc:
                report["cleanup_error"]=str(exc)
        (OUT/"report.json").write_text(json.dumps(report,indent=2)+"\n")
        print(OUT)

if __name__=="__main__":
    sys.exit(main())
