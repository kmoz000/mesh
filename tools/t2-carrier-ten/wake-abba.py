"""Four independent physical faults comparing the polling and event-aware normal agent."""
import argparse
import json
import os
from pathlib import Path
import re

import bundle
import campaign
import lease


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("output", "lease", "polling", "wake", "stream"):
        parser.add_argument(name, type=Path)
    args = parser.parse_args()
    binaries = {"A": args.polling.read_bytes(), "B": args.wake.read_bytes()}
    stream = args.stream.read_bytes()
    if (bundle.sha(binaries["A"]), bundle.sha(binaries["B"]), bundle.sha(stream)) != (
            bundle.ELF_SHA, bundle.WAKE_SHA, bundle.STREAM_SHA):
        raise SystemExit("predeclared binary checksum mismatch")

    root = args.output.resolve()
    os.umask(0o077)
    root.mkdir(mode=0o700, exist_ok=False)
    slots = [dict(trial=i, slot=f"W{i}", arm=arm, source_port=53123+i,
                  elf_sha256=bundle.WAKE_ARMS[53123+i], status="not_run")
             for i, arm in enumerate("ABBA", 1)]
    campaign.save(root/"ledger.json", slots)
    receipt = json.loads(args.lease.read_text())
    lease.check(receipt)
    campaign.wifi_session()
    entries = [(root, "38"), (root/"A", "39"), (root/"B", "39")]
    try:
        for directory, node in entries:
            directory.mkdir(exist_ok=True)
            campaign.baseline(node)
            bundle.create(node, binaries["A" if node == "38" else directory.name], stream, directory)
        for slot in slots:
            slot["status"] = "started"
            campaign.save(root/"ledger.json", slots)
            try:
                slot["lease"] = lease.check(receipt).strip()
                selected = json.loads((root/slot["arm"]/"cache-39.json").read_text())
                if selected["sha"]["cameshd"] != slot["elf_sha256"]:
                    raise ValueError("slot cache mismatch")
                campaign.save(root/"cache-39.json", selected)
                verdict = campaign.trial_run(root,slot["trial"],diagnostic=True,wake_abba=True)
                slot.update(verdict)
                hw = root/f"trial-{slot['trial']:02d}"/"hardware"
                captures = sorted(hw.glob("*-diag-*.frames"))
                if len(captures) != 5:
                    raise ValueError("incomplete passive tap set")
                slot["resets"] = sum(len(re.findall(r"Flags \[[^\]]*R", f.read_text())) for f in captures)
                if slot["resets"]:
                    slot["errors"].append("matched passive RST")
                    slot.update(verified=False,all_gates=False)
                slot["status"] = "pass" if slot["all_gates"] else "measured_failure"
            except Exception as err:
                slot.update(status="incomplete", error=str(err))
            campaign.save(root/"ledger.json", slots)
            if not slot.get("verified") or slot["status"] == "incomplete":
                break
    finally:
        errors = []
        for directory, node in reversed(entries):
            file = directory/f"cache-{node}.json"
            if file.exists():
                try:
                    bundle.remove(node, json.loads(file.read_text()))
                except Exception as err:
                    errors.append(f"{node}: {err}")
        campaign.save(root/"cache-cleanup.json", errors)
        if errors:
            raise RuntimeError("cache restoration requires inspection")
    return 0 if all(s.get("verified") for s in slots) else 1


if __name__ == "__main__":
    raise SystemExit(main())
