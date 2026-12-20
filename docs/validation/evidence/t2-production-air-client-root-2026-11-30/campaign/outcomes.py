"""Summarize the client observations and check for matching TCP headers at both ingress ports."""
import csv
import gzip
import itertools
from pathlib import Path
import re

directory = Path(__file__).parent
with gzip.open(directory / 'probes.csv.gz', 'rt') as stream:
    probes = list(csv.DictReader(stream))
with (directory / 'windows.csv').open() as stream:
    windows = list(csv.DictReader(stream))
first = float(windows[0]['start_epoch'])
last = float(windows[-1]['end_epoch'])
for label, rows in [('all', probes), ('first_loss_to_final_return_window', [
    probe for probe in probes if first <= int(probe['unix_ns']) / 1e9 <= last
])]:
    failed = sum(row['ok'] == '0' for row in rows)
    longest = max((sum(1 for _ in run) for ok, run in itertools.groupby(rows, lambda row: row['ok']) if ok == '0'), default=0)
    print(label, 'attempts', len(rows), 'deadline_misses', failed, 'longest_consecutive_misses', longest)
with gzip.open(directory / 'client.log.gz', 'rt') as stream:
    print(next(stream).strip())
    exchanges = [list(map(float, line.split())) for line in stream]
assert all(seq == index for index, (seq, sent, received) in enumerate(exchanges, 1))
print('verified_replies', len(exchanges))
print('largest_echo_rtt_s', round(max(received - sent for _, sent, received in exchanges), 6))
print('largest_between_replies_s', round(max(b[2] - a[2] for a, b in zip(exchanges, exchanges[1:])), 6))
for kind in ('packets', 'air'):
    signatures = []
    for port in ('eth0.4091', 'ath4.sta1'):
        observed = set()
        client_mac_seen = False
        with gzip.open(directory / f'{port}.{kind}.gz', 'rt') as stream:
            for line in stream:
                if re.match(r'^\d+\.\d+ ', line):
                    client_mac_seen = '06:03:7f:12:15:15' in line
                if not client_mac_seen or '198.18.88.5.' not in line or 'Flags [' not in line:
                    continue
                if kind == 'air' and not line.rstrip().endswith('length 4'):
                    continue
                # Strip Ethernet and capture timestamps, retain the complete tcpdump TCP header description.
                observed.add(line[line.index('198.18.88.'):].strip())
        signatures.append(observed)
    print(kind, 'distinct_wired_headers', len(signatures[0]), 'distinct_wds_headers', len(signatures[1]),
          'identical_headers_seen_on_both', len(signatures[0] & signatures[1]))
