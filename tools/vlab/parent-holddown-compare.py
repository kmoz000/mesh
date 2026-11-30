"""Compare parent rollback retries under one sustained candidate fault.

Run against an already booted dedicated OpenWrt guest, for example:
  PARENT_HOLDDOWN_DIR=/tmp/ca-ready-parent-sim \
    python3 tools/vlab/parent-holddown-compare.py stock /path/to/cameshd 115

The fixture makes a fresh lab, then this observer holds its candidate fault,
records source-bound probes and action journals, and always tears the lab down.
"""

import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import vlab

vlab.DIR = os.environ.get('PARENT_HOLDDOWN_DIR', '/tmp/ca-parent-holddown-compare')
os.makedirs(vlab.DIR, exist_ok=True)
vlab.SSH = [s if not s.startswith('ControlPath=') else f'ControlPath={vlab.DIR}/cm-%C' for s in vlab.SSH]
assert vlab.running()
arm = sys.argv[1]
binary = sys.argv[2]
hold_s = float(sys.argv[3]) if len(sys.argv) > 3 else 65.0
out = os.path.join(vlab.DIR, arm)
try:
    sys.argv = ['vlab.py', 'parent-rollback', '--keep', '--bin', binary, '--json', out + '-first.json']
    vlab.main()
    before = vlab.lab('in B iw dev wmbhsta0 link')
    fault = vlab.lab('in C nft list chain inet parent_fault input')
    if 'Connected to' not in before or 'drop' not in fault:
        raise RuntimeError('owned original parent or candidate fault missing')
    vlab.lab("in B sh -c '/usr/bin/ping -n -D -i 0.05 -I 10.77.0.3 10.77.0.1 > /tmp/parent-hold-pings 2>&1 </dev/null & echo $! > /tmp/parent-hold-ping.pid'")
    start = time.monotonic()
    time.sleep(hold_s)
    vlab.lab("in B sh -c 'kill -INT $(cat /tmp/parent-hold-ping.pid)'", check=False)
    time.sleep(1)
    elapsed = time.monotonic() - start
    reads = {
        'arm': arm,
        'binary_sha256': __import__('hashlib').sha256(open(binary, 'rb').read()).hexdigest(),
        'elapsed_s': elapsed,
        'before_link': before,
        'after_link': vlab.lab('in B iw dev wmbhsta0 link'),
        'candidate_fault': vlab.lab('in C nft list chain inet parent_fault input'),
        'root_trials': vlab.lab('in C grep parent-trial /tmp/wmeshd.log', check=False),
        'leaf_trials': vlab.lab('in B grep parent- /tmp/wmeshd.log', check=False),
        'ping': vlab.lab('in B cat /tmp/parent-hold-pings', check=False),
        'journal': vlab.lab('in B cat /tmp/wmeshd.log', check=False),
    }
    with open(out + '-hold.json', 'w') as handle:
        json.dump(reads, handle, indent=2)
    print('HOLD_RESULT', arm, 'elapsed_s', round(elapsed, 3), 'root_trials', reads['root_trials'], flush=True)
finally:
    print('LAB_DOWN', vlab.lab('down', check=False), flush=True)
