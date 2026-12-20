#!/usr/bin/env python3
"""Check preserved procd/argv receipts from isolated OpenWrt reboot trial."""
import argparse
import re
from pathlib import Path


def read(path):
    text = Path(path).read_text()
    boot = re.search(r'^boot_id=([0-9a-f-]{36})$', text, re.M)
    pid = re.search(r'^pid=(\d+)$', text, re.M)
    if not boot or not pid or '"running": true' not in text or 'enabled=yes' not in text:
        raise ValueError(f'incomplete running procd receipt: {path}')
    argv = text.split(pid.group(0) + '\n', 1)[1].split('\n{', 1)[0].splitlines()
    hashes = dict((name, digest) for digest, name in re.findall(
        r'^([0-9a-f]{64})\s+(/\S+)$', text, re.M))
    return boot.group(1), argv, hashes, text


def verify(folder):
    a, b, revoked, c = (read(Path(folder) / name) for name in
                         ('boot1.txt', 'boot2.txt', 'revoked.txt', 'boot3-revoked.txt'))
    if len({a[0], b[0], c[0]}) != 3 or revoked[0] != b[0]:
        raise ValueError('kernel boot IDs did not show two real reboots')
    for row in (a, b):
        if not all(x in row[1] for x in ('-protocol-v3-experimental',
                                         '-auto-parent-experimental',
                                         '-remote-parent-proof-experimental',
                                         '-parent-admin-stations-file')):
            raise ValueError('guarded admin mode was not active on both boots')
        if '-parent-stations-file' in row[1]:
            raise ValueError('boot receipt unexpectedly selected')
    for row in (revoked, c):
        if any(x in row[1] for x in ('-protocol-v3-experimental',
                                     '-auto-parent-experimental',
                                     '-parent-admin-stations-file',
                                     '-parent-stations-file')):
            raise ValueError('revoked node kept parent actor enabled')
    if 'administrative station binding names an unauthorized node' not in revoked[3]:
        raise ValueError('missing independent revoked-node preflight rejection')
    fixed = ('/usr/sbin/cameshd', '/etc/init.d/wmeshd', '/etc/config/wmesh',
             '/etc/wmeshd/admin-stations.json')
    if any(len({row[2].get(name) for row in (a, b, revoked, c)}) != 1 for name in fixed):
        raise ValueError('installed binary/config/admin mapping changed during trial')
    agent = '/etc/wmeshd/agents.txt'
    if a[2].get(agent) != b[2].get(agent) or revoked[2].get(agent) != c[2].get(agent) or (
        a[2].get(agent) == c[2].get(agent)):
        raise ValueError('agent revocation was not persisted')
    return f'PASS boots={a[0]},{b[0]},{c[0]}; guarded=2; revoked_fallback=2'


if __name__ == '__main__':
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('receipt_dir')
    print(verify(ap.parse_args().receipt_dir))
