#!/usr/bin/env python3
"""VM-only mutation: pause production create after owner commit for SSH loss."""
from __future__ import annotations

import importlib.util
from pathlib import Path
import re
import sys


def main() -> None:
    if len(sys.argv) != 4:
        raise SystemExit("usage: ssh-loss-generate.py HARNESS.py GUEST_BOOT RENDER_DIR")
    source, boot, out = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
    if not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", boot):
        raise SystemExit("invalid_guest_boot")
    if not out.is_dir() or out.is_symlink():
        raise SystemExit("render_dir_missing")
    target = out / "create-ssh-loss-pause.sh"
    if target.exists() or target.is_symlink():
        raise SystemExit("target_exists")
    spec = importlib.util.spec_from_file_location("inert_stage", source)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    tx = "0123456789abcdef01234567"
    original = module.create_script(tx, "root", boot)
    final = "printf '%s\n' \"$stage\"\n"
    if original.count(final) != 1:
        raise SystemExit("production_create_shape_changed")
    injection = """# VM-only fault hook: continue after caller SSH dies.
trap '' HUP PIPE
line=$(cat /proc/$$/stat) || exit 2
case "$line" in "$$ "*') '*) :;; *) exit 2;; esac
tail=${line##*) }
set -- $tail
[ "$#" -ge 20 ] || exit 2
shift 19
case "$1" in ''|*[!0-9]*) exit 2;; esac
printf '%s %s\\n' "$$" "$1" > /tmp/wmesh-inert-vm-ssh-owner.ready
while test ! -e /tmp/wmesh-inert-vm-ssh-owner.release; do sleep 1; done
printf 'late-output-attempt\\n' > /tmp/wmesh-inert-vm-ssh-owner.completed
"""
    rendered = original.replace(final, injection + final)
    target.write_text(rendered)
    target.chmod(0o600)


if __name__ == "__main__":
    main()
