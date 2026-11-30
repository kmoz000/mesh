"""Count client TCP exchanges bounded by observations of physical carrier on the relay."""
import collections
import csv
import gzip
from pathlib import Path
import re
import sys

directory = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent
ports = ('eth0.4091', 'ath4.sta1')
modes = ('syn', 'air')
client_mac = '06:03:7f:12:15:15'
markers = collections.defaultdict(list)
with gzip.open(directory / 'markers.log.gz', 'rt') as stream:
    for line in stream:
        match = re.match(r'(\d+\.\d+).*ICMP echo request, id (\d+), seq 0, length 67$', line)
        if match:
            markers[int(match[2])].append(float(match[1]))

offsets = []
for line in (directory / 'clock-brackets').read_text().splitlines():
    before, after, pid = line.split()
    matches = markers[int(pid) & 65535]
    if len(matches) == 1:
        offsets.append((matches[0] - float(after) - .01, matches[0] - float(before)))
if len(offsets) < 3:
    raise ValueError('insufficient unique clock witnesses')
low = max(a for a, b in offsets)
high = min(b for a, b in offsets)
if low > high:
    raise ValueError('inconsistent clock witnesses')
print(f'offset=[{low:.6f},{high:.6f}], clock witnesses={len(offsets)}, inward margin 0.1 s', file=sys.stderr)

def exchanges(port, mode):
    suffix = 'packets' if mode == 'syn' else 'air'
    recent = {}
    seen_mac = False
    with gzip.open(directory / f'{port}.{suffix}.gz', 'rt') as stream:
        for line in stream:
            time_match = re.match(r'^(\d+\.\d+) ', line)
            if time_match:
                timestamp = float(time_match[1])
                seen_mac = client_mac in line
            if not seen_mac:
                continue
            if mode == 'syn':
                packet = re.search(r'198\.18\.88\.(5\.\d+|1\.5201) > 198\.18\.88\.(1\.5201|5\.\d+): Flags \[(S\.?)\]', line)
                if not packet:
                    continue
                source, destination, flag = packet.groups()
                if destination == '1.5201' and flag == 'S':
                    sequence = int(re.search(r' seq (\d+)', line)[1])
                    recent[(source, (sequence + 1) & 0xffffffff)] = timestamp
                    continue
                if source != '1.5201' or flag != 'S.':
                    continue
                key = (destination, int(re.search(r' ack (\d+)', line)[1]))
            else:
                packet = re.search(r'198\.18\.88\.(\d+)\.(\d+) > 198\.18\.88\.(\d+)\.(\d+): Flags \[P\.\], seq \d+:(\d+), ack (\d+),.*length 4$', line)
                if not packet:
                    continue
                source, sport, destination, dport, end, ack = packet.groups()
                if source == '5' and destination == '4' and dport == '5204':
                    recent[(sport, end)] = timestamp
                    continue
                if source != '4' or destination != '5' or sport != '5204':
                    continue
                key = (dport, ack)
            if key in recent:
                yield recent.pop(key), timestamp

pairs = {(p, m): list(exchanges(p, m)) for p in ports for m in modes}
files = sorted(directory.glob('carrier-*.csv'), key=lambda f: int(f.stem.split('-')[1]))
states = []
for path in files:
    with path.open() as stream:
        readings = [(float(r['uptime_s']), r['carrier']) for r in csv.DictReader(stream)]
    down = [t for t, carrier in readings if carrier == '0']
    if not down or readings[-1][1] != '1' or any(value != '0' for t, value in readings if down[0] <= t <= down[-1]):
        raise ValueError(f'incomplete physical-down/return evidence in {path}')
    previous_up = max(t for t, value in readings if value == '1' and t < down[0])
    restored = min(t for t, value in readings if value == '1' and t > down[-1])
    states.append((path.stem.split('-')[1], readings[0][0], down[0], down[-1], restored, previous_up))

writer = csv.writer(sys.stdout, lineterminator='\n')
writer.writerow(['cycle', 'carrier', 'start_epoch', 'end_epoch'] +
                [p + '_' + m for p in ports for m in modes] +
                ['first_syn_upper_ms', 'first_echo_upper_ms'])
for index, (cycle, _, first, last, restored, previous_up) in enumerate(states):
    next_start = states[index + 1][1] if index + 1 < len(states) else restored + 12
    for carrier, start, end, previous, active_port in (
        (0, first, last, previous_up, 'ath4.sta1'),
        (1, restored, min(next_start, restored + 15), last, 'eth0.4091'),
    ):
        a, b = start + high + .1, end + low - .1
        matched = {key: [y for x, y in tx if a <= x <= y <= b] for key, tx in pairs.items()}
        # The earliest physical edge consistent with the readings is just after the previous opposite state.
        edge_lower = previous + low
        upper = []
        for mode in modes:
            replies = matched[(active_port, mode)]
            upper.append(f'{1000 * (min(replies) - edge_lower):.3f}' if replies else '')
        writer.writerow([cycle, carrier, f'{a:.6f}', f'{b:.6f}'] +
                        [len(matched[(p, m)]) for p in ports for m in modes] + upper)
