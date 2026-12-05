#!/usr/bin/env python3
"""One-shot .51 dual peer-probe observation. SOURCE-ONLY; live use needs review.

No route, bridge, radio, IP address, power or permanent config writes. The
only device mutation is staging the reviewed ephemeral actor/init and asking
that actor to add/remove its two exact OUTPUT rules. No automatic replay.
"""

from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import time


ACTOR_SHA = "e4af106448af5a4dce3b077e57401dab1cd67a6d2712fe23633e18551ed72320"
INIT_SHA = "dc05dc6da5a8f3f0d21bbda11179ab23df0a023b52d9a3a250dc4ddf6889ad0b"
BOOT51 = "93863bf9-8cc2-4707-9277-6dede153739b"
STAGE = "/tmp/wmesh-third-dual-radio-probe-loss"
STATE = "/tmp/run/wmesh-third-dual-radio-probe-loss"
SERVICE = "wmesh-third-dual-radio-probe-watch"
KEY = "/Users/kimo/.ssh/wantastic_t2_lab_rsa"
COMMON = [
    "-i", KEY, "-o", "IdentitiesOnly=yes", "-o", "PreferredAuthentications=publickey",
    "-o", "PasswordAuthentication=no", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
    "-o", "StrictHostKeyChecking=yes", "-o", "HostKeyAlgorithms=+ssh-rsa",
    "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa", "-o", "ControlMaster=no",
    "-o", "ControlPath=none", "-p", "22001",
]
ROOT = ["ssh", *COMMON, "root@10.255.255.38"]
RELAY39 = ["ssh", *COMMON, "root@10.255.255.39"]
OVERLAY51 = ["ssh", *COMMON, "root@10.255.255.51"]
PROXY = (
    "ssh -i /Users/kimo/.ssh/wantastic_t2_lab_rsa -o IdentitiesOnly=yes "
    "-o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=yes "
    "-o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedAlgorithms=+ssh-rsa "
    "-p 22001 root@10.255.255.38 nc 192.168.24.245 22001"
)
WIRED51 = [
    "ssh", *COMMON, "-o", "HostKeyAlias=[10.255.255.51]:22001",
    "-o", f"ProxyCommand={PROXY}", "root@192.168.24.245",
]


def sha(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def check_source(actor: Path, init: Path) -> None:
    if sha(actor) != ACTOR_SHA or sha(init) != INIT_SHA:
        raise RuntimeError("local_source_hash_changed")
    if not Path(KEY).is_file():
        raise RuntimeError("pinned_ssh_key_missing")


class Trial:
    def __init__(self, evidence: Path):
        evidence.mkdir(mode=0o700, parents=False, exist_ok=False)
        self.evidence = evidence
        self.events = evidence / "events.jsonl"
        self.monitors: dict[str, subprocess.Popen[bytes]] = {}
        self.staged = False
        self.arm_attempted = False
        self.armed = False
        self.injected = False
        self.watch_owner: tuple[str, str, str] | None = None
        self.output_before = ""
        self.outcome = "inconclusive"

    def event(self, kind: str, **fields: object) -> None:
        row = {"utc": time.time(), "mono_ns": time.monotonic_ns(), "kind": kind, **fields}
        with self.events.open("a", encoding="utf-8") as out:
            out.write(json.dumps(row, sort_keys=True) + "\n")

    def command(self, label: str, argv: list[str], *, timeout: int = 12,
                stdin: str | None = None, record: bool = True) -> str:
        result = subprocess.run(argv, input=stdin, text=True, capture_output=True,
                                timeout=timeout, check=False)
        if record:
            (self.evidence / f"{label}.txt").write_text(
                f"rc={result.returncode}\n{result.stdout}{result.stderr}", encoding="utf-8"
            )
        self.event("command", label=label, rc=result.returncode)
        if result.returncode != 0:
            raise RuntimeError(f"{label}_failed_rc_{result.returncode}")
        return result.stdout

    def remote(self, label: str, host: list[str], script: str, *, timeout: int = 12,
               stdin: str | None = None, record: bool = True) -> str:
        return self.command(label, [*host, script], timeout=timeout, stdin=stdin, record=record)

    def owner(self) -> tuple[str, str, str]:
        raw = self.remote("watch-owner", WIRED51,
                          f"cat {STATE}/watch.ready", record=False).strip()
        words = raw.split()
        if len(words) != 3 or words[0] != BOOT51 or not all(v.isdigit() for v in words[1:]):
            raise RuntimeError("watch_receipt_invalid")
        return words[0], words[1], words[2]

    def service_gone(self) -> bool:
        # A checked ubus read is required; '{}' means absent, errors fail.
        raw = self.remote("service-read", WIRED51,
                          f"ubus -S call service list '{{\"name\":\"{SERVICE}\"}}'",
                          record=False)
        return json.loads(raw) == {}

    @staticmethod
    def pid_exit_script(pid: str, start: str) -> str:
        if not pid.isdigit() or not start.isdigit():
            raise RuntimeError("watch_pid_receipt_invalid")
        # A failed or malformed /proc read is uncertainty, never evidence
        # that the exact process exited. One awk read supplies both fields.
        return (
            f"if [ -e /proc/{pid}/stat ]; then "
            f"v=$(awk '{{print $22,$3}}' /proc/{pid}/stat) || exit 8; "
            "set -- $v; s=${1:-}; t=${2:-}; "
            "case $s in ''|*[!0-9]*) exit 8;; esac; "
            "case $t in ''|*[!A-Za-z]*) exit 8;; esac; "
            f"[ \"$s\" != {start} ] || [ \"$t\" = Z ] || "
            "[ \"$t\" = X ] || exit 7; "
            "fi; echo WATCH_EXITED"
        )

    def baseline(self) -> None:
        route = self.command("mac-overlay-route", ["route", "-n", "get", "10.255.255.51"])
        endpoint = self.command("mac-endpoint-route", ["route", "-n", "get", "172.239.44.171"])
        if not re.search(r"interface:\s+utun\d+", route) or "interface: en0" not in endpoint:
            raise RuntimeError("mac_not_off_mesh_origin")
        root = self.remote("root-before", ROOT,
                           "set -e; cat /proc/sys/kernel/random/boot_id; ip -4 route get 1.1.1.1; "
                           "ping -I eth0 -c 1 -W 1 1.1.1.1; ping -c 1 -W 1 10.98.98.2")
        if "dev eth0" not in root or "1 packets received" not in root:
            raise RuntimeError("root_wan_or_relay39_unhealthy")
        relay39 = self.remote("relay39-before", RELAY39,
                              "set -e; ip -4 route get 1.1.1.1; ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1")
        if "dev wmbhsta0" not in relay39 or "1 packets received" not in relay39:
            raise RuntimeError("relay39_primary_unhealthy")
        wired = self.remote("wired-before", WIRED51,
                            "printf 'ssh_connection=%s\\n' \"$SSH_CONNECTION\"; "
                            "cat /proc/sys/kernel/random/boot_id; ip -4 route show default; "
                            "ip -4 route get 172.239.44.171; ip -4 rule show; ip -6 rule show; "
                            "iptables -w 2 -S OUTPUT")
        if "192.168.24.250 " not in wired or "192.168.24.245 22001" not in wired:
            raise RuntimeError("wired_rescue_not_ethernet")
        if BOOT51 not in wired:
            raise RuntimeError("relay51_boot_changed")
        self.output_before = wired.split("-P OUTPUT", 1)[-1]
        if not all(f"metric {m}" in wired for m in (100, 300, 500)):
            raise RuntimeError("relay51_default_missing")
        if "via 10.98.99.1 dev wmbhsta0 src 10.98.99.2" not in wired:
            raise RuntimeError("relay51_primary_not_selected")
        self.remote("overlay-before", OVERLAY51,
                    "cat /proc/sys/kernel/random/boot_id; printf 'ssh_connection=%s\\n' \"$SSH_CONNECTION\"")

    def start_monitor(self, name: str, host: list[str], script: str,
                      first_sample: str) -> None:
        path = self.evidence / f"{name}-monitor.log"
        stream = path.open("wb")
        proc = subprocess.Popen([*host, script], stdout=stream, stderr=subprocess.STDOUT)
        stream.close()
        self.monitors[name] = proc
        for _ in range(30):
            if proc.poll() is not None:
                raise RuntimeError(f"{name}_monitor_exited_early")
            output = path.read_text(encoding="utf-8", errors="replace")
            if "MON_READY" in output and first_sample in output:
                self.event("monitor_ready", name=name, pid=proc.pid)
                return
            time.sleep(0.2)
        raise RuntimeError(f"{name}_monitor_not_ready")

    def start_monitors(self) -> None:
        root_script = (
            "echo MON_READY; i=0; while [ $i -lt 70 ]; do "
            "date -u +%s; ping -I eth0 -c 1 -W 1 1.1.1.1 >/dev/null 2>&1 "
            "&& echo ROOT_WAN_OK || echo ROOT_WAN_BAD; "
            "ping -c 1 -W 1 10.98.98.2 >/dev/null 2>&1 "
            "&& echo RELAY39_REACHABLE || echo RELAY39_UNREACHABLE; "
            "i=$((i+1)); sleep 1; done"
        )
        relay39_script = (
            "echo MON_READY; i=0; while [ $i -lt 70 ]; do "
            "date -u +%s; ip -4 route get 1.1.1.1; "
            "ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null 2>&1 "
            "&& echo PRIMARY_OK || echo PRIMARY_BAD; i=$((i+1)); sleep 1; done"
        )
        wired_script = (
            "echo MON_READY; i=0; while [ $i -lt 70 ]; do "
            "if r=$(ip -4 route show default) && "
            "e=$(ip -4 route get 172.239.44.171) && "
            "c=$(iptables -w 2 -v -x -L OUTPUT -n); then "
            "echo SAMPLE_BEGIN $(awk '{split($1,a,\".\"); print a[1]}' /proc/uptime) $(date +%s); "
            "printf '%s\\n' \"$r\" \"$e\"; "
            "printf '%s\\n' \"$c\" | grep -E 'wmesh-third-dual-radio-[56]g-v1' || :; "
            "echo SAMPLE_END; echo WIRED_TICK; else echo WIRED_BAD; fi; "
            "i=$((i+1)); sleep 1; done"
        )
        self.start_monitor("root", ROOT, root_script, "ROOT_WAN_OK")
        self.start_monitor("relay39", RELAY39, relay39_script, "PRIMARY_OK")
        self.start_monitor("wired51", WIRED51, wired_script, "WIRED_TICK")

    def monitors_alive(self) -> None:
        if any(proc.poll() is not None for proc in self.monitors.values()):
            raise RuntimeError("monitor_ended_before_observation")
        for name in ("root", "relay39"):
            log = (self.evidence / f"{name}-monitor.log").read_text(
                encoding="utf-8", errors="replace")
            if any(bad in log for bad in ("ROOT_WAN_BAD", "RELAY39_UNREACHABLE", "PRIMARY_BAD")):
                raise RuntimeError(f"{name}_monitor_health_failed")
        wired_path = self.evidence / "wired51-monitor.log"
        wired = wired_path.read_text(encoding="utf-8", errors="replace")
        if "WIRED_BAD" in wired or "WIRED_TICK" not in wired or \
           time.time() - wired_path.stat().st_mtime > 8:
            raise RuntimeError("wired_monitor_unhealthy_or_stale")

    def latest_wired_sample(self) -> tuple[int, int, str]:
        log = (self.evidence / "wired51-monitor.log").read_text(
            encoding="utf-8", errors="replace")
        blocks = re.findall(r"SAMPLE_BEGIN ([0-9]+) ([0-9]+)\n(.*?)\nSAMPLE_END", log, re.DOTALL)
        if not blocks:
            raise RuntimeError("wired_sample_missing")
        return int(blocks[-1][0]), int(blocks[-1][1]), blocks[-1][2]

    @staticmethod
    def loss_sample_ok(sample: str) -> bool:
        if "metric 100" in sample or "metric 300" in sample or "metric 500" not in sample:
            return False
        if "via 192.168.24.1 dev eth5 src 192.168.24.245" not in sample:
            return False
        for tag in ("wmesh-third-dual-radio-6g-v1", "wmesh-third-dual-radio-5g-v1"):
            lines = [line for line in sample.splitlines() if tag in line]
            if len(lines) != 1:
                return False
            try:
                if int(lines[0].split()[0]) < 2:
                    return False
            except (IndexError, ValueError):
                return False
        return True

    def stage_actor(self, actor: Path, init: Path) -> None:
        self.remote("stage-mkdir", WIRED51,
                    f"test ! -e {STAGE} && test ! -L {STAGE} && "
                    f"mkdir -m 0700 {STAGE} && chown root:root {STAGE}")
        self.staged = True
        for label, name, path in (("actor", "trial.sh", actor), ("init", SERVICE, init)):
            self.remote(f"upload-{label}", WIRED51,
                        f"umask 077; cat > {STAGE}/{name}; chmod 0755 {STAGE}/{name}",
                        stdin=path.read_text(encoding="utf-8"), record=False)
        remote = self.remote("stage-hashes", WIRED51,
                             f"stat -c '%u:%a' {STAGE} {STAGE}/trial.sh {STAGE}/{SERVICE}; "
                             f"sha256sum {STAGE}/trial.sh {STAGE}/{SERVICE}")
        if not all(value in remote for value in ("0:700", "0:755", ACTOR_SHA, INIT_SHA)):
            raise RuntimeError("staged_identity_changed")
        self.remote("actor-preflight", WIRED51, f"sh {STAGE}/trial.sh preflight")

    def arm(self) -> None:
        self.arm_attempted = True
        self.remote("actor-arm", WIRED51, f"sh {STAGE}/trial.sh arm", timeout=20)
        self.armed = True
        self.watch_owner = self.owner()
        status = self.remote("actor-armed-status", WIRED51, f"sh {STAGE}/trial.sh status")
        if "watch_owned=yes" not in status:
            raise RuntimeError("watch_not_owned_after_arm")
        margin = self.remote("arm-margin", WIRED51,
                             f"echo deadline=$(cat {STATE}/arm.deadline); "
                             "echo now=$(awk '{split($1,a,\".\"); print a[1]}' /proc/uptime)")
        values = dict(line.split("=", 1) for line in margin.strip().splitlines())
        if int(values["deadline"]) - int(values["now"]) < 20:
            raise RuntimeError("arm_margin_too_short")

    def status(self) -> dict[str, object]:
        raw = self.remote("wantastic-status", WIRED51, "wantasticd status --json", record=False)
        data = json.loads(raw)
        keys = ("running", "device_running", "hub_reachable", "hub_last_handshake",
                "hub_handshake_age_sec", "server_endpoint", "tun_name", "rx_bytes", "tx_bytes")
        return {key: data.get(key) for key in keys}

    def observe(self) -> None:
        self.monitors_alive()
        before = self.status()
        pre_clock = self.remote("fault-clock", WIRED51,
                                "echo epoch=$(date +%s); "
                                "echo uptime=$(awk '{split($1,a,\".\"); print a[1]}' /proc/uptime)",
                                record=False)
        clock = dict(line.split("=", 1) for line in pre_clock.strip().splitlines())
        fault_epoch = int(clock["epoch"])
        fault_uptime = int(clock["uptime"])
        self.remote("actor-inject", WIRED51, f"sh {STAGE}/trial.sh inject", timeout=12)
        self.injected = True
        self.event("injected", fault_epoch=fault_epoch)
        loss_proven = False
        before_sample_uptime = -1
        loss_epoch = -1
        for attempt in range(20):
            self.monitors_alive()
            sample_uptime, sample_epoch, sample = self.latest_wired_sample()
            if self.loss_sample_ok(sample):
                if abs((sample_epoch - fault_epoch) -
                       (sample_uptime - fault_uptime)) > 2:
                    raise RuntimeError("relay_clock_step_before_loss")
                loss_proven = True
                before_sample_uptime = sample_uptime
                loss_epoch = sample_epoch
                self.event("dual_loss_proven", sample_attempt=attempt,
                           relay_uptime=sample_uptime, relay_epoch=sample_epoch)
                break
            time.sleep(0.3)
        if not loss_proven:
            raise RuntimeError("dual_withdrawal_or_both_counters_unverified")
        # The new off-mesh session is opened only after the wired monitor
        # has observed metric500 selection and both exact tag counters >=2.
        overlay = self.remote("overlay-during", OVERLAY51,
                              "cat /proc/sys/kernel/random/boot_id; "
                              "printf 'ssh_connection=%s\\n' \"$SSH_CONNECTION\"",
                              timeout=10)
        if BOOT51 not in overlay or "10.255.255.51 22001" not in overlay:
            raise RuntimeError("fresh_overlay_ssh_unverified")
        after = self.status()
        self.event("wantastic_status", before=before, after=after)
        after_loss_proven = False
        for attempt in range(12):
            self.monitors_alive()
            sample_uptime, sample_epoch, sample = self.latest_wired_sample()
            if sample_uptime > before_sample_uptime:
                if abs((sample_epoch - loss_epoch) -
                       (sample_uptime - before_sample_uptime)) > 2:
                    raise RuntimeError("relay_clock_step_during_fault")
                after_loss_proven = self.loss_sample_ok(sample)
                self.event("post_overlay_wired_sample", relay_uptime=sample_uptime,
                           relay_epoch=sample_epoch, valid=after_loss_proven)
                break
            time.sleep(0.2)
        if not after_loss_proven:
            raise RuntimeError("wired_route_or_counters_not_held_after_overlay")
        if not all(after.get(k) is True for k in ("running", "device_running", "hub_reachable")):
            raise RuntimeError("wantastic_agent_unhealthy")
        if not isinstance(after.get("hub_last_handshake"), int) or after["hub_last_handshake"] <= loss_epoch:
            raise RuntimeError("fresh_handshake_not_observed_in_window")
        if not isinstance(after.get("hub_handshake_age_sec"), int) or after["hub_handshake_age_sec"] > 15:
            raise RuntimeError("handshake_age_not_fresh")
        self.outcome = "route_plus_fresh_overlay_inference"

    def cleanup(self) -> None:
        if not self.arm_attempted:
            return
        # This budget begins when host cleanup begins, independent of the
        # device's 15-second packet-loss deadline. Expiry retains the procd
        # watcher and marks the run unverified for wired rescue.
        cleanup_end = time.monotonic() + 100
        # Stop is idempotent and only requests cleanup; the device-local
        # watcher owns deletion even if these SSH calls fail.
        stopped_requested = False
        for attempt in range(3):
            if time.monotonic() >= cleanup_end:
                break
            try:
                self.remote(f"stop-{attempt}", WIRED51, f"sh {STAGE}/trial.sh stop", timeout=8)
                stopped_requested = True
                break
            except Exception as exc:
                self.event("stop_retry", attempt=attempt, error=str(exc))
        if not stopped_requested:
            raise RuntimeError("wired_stop_unreachable; watcher_must_be_inspected")
        verified = False
        for attempt in range(25):
            if time.monotonic() >= cleanup_end:
                break
            try:
                self.remote(f"verify-{attempt}", WIRED51, f"sh {STAGE}/trial.sh verify",
                            timeout=8, record=False)
                verified = True
                break
            except Exception:
                time.sleep(1)
        if not verified:
            raise RuntimeError("actor_verify_timeout_or_quarantine")
        post = ""
        restored = False
        for attempt in range(25):
            if time.monotonic() >= cleanup_end:
                break
            post = self.remote(f"wired-post-{attempt}", WIRED51,
                               "set -e; ip -4 route show default; "
                               "ip -4 route get 172.239.44.171; "
                               "iptables -w 2 -S OUTPUT; "
                               "for d in wmbhsta0 wmbhsta1 eth5; do "
                               "test ! -e /sys/class/net/$d/master || exit 9; done",
                               timeout=8)
            if all(f"metric {m}" in post for m in (100, 300, 500)) and \
               "via 10.98.99.1 dev wmbhsta0 src 10.98.99.2" in post:
                restored = True
                break
            time.sleep(1)
        if not restored:
            raise RuntimeError("routes_not_restored")
        chain = post.split("-P OUTPUT", 1)[-1]
        if chain != self.output_before or "wmesh-third-dual-radio-" in chain:
            raise RuntimeError("output_not_restored")
        current_owner = self.owner()
        self.remote("watch-init-stop", WIRED51, f"{STAGE}/{SERVICE} stop")
        absent = False
        for attempt in range(12):
            if time.monotonic() >= cleanup_end:
                break
            if self.service_gone():
                absent = True
                break
            time.sleep(1)
        if not absent:
            raise RuntimeError("procd_service_remains")
        if self.watch_owner is None:
            raise RuntimeError("watch_owner_missing")
        # A procd respawn can land after the pre-stop receipt read and before
        # init stop. Read the receipt again after ubus absence and prove that
        # exact last PID/starttime has also exited before terminal success.
        poststop_owner = self.owner()
        for label, (boot, pid, start) in (("initial", self.watch_owner),
                                          ("prestop", current_owner),
                                          ("poststop", poststop_owner)):
            if boot != BOOT51:
                raise RuntimeError("watch_boot_changed")
            gone = self.remote(f"watch-{label}-pid-post", WIRED51,
                               self.pid_exit_script(pid, start), timeout=8)
            if "WATCH_EXITED" not in gone:
                raise RuntimeError("watch_pid_not_exited")
        self.remote("root-post", ROOT,
                    "set -e; ip -4 route get 1.1.1.1; ping -I eth0 -c 1 -W 1 1.1.1.1; "
                    "ping -c 1 -W 1 10.98.98.2")
        self.remote("relay39-post", RELAY39,
                    "set -e; ip -4 route get 1.1.1.1; ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1")
        self.remote("wired-ssh-post", WIRED51, "printf 'ssh_connection=%s\\n' \"$SSH_CONNECTION\"")
        self.event("terminal_cleanup_verified")

    def close_monitors(self) -> None:
        for name, proc in self.monitors.items():
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=4)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=2)
            self.event("monitor_closed", name=name, rc=proc.returncode)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute-reviewed-once", action="store_true")
    parser.add_argument("--evidence-dir", type=Path, required=True)
    args = parser.parse_args()
    if not args.execute_reviewed_once:
        parser.error("source-only candidate: require --execute-reviewed-once after review")
    actor = Path(__file__).with_name("t2-third-dual-radio-probe-loss.sh")
    init = Path(__file__).with_name("t2-third-dual-radio-probe-watch.init")
    check_source(actor, init)
    trial = Trial(args.evidence_dir)
    try:
        trial.baseline()
        trial.start_monitors()
        trial.monitors_alive()
        trial.stage_actor(actor, init)
        trial.arm()
        trial.observe()
    except Exception as exc:
        trial.event("observation_error", error=str(exc))
        trial.outcome = "inconclusive"
    finally:
        try:
            trial.cleanup()
        except Exception as exc:
            trial.event("cleanup_error", error=str(exc))
            trial.outcome = "cleanup_unverified"
        trial.close_monitors()
        trial.event("result", outcome=trial.outcome)
    print(trial.outcome)
    return 0 if trial.outcome == "route_plus_fresh_overlay_inference" else 1


if __name__ == "__main__":
    sys.exit(main())
