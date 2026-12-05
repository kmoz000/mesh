#!/usr/bin/env python3
"""One inert tmpfs copy and exact retire; no binary execution or service writes."""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import sys
import time

UDP = "ebbd495c67080febbd9e56ff071dc2068165dd6060b02f29a72f19326206069b"
RTT = "f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b"
HELPER = "29c9adfa6ac0f122eaaa99351c71e9d31909a8244da671852ad3c584bb409075"
READBACK = "538cd58a46b9f94e53fa67efc28f47d37c88d7276dc0a280007677017e18a926"
BASELINE = "411bfb25492b1204d1fa6fd41a88e22d356055b84837a8960e72e68992133a55"
BASE_MANIFEST = "6c3693737b8053443083b109b295ef12710669193dbdb38578eca52533235ca4"
VERIFY_MANIFEST = "9ad3a5c7331d2f3633693b6f8b064ee01b1bef989281fe852d03772aa89212e4"
KNOWN_HOSTS = "86f49f1e26e9984368ed0963a710b9745e17768c508dbf78b5e48954a287bdf6"
BOOT_RE = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
STAGE_RE = re.compile(r"/tmp/wmesh-matched-inert\.[0-9a-f]{24}\.(?:root|relay)\Z")
FILES = {"root": (("t2-matched-service-udp", UDP),
                  ("t2-matched-service-icmp-rtt", RTT)),
         "relay": (("t2-matched-service-udp", UDP),)}


def sha(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def pinned(path: Path, expected: str, cap: int = 2_000_000) -> bytes:
    if path.is_symlink() or not path.is_file() or path.stat().st_nlink != 1:
        raise RuntimeError("untrusted_local_file:" + path.name)
    raw = path.read_bytes()
    if len(raw) > cap or sha(raw) != expected:
        raise RuntimeError("local_pin_failed:" + path.name)
    return raw


def verify_manifest(path: Path, expected: str) -> None:
    for line in pinned(path, expected, 65536).decode("ascii").splitlines():
        if not re.fullmatch(r"[0-9a-f]{64}  [A-Za-z0-9_.-]+", line):
            raise RuntimeError("manifest_shape")
        expected_file, filename = line.split("  ", 1)
        pinned(path.parent / filename, expected_file, 2_000_000)


def load_helper(path: Path):
    pinned(path, HELPER, 65536)
    spec = importlib.util.spec_from_file_location("pinned_readback", path)
    if spec is None or spec.loader is None:
        raise RuntimeError("helper_import")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def inventory_script(expected: str | None = None) -> str:
    accepted = shlex.quote(expected) if expected else "''"
    return r"""set -eu
mounts=$(cat /proc/self/mountinfo) || exit 2
tmpfs=$(printf '%s\n' "$mounts" | awk '$5=="/tmp" {
  n++; for (i=1;i<=NF;i++) if ($i=="-" && $(i+1)=="tmpfs") ok++
} END {if(n==1 && ok==1) print "ok"; else exit 2}') || exit 2
test "$tmpfs" = ok
ns=$(ip netns list) || exit 2
test -z "$ns"
netns_files=
if test -d /var/run/netns; then
  netns_files=$(find /var/run/netns -mindepth 1 -maxdepth 1 -print) || exit 2
fi
test -z "$netns_files"
for proc in /proc/[0-9]*/comm; do
  test -f "$proc" || continue
  comm=$(cat "$proc") || exit 2
  case "$comm" in t2-matched-serv*) exit 2;; esac
done
listing=$(ubus -S call service list) || exit 2
case "$listing" in *wmesh-matched-service-v1-*|*wmesh-matched-service-root*|*wmesh-matched-service-relay*) exit 2;; esac
prior=$(find /tmp -mindepth 1 -maxdepth 1 \( -name 'wmesh-matched-inert.*' -o -name 'wmesh-matched-service-v1-*' \) -print) || exit 2
expected=""" + accepted + r"""
test "$prior" = "$expected"
history=
if test -d /tmp/run; then
  history=$(find /tmp/run -mindepth 1 -maxdepth 1 -name '*matched*' -print) || exit 2
fi
printf 'tmpfs=ok\nnetns=empty\nprior_stage=checked\nhistory=%s\n' "$history"
test -z "$history"
"""


def health_script(role: str) -> str:
    if role == "root":
        return """set -eu
route=$(ip -4 route get 1.1.1.1) || exit 2
case "$route" in *"dev eth0"*) :;; *) exit 2;; esac
ping -I eth0 -c 2 -W 1 1.1.1.1 >/dev/null
ping -c 2 -W 1 10.255.255.39 >/dev/null
ping -I eth0 -c 2 -W 1 192.168.24.245 >/dev/null
printf 'root_wan_39_wired=ok\n'"""
    return """set -eu
route=$(ip -4 route get 1.1.1.1) || exit 2
case "$route" in *"dev wmbhsta0"*) :;; *) exit 2;; esac
defaults=$(ip -4 route show default) || exit 2
for metric in 100 300 500; do
  printf '%s\n' "$defaults" | grep -Eq "metric $metric( |$)" || exit 2
done
printf 'relay_primary_and_standbys=ok\n'"""


def owner_check(stage: str, owner: str, boot: str) -> str:
    return f"""set -eu
test "$(cat /proc/sys/kernel/random/boot_id)" = {shlex.quote(boot)}
stage={shlex.quote(stage)}
test -d "$stage" && test ! -L "$stage"
test "$(stat -c '%u:%a' "$stage")" = 0:700
test -f "$stage/.owner" && test ! -L "$stage/.owner"
test "$(stat -c '%u:%a:%h' "$stage/.owner")" = 0:600:1
test "$(cat "$stage/.owner")" = {shlex.quote(owner)}
"""


def stage_path(tx: str, role: str) -> str:
    if not re.fullmatch(r"[0-9a-f]{24}", tx) or role not in FILES:
        raise RuntimeError("invalid_stage_identity")
    return f"/tmp/wmesh-matched-inert.{tx}.{role}"


def create_script(tx: str, role: str, boot: str) -> str:
    owner = shlex.quote(f"{tx} {role} {boot}")
    stage = shlex.quote(stage_path(tx, role))
    return f"""set -eu
test "$(cat /proc/sys/kernel/random/boot_id)" = {shlex.quote(boot)}
umask 077
stage={stage}
test ! -e "$stage" && test ! -L "$stage"
mkdir "$stage" || exit 2
test -d "$stage" && test ! -L "$stage"
test "$(stat -c '%u:%a' "$stage")" = 0:700
set -C
printf '%s\n' {owner} > "$stage/.owner"
test -f "$stage/.owner" && test ! -L "$stage/.owner"
test "$(stat -c '%u:%a:%h' "$stage/.owner")" = 0:600:1
printf '%s\n' "$stage"
"""


def file_check(stage: str, name: str, expected: str) -> str:
    return f"""file={shlex.quote(stage + "/" + name)}
test -f "$file" && test ! -L "$file"
test "$(stat -c '%u:%a:%h' "$file")" = 0:600:1
line=$(sha256sum "$file") || exit 2
sum=$(printf '%s\n' "$line" | awk '{{print $1}}') || exit 2
test "$sum" = {expected}
"""


def transfer_script(stage: str, owner: str, boot: str,
                    name: str, expected: str) -> str:
    return owner_check(stage, owner, boot) + f"""file={shlex.quote(stage + "/" + name)}
test ! -e "$file" && test ! -L "$file"
umask 077
set -C
cat > "$file"
chmod 0600 "$file"
""" + file_check(stage, name, expected) + "printf 'staged_inert=verified\\n'\n"


def inspect_script(stage: str, owner: str, boot: str, role: str) -> str:
    script = owner_check(stage, owner, boot)
    for name, expected in FILES[role]:
        script += file_check(stage, name, expected)
    allowed = "|".join(shlex.quote(stage + "/" + name) for name, _ in FILES[role])
    return script + f"""for entry in "$stage"/.[!.]* "$stage"/*; do
  test -e "$entry" || test -L "$entry" || continue
  case "$entry" in {shlex.quote(stage + "/.owner")}|{allowed}) :;; *) exit 2;; esac
done
printf 'stage_readback=verified\n'
"""


def retire_script(stage: str, owner: str, boot: str,
                  attempted: tuple[str, ...]) -> str:
    allowed = "|".join(shlex.quote(stage + "/" + name) for name in attempted)
    allowed = "|" + allowed if allowed else ""
    script = f"""set -eu
test "$(cat /proc/sys/kernel/random/boot_id)" = {shlex.quote(boot)}
stage={shlex.quote(stage)}
if test ! -e "$stage" && test ! -L "$stage"; then
  printf 'retired_inert=verified\n'
  exit 0
fi
""" + owner_check(stage, owner, boot) + f"""for entry in "$stage"/.[!.]* "$stage"/*; do
  test -e "$entry" || test -L "$entry" || continue
  case "$entry" in {shlex.quote(stage + "/.owner")}{allowed}) :;; *) exit 2;; esac
done
"""
    for name in attempted:
        script += f"""file={shlex.quote(stage + "/" + name)}
if test -e "$file" || test -L "$file"; then
  test -f "$file" && test ! -L "$file"
  test "$(stat -c '%u:%a:%h' "$file")" = 0:600:1
  rm "$file"
fi
"""
    return script + """rm "$stage/.owner"
rmdir "$stage"
test ! -e "$stage" && test ! -L "$stage"
printf 'retired_inert=verified\n'
"""


class Transaction:
    def __init__(self, call, snapshot, health, approved: dict, tx: str):
        self.call, self.snapshot, self.health = call, snapshot, health
        self.approved, self.tx = approved, tx
        self.stages: dict[str, str] = {}
        self.attempted: dict[str, list[str]] = {"root": [], "relay": []}

    def admit(self, phase: str) -> None:
        if self.snapshot(phase) != self.approved:
            raise RuntimeError(phase + "_baseline_changed")
        for role in ("root", "relay"):
            expected_stage = self.stages.get(role) if phase == "during" else None
            receipt = self.call(role, phase + "-inventory", inventory_script(expected_stage))
            if not receipt.startswith("tmpfs=ok\nnetns=empty\nprior_stage=checked\n"):
                raise RuntimeError(role + "_inventory")
            expected = ("root_wan_39_wired=ok" if role == "root"
                        else "relay_primary_and_standbys=ok")
            if self.health(role, phase) != expected:
                raise RuntimeError(role + "_health")

    def stage(self, role: str, raw: dict[str, bytes]) -> None:
        boot = self.approved[role]["boot"]
        if not BOOT_RE.fullmatch(boot):
            raise RuntimeError("boot_format")
        owner = f"{self.tx} {role} {boot}"
        expected_stage = stage_path(self.tx, role)
        self.stages[role] = expected_stage
        receipt = self.call(role, "create", create_script(self.tx, role, boot))
        if receipt != expected_stage or not STAGE_RE.fullmatch(receipt):
            raise RuntimeError("stage_receipt")
        for name, expected in FILES[role]:
            self.attempted[role].append(name)
            result = self.call(role, "copy-" + name,
                               transfer_script(receipt, owner, boot, name, expected),
                               raw[name])
            if result != "staged_inert=verified":
                raise RuntimeError(role + "_copy_receipt")
        if self.call(role, "inspect",
                     inspect_script(receipt, owner, boot, role)) != "stage_readback=verified":
            raise RuntimeError(role + "_readback")

    def retire(self) -> list[str]:
        errors = []
        for role in ("relay", "root"):
            if role not in self.stages:
                continue
            boot = self.approved[role]["boot"]
            owner = f"{self.tx} {role} {boot}"
            try:
                result = self.call(role, "retire", retire_script(
                    self.stages[role], owner, boot, tuple(self.attempted[role])))
                if result != "retired_inert=verified":
                    raise RuntimeError("retire_receipt")
                del self.stages[role]
            except Exception as error:
                errors.append(f"{role}:{type(error).__name__}:{error}")
        return errors

    def execute(self, raw: dict[str, bytes], stage_and_retire: bool) -> str:
        self.admit("before")
        if not stage_and_retire:
            return "preflight_only"
        first = None
        try:
            self.stage("root", raw)
            self.stage("relay", raw)
            self.admit("during")
        except BaseException as error:
            first = error
        failures = self.retire()
        try:
            self.admit("after")
        except BaseException as error:
            failures.append(f"after:{type(error).__name__}:{error}")
        if first or failures:
            raise RuntimeError(f"inconclusive:{first!r}:{failures}")
        return "verified_inert_stage_retired"


def arguments() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("preflight-only", "stage-and-retire"), required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--known-hosts", type=Path, required=True)
    parser.add_argument("--helper", type=Path, required=True)
    parser.add_argument("--readback-shell", type=Path, required=True)
    parser.add_argument("--baseline-dir", type=Path, required=True)
    parser.add_argument("--verify-dir", type=Path, required=True)
    parser.add_argument("--artifact-dir", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    return parser.parse_args()


def evidence_manifest(out: Path) -> None:
    lines = []
    for path in sorted(out.rglob("*")):
        if path.is_symlink():
            raise RuntimeError("evidence_symlink")
        if path.is_file() and path.name != "SHA256SUMS":
            lines.append(f"{sha(path.read_bytes())}  {path.relative_to(out)}")
    (out / "SHA256SUMS").write_text("\n".join(lines) + "\n")


def main() -> int:
    args = arguments()
    out = args.out
    if out.exists() or out.is_symlink():
        raise RuntimeError("evidence_dir_exists")
    out.mkdir(mode=0o700)
    os.chmod(out, 0o700)
    (out / "host-start-epoch.txt").write_text(str(int(time.time())) + "\n")
    result = "inconclusive"
    try:
        helper = load_helper(args.helper)
        pinned(args.readback_shell, READBACK, 65536)
        verify_manifest(args.baseline_dir / "SHA256SUMS", BASE_MANIFEST)
        verify_manifest(args.verify_dir / "SHA256SUMS", VERIFY_MANIFEST)
        approved = json.loads(pinned(args.baseline_dir / "candidate-baseline.json", BASELINE))
        if set(approved) != {"root", "relay"}:
            raise RuntimeError("baseline_roles")
        if args.key.is_symlink() or not args.key.is_file():
            raise RuntimeError("key_file_missing")
        known = helper.pin_known_hosts(args.known_hosts, KNOWN_HOSTS, out)
        raw = {name: pinned(args.artifact_dir / name, expected)
               for role in FILES for name, expected in FILES[role]}
        txid = secrets.token_hex(12)
        (out / "transaction.txt").write_text(txid + "\n")

        def call(role: str, name: str, script: str, payload: bytes | None = None) -> str:
            command = "sh -c " + shlex.quote(script) if payload is not None else "sh -s"
            data = payload if payload is not None else script.encode()
            stdout, stderr, rc = helper.bounded_call(
                helper.ssh_command(args.key, known, role, command),
                data, max_payload=2_000_000)
            (out / f"{role}-{name}.stdout").write_bytes(stdout)
            (out / f"{role}-{name}.stderr").write_bytes(stderr)
            (out / f"{role}-{name}.rc").write_text(str(rc) + "\n")
            if rc:
                raise RuntimeError(f"{role}_{name}_exit_{rc}")
            return stdout.decode("utf-8").rstrip("\n")

        def snapshot(phase: str):
            phase_out = out / phase
            phase_out.mkdir(mode=0o700)
            fresh = helper.baseline(args.key, known, phase_out)
            helper.verify(args.key, known, phase_out, args.readback_shell, READBACK,
                          approved, fresh)
            (phase_out / "baseline.json").write_text(json.dumps(fresh, sort_keys=True) + "\n")
            return fresh

        def health(role: str, phase: str):
            return call(role, phase + "-health", health_script(role))

        transaction = Transaction(call, snapshot, health, approved, txid)
        result = transaction.execute(raw, args.mode == "stage-and-retire")
        return 0
    except BaseException as error:
        (out / "error.txt").write_text(f"{type(error).__name__}:{error}\n")
        raise
    finally:
        (out / "result.txt").write_text(result + "\n")
        (out / "host-end-epoch.txt").write_text(str(int(time.time())) + "\n")
        evidence_manifest(out)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except BaseException as error:
        print(f"inert_stage_error={type(error).__name__}:{error}", file=sys.stderr)
        sys.exit(1)
