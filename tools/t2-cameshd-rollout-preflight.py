#!/usr/bin/env python3
"""Read-only package and overlay-space gate for a guarded T2 cameshd rollout."""

import argparse
import hashlib
import io
import tarfile
from pathlib import Path


RESERVE_KIB = 4096
SERVICE_MARGIN_KIB = 128
REQUIRED = (
    "./bin/cameshd",
    "./bin/cameshd-guard-exec",
    "./BUILD.txt",
    "./files/etc/init.d/wmeshd",
    "./files/etc/init.d/wmeshd-root-ap",
    "./files/usr/libexec/wmeshd-root-ap",
    "./files/etc/config/wmesh",
)


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def inspect(archive: Path, expected_commit: str, expected_archive_sha256: str,
            overlay_free_kib: int) -> dict:
    archive_sha = sha256(archive.read_bytes())
    if archive_sha != expected_archive_sha256:
        raise ValueError("archive digest differs from exact CI artifact")
    with tarfile.open(archive, "r:gz") as tar:
        entries = tar.getmembers()
        if len({m.name for m in entries}) != len(entries):
            raise ValueError("archive has duplicate paths")
        if any(m.name.startswith("/") or ".." in Path(m.name).parts for m in entries):
            raise ValueError("archive has an unsafe path")
        members = {m.name: m for m in entries}
        missing = set(REQUIRED) - members.keys()
        if missing:
            raise ValueError(f"missing package entries: {sorted(missing)}")
        if any(not members[name].isfile() for name in REQUIRED):
            raise ValueError("required package entry is not a regular file")

        def payload(name: str) -> bytes:
            file = tar.extractfile(members[name])
            if file is None:
                raise ValueError(f"cannot read {name}")
            return file.read()

        manifest = {}
        for line in io.StringIO(payload("./BUILD.txt").decode("utf-8")):
            if "=" not in line:
                raise ValueError("malformed BUILD.txt")
            key, value = line.rstrip("\n").split("=", 1)
            if key in manifest:
                raise ValueError(f"duplicate BUILD.txt key: {key}")
            manifest[key] = value
        if (manifest.get("binary_name") != "cameshd" or
                manifest.get("architecture") != "arm64" or
                manifest.get("source_dirty") != "false" or
                manifest.get("source_commit") != expected_commit):
            raise ValueError("build manifest does not match clean exact ARM64 candidate")
        binary = payload("./bin/cameshd")
        if len(binary) < 20 or binary[:6] != b"\x7fELF\x02\x01" or binary[18:20] != b"\xb7\x00":
            raise ValueError("cameshd is not little-endian AArch64 ELF")
        binary_sha = sha256(binary)
        if manifest.get("binary_sha256") != binary_sha:
            raise ValueError("cameshd digest does not match BUILD.txt")
        helper = payload("./bin/cameshd-guard-exec")
        if len(helper) < 20 or helper[:6] != b"\x7fELF\x02\x01" or helper[18:20] != b"\xb7\x00":
            raise ValueError("guard helper is not little-endian AArch64 ELF")
        helper_sha = sha256(helper)
        if manifest.get("guard_exec_sha256") != helper_sha:
            raise ValueError("guard helper digest does not match BUILD.txt")
        binary_kib = (len(binary) + 1023) // 1024
        minimum_kib = binary_kib + RESERVE_KIB + SERVICE_MARGIN_KIB
        return {
            "archive_sha256": archive_sha,
            "binary_sha256": binary_sha,
            "guard_exec_sha256": helper_sha,
            "binary_bytes": len(binary),
            "binary_kib": binary_kib,
            "service_sha256": sha256(payload("./files/etc/init.d/wmeshd")),
            "root_ap_service_sha256": sha256(payload("./files/etc/init.d/wmeshd-root-ap")),
            "root_ap_helper_sha256": sha256(payload("./files/usr/libexec/wmeshd-root-ap")),
            "overlay_free_kib": overlay_free_kib,
            "minimum_free_kib": minimum_kib,
            "postinstall_estimate_kib": overlay_free_kib - binary_kib - SERVICE_MARGIN_KIB,
            "go": overlay_free_kib >= minimum_kib,
        }


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--expected-commit", required=True)
    parser.add_argument("--expected-archive-sha256", required=True)
    parser.add_argument("--overlay-free-kib", type=int, required=True)
    args = parser.parse_args()
    if args.overlay_free_kib < 0:
        parser.error("overlay-free-kib must be nonnegative")
    if len(args.expected_archive_sha256) != 64 or any(c not in "0123456789abcdef" for c in args.expected_archive_sha256):
        parser.error("expected archive SHA-256 must be 64 lowercase hex characters")
    result = inspect(args.archive, args.expected_commit, args.expected_archive_sha256,
                     args.overlay_free_kib)
    for key, value in result.items():
        print(f"{key}={value}")
    if not result["go"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
