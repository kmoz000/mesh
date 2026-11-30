"""Use the prior real trace, then remove individual witnesses one at a time."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from verdict import evaluate
here=Path(__file__).resolve().parent
previous=here.parents[1]/"docs/validation/evidence/t2-marked-return-hold-physical-2026-11-30"
summary=json.loads(subprocess.check_output([sys.executable,str(here/"measure.py"),str(previous),"53118"]))
with tempfile.TemporaryDirectory() as tmp:
    d=Path(tmp);hw=d/"hardware";hw.mkdir()
    for p in (previous/"hardware").iterdir(): (hw/p.name).symlink_to(p)
    # Two successful fixture receipts were in the full host run, not its
    # compact published subset. Populate a fixture-only gate for this test.
    for n,tag in [("39-returned","dedicated-source HTTP payload verified"),("39-phy-stop","phy_stage_removed")]:
        (hw/n).write_text("guest fixture rc=0\n"+tag+"\n")
    assert evaluate(d,summary,53118)["verified"] and not evaluate(d,summary,53118)["all_gates"]
    cases=[
        ("replacement socket",lambda s:s["39-client.csv"]["socket_events"][-1].__setitem__(3,"other")),
        ("incomplete timing",lambda s:s["carrier"].__setitem__("strict_wall_end",0)),
        ("missing independent monitoring",lambda s:s["wifi_management"].__setitem__("max_interval_s",4)),
        ("missing return verification",lambda s:s["agent"].remove("marked_wired_return_tcp_verified"))]
    for name,edit in cases:
        s=copy.deepcopy(summary);edit(s)
        result=evaluate(d,s,53118)
        assert not result["verified"]
        print(f"{name}: rejected")
    (hw/"38-local-rollback").unlink()
    assert not evaluate(d,summary,53118)["restored"]
    print("incomplete rollback: rejected")
