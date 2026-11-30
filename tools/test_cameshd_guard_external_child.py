#!/usr/bin/env python3
"""Detect a restart child that escapes the helper's process group.

Run on Linux with an exact locally built cameshd-guard-exec binary. The
default mode reports a known unqualified guard without failing an unrelated
test suite; --enforce makes this a rollout gate and exits nonzero until the
helper/procd fence actually prevents the late action.
"""

import argparse
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import time


def probe(helper: Path) -> tuple[bool, int]:
    with tempfile.TemporaryDirectory(prefix="cameshd-escape-") as tmp:
        root = Path(tmp)
        state = root / "state"
        state.mkdir()
        ready, late = root / "ready", root / "late"
        child = (
            "import os,time,pathlib; os.setsid(); "
            f"pathlib.Path({str(ready)!r}).write_text('ready'); "
            "time.sleep(2); "
            f"pathlib.Path({str(late)!r}).write_text('late')"
        )
        service = root / "service"
        service.write_text(
            "#!/bin/sh\n"
            f"python3 -c {shlex.quote(child)} </dev/null >/dev/null 2>&1 &\n"
            "n=0\n"
            f"while [ ! -f {shlex.quote(str(ready))} ]; do "
            "n=$((n+1)); [ $n -lt 200 ] || exit 1; sleep .01; done\n"
            "exit 0\n"
        )
        service.chmod(0o700)
        env = dict(os.environ, CAMESHD_GUARD_TEST="1")
        run = subprocess.run(
            [str(helper), "run", str(state), str(service), str(int(time.time()) + 8)],
            env=env, capture_output=True, text=True, timeout=10,
        )
        if not ready.exists():
            raise RuntimeError(f"detached child never reached ready state: {run.stderr}")
        time.sleep(2.3)
        return late.exists(), run.returncode


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--helper", required=True, type=Path)
    parser.add_argument("--enforce", action="store_true")
    args = parser.parse_args()
    if sys.platform != "linux" or os.geteuid() != 0:
        parser.error("requires root Linux for the guard helper's setsid path")
    if not args.helper.is_file():
        parser.error("helper binary missing")
    escaped, helper_rc = probe(args.helper.resolve())
    if escaped:
        print(f"KNOWN_UNQUALIFIED out_of_group_child_survived=true helper_rc={helper_rc}")
        return 1 if args.enforce else 0
    print(f"QUALIFIED_BY_THIS_FAULT out_of_group_child_survived=false helper_rc={helper_rc}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
