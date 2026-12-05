#!/usr/bin/env python3
"""Render pinned production shell for a disposable OpenWrt BusyBox fault VM."""
from __future__ import annotations

import importlib.util
from pathlib import Path
import re
import sys


def main() -> None:
    if len(sys.argv) != 4:
        raise SystemExit("usage: vm-generate.py HARNESS.py GUEST_BOOT OUT_DIR")
    source, boot, out = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
    if not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", boot):
        raise SystemExit("invalid_guest_boot")
    if out.exists():
        raise SystemExit("output_exists")
    out.mkdir(mode=0o700)
    spec = importlib.util.spec_from_file_location("inert_stage", source)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    tx = "0123456789abcdef01234567"
    stage = module.stage_path(tx, "root")
    owner = f"{tx} root {boot}"
    payload = b"disposable-inert-stage-payload\n"
    create = module.create_script(tx, "root", boot)
    final = "printf '%s\n' \"$stage\"\n"
    if create.count(final) != 1 or create.count("set -C\n") != 1:
        raise SystemExit("production_create_shape_changed")
    after_owner = create.replace(
        final,
        "printf 'ready\\n' > /tmp/wmesh-inert-vm-after-owner.ready\n"
        "while test ! -e /tmp/wmesh-inert-vm-after-owner.release; do sleep 1; done\n"
        + final,
    )
    before_owner = create.replace(
        "set -C\n",
        "printf 'ready\\n' > /tmp/wmesh-inert-vm-before-owner.ready\n"
        "while test ! -e /tmp/wmesh-inert-vm-before-owner.release; do sleep 1; done\n"
        "set -C\n",
    )
    bad_boot = create.replace(boot, "00000000-0000-0000-0000-000000000000")
    if bad_boot == create:
        raise SystemExit("bad_boot_mutation_missing")
    scripts = {
        "inventory.sh": module.inventory_script(),
        "create.sh": create,
        "create-after-owner-pause.sh": after_owner,
        "create-before-owner-pause.sh": before_owner,
        "create-bad-boot.sh": bad_boot,
        "transfer.sh": module.transfer_script(stage, owner, boot,
                                               "t2-matched-service-udp", module.sha(payload)),
        "inspect.sh": module.owner_check(stage, owner, boot)
                      + module.file_check(stage, "t2-matched-service-udp", module.sha(payload))
                      + "printf 'inspect=verified\\n'\n",
        "retire.sh": module.retire_script(stage, owner, boot,
                                          ("t2-matched-service-udp",)),
    }
    for name, text in scripts.items():
        path = out / name
        path.write_text(text)
        path.chmod(0o600)
    (out / "payload.bin").write_bytes(payload)
    (out / "stage-path.txt").write_text(stage + "\n")
    (out / "owner.txt").write_text(owner + "\n")


if __name__ == "__main__":
    main()
