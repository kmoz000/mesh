#!/usr/bin/env python3
"""Check live QSDK radio inventories for an isolated router-as-client experiment."""
import argparse
import json
import re
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor

# These are stock T2 interfaces. The PHY identifiers and radio settings come
# from sysfs and the driver. No hostapd configuration or credential is read.
QUERY = """
set -eu
ap=ath3
phy=$(basename "$(readlink -f /sys/class/net/$ap/phy80211)")
bhphy=$(basename "$(readlink -f /sys/class/net/$1/phy80211)")
echo "$phy $bhphy"
cat /proc/sys/kernel/random/boot_id
iw dev "$ap" info
hostapd_cli -p /var/run/hostapd-wifi3 -i "$ap" status | grep -E '^(state|freq|beacon_int|bssid\\[0\\]|num_sta\\[0\\])='
iw phy "$phy" info | sed -n '/valid interface combinations:/,/^$/p'
echo interfaces
iw dev
"""


def inventory(host, sock, backhaul):
    if host.startswith('-'):
        raise ValueError('invalid SSH destination')
    args = ['ssh', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=5']
    if sock:
        args.extend(['-S', sock])
    raw = subprocess.run(args + [host, 'sh', '-s', '--', backhaul], input=QUERY,
                         capture_output=True, text=True, timeout=15, check=True).stdout
    header, interfaces = raw.split('\ninterfaces\n', 1)
    first, boot, rest = header.split('\n', 2)
    phy, bhphy = first.split()
    if not all(re.fullmatch(r'phy\d+', value) for value in (phy, bhphy)):
        raise ValueError('missing PHY identity')

    def field(regex):
        match = re.search(regex, rest, re.M)
        if not match:
            raise ValueError('incomplete T2 inventory: ' + regex)
        return match[1]

    channel = re.search(r'channel \d+ \((\d+) MHz\), width: (\d+) MHz, center1: (\d+) MHz', rest)
    if not channel:
        raise ValueError('missing primary channel, width or center')
    rows = re.search(r'^phy#' + phy[3:] + r'\n(.*?)(?=^phy#|\Z)', interfaces, re.S | re.M)
    if not rows:
        raise ValueError('radio absent from iw dev')
    types = re.findall(r'^\s+type (\S+)\s*$', rows[1], re.M)
    if not types or len(types) != len(re.findall(r'^\s+Interface \S+', rows[1], re.M)):
        raise ValueError('incomplete interface mode inventory')
    # Parse the simultaneous AP+STA combination emitted by this QSDK. Leave
    # unfamiliar combinations unqualified instead of combining separate rows.
    combo = re.search(r'#\{ AP \} <= (\d+), #\{ managed \} <= (\d+), #\{ monitor \} <= (\d+),\s+total <= (\d+), #channels <= 1, STA/AP BI must match', rest)
    if not combo or any(t not in ('AP', 'managed', 'monitor') for t in types):
        raise ValueError('unrecognized QSDK interface combination')
    return dict(boot=boot, phy=phy, backhaul_phy=bhphy, frequency=int(channel[1]),
                width=int(channel[2]), center=int(channel[3]), ap_state=field(r'^state=(\w+)$'),
                ap_frequency=int(field(r'^freq=(\d+)$')), bssid=field(r'^bssid\[0\]=([0-9a-f:]+)$'),
                beacon_interval=int(field(r'^beacon_int=(\d+)$')),
                clients=int(field(r'^num_sta\[0\]=(\d+)$')), interface_types=types,
                limits=dict(zip(('AP', 'managed', 'monitor', 'total'), map(int, combo.groups()))))


def assess(ap, sta):
    failures = []
    for role, node, extra in [('AP', ap, 'AP'), ('station', sta, 'managed')]:
        if node['phy'] == node['backhaul_phy']:
            failures.append(role + ' shares the backhaul PHY')
        if node['ap_state'] != 'ENABLED' or node['frequency'] != node['ap_frequency'] or node['clients']:
            failures.append(role + ' stock AP is inactive, occupied or reports conflicting frequency')
        types = node['interface_types'] + [extra]
        if len(types) > node['limits']['total'] or any(
                types.count(t) > node['limits'][t] for t in ('AP', 'managed', 'monitor')):
            failures.append(role + ' would exceed its interface limits')
    if ap['boot'] == sta['boot'] or ap['bssid'] == sta['bssid']:
        failures.append('endpoints are not distinct')
    if ap['frequency'] != sta['frequency'] or ap['beacon_interval'] != sta['beacon_interval']:
        failures.append('primary channels or beacon intervals differ')
    return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root', help='root AP SSH destination')
    parser.add_argument('relay', help='relay station SSH destination')
    parser.add_argument('--root-socket')
    parser.add_argument('--relay-socket')
    args = parser.parse_args()
    with ThreadPoolExecutor(max_workers=2) as pool:
        ap = pool.submit(inventory, args.root, args.root_socket, 'wmbh0')
        sta = pool.submit(inventory, args.relay, args.relay_socket, 'wmbhsta0')
        ap, sta = ap.result(), sta.result()
    failures = assess(ap, sta)
    print(json.dumps(dict(root=ap, relay=sta, reasons=failures,
                          candidate_for_guarded_vif_admission=not failures), indent=2))
    return int(bool(failures))


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (ValueError, subprocess.SubprocessError, OSError) as exc:
        sys.exit(str(exc))
