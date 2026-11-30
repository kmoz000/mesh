"""Ten numbered, nonreplaceable trials of the frozen T2 hold-deadline build."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import time

import bundle
import lease
from verdict import evaluate

def save(path, obj):
    pending=path.with_suffix(".new")
    pending.write_text(json.dumps(obj,indent=2)+"\n")
    pending.replace(path)

def wifi_session():
    cmd='set -eu; set -- $SSH_CONNECTION; test "$1,$3,$4" = 10.98.98.1,10.98.98.2,22; ip -4 route get "$1" from "$3" | grep "dev wmbhsta0"; cat /proc/sys/kernel/random/boot_id'
    return subprocess.check_output(["ssh","-S","/tmp/ca-rc7-carrier-wifi39","-o","BatchMode=yes","-o","ConnectTimeout=5","root@10.98.98.2",cmd],text=True,timeout=12)

def baseline(n):
    # Verify forwarding and both control paths outside the fixture. The full
    # private address, neighbor and owner checks also run in the role guards.
    guard = "test ! -e /tmp/ca-service-wired-"+n+"; "
    if n=="38":
        checks='test ! -e /var/run/netns/wr3svc; for ns in wr3gw wr3air; do test ! -e /var/run/netns/$ns; done; cat /sys/class/net/wmbh0/ifindex; ping -I 10.98.98.1 -c2 -W2 10.98.98.2 | grep "2 packets received"'
    else:
        checks='test ! -e /tmp/ca-eth-rc7-flow-guard; test ! -e /sys/class/net/wr3v; test ! -e /sys/class/net/wr3ctrl; ip -4 route get 192.168.24.250 | grep "dev eth0"; ssdk_sh port linkstatus get 1 | grep -F "[Status]:ENABLE"; ping -I 10.98.98.2 -c2 -W2 10.98.98.1 | grep "2 packets received"'
    return bundle.remote(n,guard+'test "$(cat /sys/class/net/eth0/carrier)" = 1; '+checks)

def trial_run(root,index,diagnostic=False,wake_abba=False):
    trial=root/f"trial-{index:02}"
    trial.mkdir()
    port=(53123 if diagnostic else 53117)+index
    verified_identity={}
    for n in bundle.HOSTS:
        verified_identity[n]=bundle.identity(n)
        if verified_identity[n]!=json.loads((root/("cache-"+n+".json")).read_text())["identity"]:
            raise RuntimeError("device identity drift before trial "+n)
        (trial/("baseline-"+n)).write_text(baseline(n))
    (trial/"wifi-session").write_text(wifi_session())
    monitor=subprocess.Popen([sys.executable,str(bundle.TOOLS/"management.py"),str(trial/"mgmt"),"180"])
    try:
        for _ in range(40):
            m=trial/"mgmt/wifi-ssh.jsonl"
            if m.exists() and '"rc": 0' in m.read_text():break
            if monitor.poll() is not None:raise RuntimeError("management witness ended")
            time.sleep(.25)
        else:raise RuntimeError("management witness did not start")
        with (trial/"fixture.log").open("x") as log:
            result=subprocess.run([sys.executable,str(bundle.TOOLS/"trial.py"),str(trial),str(port)]+(["--diagnostic"] if diagnostic else [])+(["--wake-abba"] if wake_abba else []),
                                  stdout=log,stderr=subprocess.STDOUT,timeout=230)
    finally:
        (trial/"mgmt").mkdir(exist_ok=True)
        (trial/"mgmt/stop-probes").touch()
        monitor.wait(timeout=15)
    post={}
    for n in bundle.HOSTS:
        post[n]=baseline(n)
        if bundle.identity(n)!=verified_identity[n]:
            raise RuntimeError("device identity drift after fault "+n)
    save(trial/"post.json",post)
    if result.returncode:raise RuntimeError("fixture failed; see fixture.log")
    with (trial/"summary.json").open("x") as f:
        subprocess.run([sys.executable,str(bundle.TOOLS/"measure.py"),str(trial),str(port)],stdout=f,check=True)
    verdict=evaluate(trial,json.loads((trial/"summary.json").read_text()),port)
    save(trial/"verdict.json",verdict)
    return verdict

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("output",type=Path)
    p.add_argument("--reset-diagnostic",action="store_true",help="New three-slot series with passive wired reset witnesses")
    p.add_argument("--lease",type=Path,required=True)
    p.add_argument("--candidate",type=Path,required=True)
    p.add_argument("--stream",type=Path,required=True)
    args=p.parse_args()
    elf=args.candidate.read_bytes(); stream=args.stream.read_bytes()
    if bundle.sha(elf)!=bundle.ELF_SHA or bundle.sha(stream)!=bundle.STREAM_SHA:
        raise SystemExit("frozen executable digest mismatch")
    os.umask(0o077)
    root=args.output.resolve()
    root.mkdir(mode=0o700,exist_ok=False)
    rows=[dict(trial=i,source_port=(53123 if args.reset_diagnostic else 53117)+i,status="not_run") for i in range(1,4 if args.reset_diagnostic else 11)]
    def ledger():save(root/"ledger.json",rows)
    ledger()
    try:
        receipt=json.loads(args.lease.read_text())
        lease.check(receipt)
        wifi_session()
        for n in bundle.HOSTS:
            baseline(n);bundle.create(n,elf,stream,root)
        for row in rows:
            row["status"]="started"; ledger()
            try:
                row["lease"]=lease.check(receipt).strip()
                verdict=trial_run(root,row["trial"],args.reset_diagnostic);row.update(verdict)
                row["status"]="pass" if verdict["all_gates"] else "measured_failure"
                ledger()
                if not verdict["verified"]:
                    break
            except Exception as e:
                row.update(status="incomplete",error=str(e))
                ledger()
                break
    finally:
        errors=[]
        for n in bundle.HOSTS:
            receipt=root/("cache-"+n+".json")
            if receipt.exists():
                try:bundle.remove(n,json.loads(receipt.read_text()))
                except Exception as e:errors.append(f"{n}: {e}")
        save(root/"cache-cleanup.json",errors)
        if errors:raise SystemExit("cache cleanup requires inspection")
    # Keep all ten planned slots, including censored/unattempted slots.
    return 0 if all(row["status"] in ("pass","measured_failure") and row["verified"] for row in rows) else 1

if __name__=="__main__":
    sys.exit(main())
