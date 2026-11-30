#!/usr/bin/env python3
"""Coordinate an already privately staged, bounded T2 association trial."""
import argparse
import re
import shlex
import subprocess
import time

STA = "/tmp/camesh-split-wds-join"
AP = "/tmp/camesh-split-wds-ap"
CSAS = ["/tmp/camesh-relay-24ghz-csa", "/tmp/camesh-relay-5ghz-csa"]
MAC = re.compile(r"(?:[0-9a-f]{2}:){5}[0-9a-f]{2}")


def remote(config, alias, command, timeout=20):
    ssh = ["ssh", "-F", config, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
           "-o", "ProxyCommand=false", "--", alias, command]
    p = subprocess.run(ssh, timeout=timeout, capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(f"{alias}: rc={p.returncode}, {p.stderr.strip()} {p.stdout.strip()}")
    return p.stdout.strip()


def wait_for(read, seconds):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        result = read()
        if result:
            return result
        time.sleep(.25)
    raise TimeoutError("fixture did not reach the required state")


def published(ssh, stage, name):
    return ssh(f"cd {stage} || exit 1; test ! -e stop && test ! -e restored || exit 1; "
               f"if test -f {name}; then cat {name}; fi")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("-F", required=True, dest="config")
    p.add_argument("--staged-nsenter", action="store_true",
                   help="use the verified private nsenter executable in each role's stage")
    p.add_argument("--front-pair", action="store_true", help="bounded DOWN-only AP pair admission on the joined 5 GHz station PHY")
    p.add_argument("station")
    p.add_argument("ap")
    args = p.parse_args()
    if args.station == args.ap:
        raise ValueError("station and AP must be distinct")
    def runner(alias, stage):
        prefix = ""
        if args.staged_nsenter:
            helper = stage + "/nsenter"
            prefix = (f"test ! -L {stage} && test \"$(stat -c '%u:%a' {stage})\" = 0:700 && "
                      f"test -f {helper} && test ! -L {helper} && "
                      f"test \"$(stat -c '%u:%a' {helper})\" = 0:700 || exit 1; "
                      f"export PATH={stage}:/usr/sbin:/usr/bin:/sbin:/bin; ")
        return lambda cmd: remote(args.config, alias, prefix + cmd)
    sta = runner(args.station, STA)
    ap = runner(args.ap, AP)
    # Transfer and caller-owned cleanup are separate; this command mutates only
    # a freshly staged campaign whose local guards claim their own resources.
    for run, path in [(sta, STA), (ap, AP)] + [(ap, path) for path in CSAS]:
        run(f"test -d {path} && test -x {path}/guard && test ! -e {path}/run && "
            f"test ! -e {path}/state && test ! -e {path}/trial && test ! -e {path}/stop")
    sta(f"sh {STA}/guard check")
    started_csa = []
    sta_started = ap_started = False
    try:
        sta_started = True
        sta(f"sh {STA}/guard start")
        wait_for(lambda: published(sta, STA, "pair-ready"), 15)
        for path in CSAS:
            # The guard receives the authenticated SSH_CONNECTION and owns a
            # separate router-local watchdog even if the host disappears.
            command = f"sh {path}/guard start 75; rc=$?; echo $rc > {path}/finished"
            ap(f"umask 077; nohup sh -c {shlex.quote(command)} </dev/null >{path}/campaign.log 2>&1 &")
            started_csa.append(path)
        def aligned():
            return ap(" && ".join(
                f"test -f {path}/trial/sent && test ! -e {path}/trial/closing"
                for path in CSAS
            ) + " && iw dev ath0 info | grep -Fq '(2417 MHz)' && "
                "iw dev ath1 info | grep -Fq '(5745 MHz)' && echo aligned || true")
        wait_for(aligned, 15)
        ap_started = True
        ap(f"sh {AP}/guard start")
        snapshot = wait_for(lambda: published(ap, AP, "ready"), 19)
        entries = dict(line.split("=", 1) for line in snapshot.splitlines())
        targets = [entries["bssid"], entries["five_bssid"]]
        if targets[0] == targets[1] or not all(MAC.fullmatch(v) for v in targets):
            raise ValueError("invalid peer BSSIDs")
        measured = time.monotonic()
        left = int(ap(f"cd {AP} && test ! -e stop && test ! -e state/closing && "
                      "echo $(( $(cat state/deadline) - $(cut -d. -f1 /proc/uptime) ))"))
        # This round trip establishes a conservative local grant, without
        # comparing clocks across routers. Refuse a slow delivery before use.
        grant = min(27, int(left - (time.monotonic() - measured)) - 9)
        if grant < 16:
            raise TimeoutError("too little overlap in the two guarded windows")
        # Fetch the station's own monotonic time BEFORE issuing the grant. A
        # delayed SSH request can only consume time, never extend the grant.
        local = int(sta("cut -d. -f1 /proc/uptime"))
        spent = int(time.monotonic() - measured + 1)
        deadline = local + grant - spent
        sta(f"cd {STA} && test ! -f join && test ! -f stop && test -f pair-ready && "
            f"umask 077 && printf '%s %s %d\\n' {targets[0]} {targets[1]} {deadline} "
            "> grant.pending && mv grant.pending join")
        def forwarding():
            live = ap(f"cd {AP} && test ! -e stop && test ! -e state/closing && cat ready")
            if live != snapshot:
                raise RuntimeError("AP ownership changed during association")
            return published(sta, STA, "local-service")
        result = wait_for(forwarding, min(grant-4, 18))
        macs = result.split()
        if len(macs) != 4 or len(set(macs)) != 4 or not all(MAC.fullmatch(v) for v in macs):
            raise ValueError("invalid or repeated station/forwarded source")
        if args.front_pair:
            sta(f"cd {STA} && test -x cameshd && test -x front && "
                f"nohup sh {STA}/guard front-start </dev/null >{STA}/run/front.log 2>&1 &")
            wait_for(lambda: published(sta, STA, "run/front-active"), 5)
        proof = ap(f"sh {AP}/guard verify " + " ".join(macs))
        if "split_upstream_forwarding=verified" not in proof.splitlines():
            raise RuntimeError("missing independent AP forwarding proof")
        if args.front_pair:
            print(sta(f"sh {STA}/guard front-check"), flush=True)
            sta(f"touch {STA}/run/front-stop")
            if wait_for(lambda: sta(f"test ! -f {STA}/run/front-done || cat {STA}/run/front-done"), 4) != "0":
                raise RuntimeError("front pair did not exit cleanly")
        print(proof, flush=True)
    finally:
        failures = []
        if sta_started:
            try:
                sta(f"sh {STA}/guard stop")
                wait_for(lambda: sta(f"test ! -f {STA}/restored || echo station_restored"), 18)
            except (RuntimeError, TimeoutError, subprocess.TimeoutExpired) as e:
                failures.append(str(e))
        if ap_started:
            try:
                ap(f"sh {AP}/guard stop")
                wait_for(lambda: ap(f"test ! -f {AP}/restored || echo ap_restored"), 32)
            except (RuntimeError, TimeoutError, subprocess.TimeoutExpired) as e:
                failures.append(str(e))
        for path in started_csa:
            try:
                def restored():
                    return ap(f"if test -f {path}/finished; then test ! -e {path}/trial/sent || "
                              f"test -f {path}/trial/restored || exit 1; echo csa_done; fi")
                wait_for(restored, 185)
            except (RuntimeError, TimeoutError, subprocess.TimeoutExpired) as e:
                failures.append(str(e))
        if failures:
            raise RuntimeError("guard restoration requires readback: " + " | ".join(failures))


if __name__ == "__main__":
    main()
