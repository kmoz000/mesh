#!/usr/bin/env python3
"""Guarded two-T2 cameshd rollout. Dry-run by default; requires exact CI artifact."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import importlib.util
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import tarfile
import tempfile
import time


HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("package_gate", HERE / "t2-cameshd-rollout-preflight.py")
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)
OLD_BINARY = "921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647"
OLD_SERVICE = "a3f0ce8e57ea63b843c9f94b72d7e7f8a5389354008509550e8b0486c96e35f1"
OLD_CONFIG = {
    "root": "59e9b2e64d237c167b34d3267c8c6f12ea889db7d8acab631739a7302b25d1c1",
    "relay": "c35691bb8442673e24993cf094a201d13df31c2f8dac2ae2106518431fe37711",
}
OLD_ROOT_AP_SERVICE = "c8c700962939c961bdaf4a7584865f794e9e6f19a8ee3c5ebf9b0e04357aaf1c"
OLD_ROOT_AP_HELPER = "b787b8978f3cd4103803c1f980500efc9932d8e5a998f7011ff39e2ede74af90"
NODES = {"root": "10.255.255.38", "relay": "10.255.255.39"}
SSH_OPTS = ["-o", "NumberOfPasswordPrompts=1", "-o", "ConnectTimeout=5",
            "-o", "StrictHostKeyChecking=accept-new", "-o", "HostKeyAlgorithms=+ssh-rsa",
            "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
            "-o", "KexAlgorithms=+diffie-hellman-group14-sha1"]


def run(argv, *, timeout=20, check=True):
    p = subprocess.run(argv, text=True, capture_output=True, timeout=timeout)
    if check and p.returncode:
        raise RuntimeError(f"command failed ({p.returncode}): {argv[0]}: {p.stderr.strip()}")
    return p


def ssh(role, command, *, timeout=20):
    prefix = ["sshpass", "-e"] if os.environ.get("SSHPASS") else []
    return run(prefix + ["ssh", *SSH_OPTS, f"root@{NODES[role]}", command], timeout=timeout).stdout.strip()


def scp(role, source, target):
    prefix = ["sshpass", "-e"] if os.environ.get("SSHPASS") else []
    run(prefix + ["scp", "-O", *SSH_OPTS, str(source), f"root@{NODES[role]}:{target}"], timeout=30)


def snapshot(role, expected_service=OLD_SERVICE):
    command = "sha256sum /usr/sbin/wmeshd /etc/init.d/wmeshd /etc/config/wmesh; df -k /overlay | tail -1; cat /proc/sys/kernel/random/boot_id; ip -4 route get 192.168.24.1"
    lines = ssh(role, command).splitlines()
    if len(lines) < 6:
        raise RuntimeError(f"{role}: incomplete preflight readback")
    hashes = [line.split()[0] for line in lines[:3]]
    if hashes != [OLD_BINARY, expected_service, OLD_CONFIG[role]]:
        raise RuntimeError(f"{role}: installed binary/service/config hash drift: {hashes}")
    free = int(lines[3].split()[3])
    boot = lines[4]
    if not re.fullmatch(r"[0-9a-f-]{36}", boot):
        raise RuntimeError(f"{role}: invalid boot ID")
    if "eth0" not in lines[5]:
        raise RuntimeError(f"{role}: management default route drift")
    return free, boot


def radio_state(role):
    if role == "relay":
        output = ssh(role, "wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status; ip -4 route get 192.168.200.1")
        if "wpa_state=COMPLETED" not in output or "wmbhsta0" not in output.splitlines()[-1]:
            raise RuntimeError("relay STA association or radio route changed")
    else:
        output = ssh(role, "test -f /tmp/run/wmeshd-root-ap/owner && ps | grep '[h]ostapd /tmp/run/wmeshd-root-ap/hostapd.conf' && brctl show br-lan && ip -4 route get 192.168.200.2")
        if "wmbh0" not in output or "br-lan" not in output.splitlines()[-1]:
            raise RuntimeError("root AP authorization or radio route changed")
    return output.splitlines()[-1]


def baseline_daemon(role):
    output = ssh(role, "set -e; pids=$(pidof wmeshd); test \"$(echo \"$pids\" | wc -w)\" -eq 1; test \"$(readlink /proc/$pids/exe)\" = /usr/sbin/wmeshd; ! pidof cameshd >/dev/null 2>&1; /etc/init.d/wmeshd status >/dev/null; if test -f /etc/init.d/wmeshd-root-ap; then sha256sum /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap; fi; echo daemon_baseline_ok")
    lines = output.splitlines()
    if not lines or lines[-1] != "daemon_baseline_ok":
        raise RuntimeError(f"{role}: old daemon status or executable drift")
    if role == "root":
        if len(lines) != 3 or [line.split()[0] for line in lines[:2]] != [OLD_ROOT_AP_SERVICE, OLD_ROOT_AP_HELPER]:
            raise RuntimeError("root AP service/helper hash drift")
    elif len(lines) != 1:
        raise RuntimeError("relay unexpectedly has root AP service")


def guard(role, action, token, *args):
    safe = [action, role, token, *args]
    if any(not re.fullmatch(r"[A-Za-z0-9_.-]+", s) for s in safe):
        raise ValueError("unsafe guard argument")
    return ssh(role, "sh /root/t2-cameshd-rollout-guard.sh " + " ".join(safe), timeout=25)


def prestage_gate(role):
    lines = ssh(role, "test ! -e /etc/cameshd-rollout.active && test ! -L /etc/cameshd-rollout.active && test ! -e /usr/sbin/cameshd && test ! -L /usr/sbin/cameshd && for f in /root/t2-cameshd-rollout-guard.sh /etc/init.d/cameshd-rollout-rollback; do if test -e \"$f\"; then test -f \"$f\" && test ! -L \"$f\" && sha256sum \"$f\"; else test ! -L \"$f\" && echo absent \"$f\"; fi; done")
    expected = (gate.sha256((HERE / "t2-cameshd-rollout-guard.sh").read_bytes()),
                gate.sha256((HERE / "t2-cameshd-rollout-boot.sh").read_bytes()))
    result = []
    for line, digest in zip(lines.splitlines(), expected):
        if line.startswith("absent "):
            result.append(False)
        elif line.split()[0] == digest:
            result.append(True)
        else:
            raise RuntimeError(f"{role}: existing rollback tool differs from exact candidate")
    if len(result) != 2:
        raise RuntimeError(f"{role}: incomplete rollback tool identity gate")
    return result


def stage(role, token, work, existing):
    remote = f"/tmp/cameshd-rollout-{token}"
    ssh(role, f"mkdir -p {remote}/bin {remote}/files/etc/init.d")
    scp(role, work / "bin/cameshd", remote + "/bin/cameshd")
    scp(role, work / "bin/cameshd-guard-exec", remote + "/bin/cameshd-guard-exec")
    scp(role, work / "files/etc/init.d/wmeshd", remote + "/files/etc/init.d/wmeshd")
    if not existing[0]:
        scp(role, HERE / "t2-cameshd-rollout-guard.sh", "/tmp/t2-cameshd-rollout-guard.sh")
        ssh(role, "test ! -e /etc/cameshd-rollout.active && test ! -e /root/t2-cameshd-rollout-guard.sh && cp /tmp/t2-cameshd-rollout-guard.sh /root/t2-cameshd-rollout-guard.sh && chmod 700 /root/t2-cameshd-rollout-guard.sh")
    if not existing[1]:
        scp(role, HERE / "t2-cameshd-rollout-boot.sh", "/tmp/t2-cameshd-rollout-boot.sh")
        ssh(role, "test ! -e /etc/cameshd-rollout.active && test ! -e /etc/init.d/cameshd-rollout-rollback && cp /tmp/t2-cameshd-rollout-boot.sh /etc/init.d/cameshd-rollout-rollback && chmod 755 /etc/init.d/cameshd-rollout-rollback")
    ssh(role, "test ! -e /etc/cameshd-rollout.active && /etc/init.d/cameshd-rollout-rollback enable && sync")
    if prestage_gate(role) != [True, True]:
        raise RuntimeError(f"{role}: staged rollback tools did not match exact digests")


def wait_watch(role, token):
    for _ in range(30):
        if ssh(role, f"test -f /root/cameshd-rollout-{token}/watch.ready && echo ready") == "ready":
            return
        time.sleep(.1)
    raise RuntimeError(f"{role}: detached watch did not report ready")


def radio_probe(role):
    source, destination = (("br-lan", "192.168.200.2") if role == "root"
                           else ("wmbhsta0", "192.168.200.1"))
    output = ssh(role, f"ping -I {source} -i 0.1 -c 600 -W 1 {destination}", timeout=85)
    summary = next((line for line in output.splitlines() if "packets transmitted" in line), "")
    if not re.search(r"600 packets transmitted, 600 (?:packets )?received", summary):
        raise RuntimeError(f"{role}: 100ms probe failed: {summary}")
    return summary


def management_probe(stop, errors):
    while not stop.is_set():
        for role, host in NODES.items():
            try:
                with socket.create_connection((host, 22), timeout=2):
                    pass
            except OSError as exc:
                errors.append(f"{role}: {exc}")
        stop.wait(.5)


def trial(role, work, manifest, archive, commit):
    from threading import Event, Thread
    token = secrets.token_hex(8)
    free, boot = snapshot(role)
    report = gate.inspect(archive, commit, manifest["archive_sha256"], free)
    if not report["go"]:
        raise RuntimeError(f"{role}: only {free} KiB free; need {report['minimum_free_kib']}")
    print(f"{role}: boot={boot} overlay_free_kib={free} token={token}", flush=True)
    baseline_daemon(role)
    print(f"{role}: radio_route={radio_state(role)}", flush=True)
    existing = prestage_gate(role)
    stage(role, token, work, existing)
    guard(role, "preflight", token)
    armed = False
    stop = monitor = pool = None
    try:
        armed = True
        print(f"{role}: {guard(role, 'arm', token, '240', OLD_BINARY)}", flush=True)
        wait_watch(role, token)
        stop, errors = Event(), []
        monitor = Thread(target=management_probe, args=(stop, errors), daemon=True)
        monitor.start()
        pool = ThreadPoolExecutor(max_workers=2)
        probes = [pool.submit(radio_probe, direction) for direction in ("root", "relay")]
        time.sleep(.5)
        if errors or any(f.done() and f.exception() for f in probes):
            raise RuntimeError("management or radio baseline probe failed before apply")
        guard(role, "apply", token, manifest["binary_sha256"], manifest["service_sha256"], manifest["guard_exec_sha256"])
        guard(role, "verify", token)
        radio_state("root")
        radio_state("relay")
        while not all(f.done() for f in probes):
            if errors or any(f.done() and f.exception() for f in probes):
                raise RuntimeError(f"management or radio probe failed during trial: {errors}")
            time.sleep(.2)
        results = [f.result() for f in probes]
        if errors:
            raise RuntimeError(f"overlay SSH monitor failed: {errors}")
        for direction, summary in zip(("root->relay", "relay->root"), results):
            print(f"{role}: {direction}: {summary}", flush=True)
        guard(role, "verify", token)
        radio_state("root")
        radio_state("relay")
        fresh_free, fresh_boot = snapshot(role, manifest["service_sha256"])
        if fresh_boot != boot or fresh_free < 4096:
            raise RuntimeError(f"{role}: postinstall boot/space drift")
        print(f"{role}: {guard(role, 'commit', token)} postinstall_free_kib={fresh_free}", flush=True)
    except BaseException:
        if armed:
            try:
                print(f"{role}: {guard(role, 'rollback', token)}", flush=True)
            except Exception as exc:
                print(f"{role}: SSH rollback unavailable; local timer/S14 remains armed: {exc}", file=sys.stderr)
        raise
    finally:
        if stop is not None:
            stop.set()
            monitor.join(timeout=3)
        if pool is not None:
            pool.shutdown(wait=False, cancel_futures=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--expected-commit", required=True)
    parser.add_argument("--expected-archive-sha256", required=True)
    parser.add_argument("--execute", action="store_true", help="stage and run relay-first, root-second trials")
    args = parser.parse_args()
    report = gate.inspect(args.archive, args.expected_commit, args.expected_archive_sha256, 0)
    if not re.fullmatch(r"[0-9a-f]{40}", args.expected_commit):
        parser.error("expected commit must be full lowercase SHA-1")
    print("exact_artifact_checked " + " ".join(f"{k}={v}" for k, v in report.items() if k not in ("go", "overlay_free_kib", "minimum_free_kib", "postinstall_estimate_kib")), flush=True)
    if not args.execute:
        print("DRY RUN: no router commands issued; --execute requires independent review and exact-head CI artifact")
        return
    raise RuntimeError("unqualified_live_trial: independent rollback review and exact-head CI artifact required")
    with tempfile.TemporaryDirectory(prefix="cameshd-rollout-") as tmp:
        work = Path(tmp)
        with tarfile.open(args.archive, "r:gz") as tar:
            for name in ("./bin/cameshd", "./bin/cameshd-guard-exec", "./files/etc/init.d/wmeshd"):
                member = tar.getmember(name)
                dest = work / name.removeprefix("./")
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(tar.extractfile(member).read())
                dest.chmod(0o755)
        for role in ("relay", "root"):
            trial(role, work, report, args.archive, args.expected_commit)


if __name__ == "__main__":
    main()
