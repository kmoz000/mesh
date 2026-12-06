#!/usr/bin/env python3
"""Disposable localhost SSH/ProxyCommand lifecycle faults for inert inventory."""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import os
from pathlib import Path
import re
import shlex
import signal
import stat
import subprocess
import sys
import threading
import time

SOURCE_SHA = '233cd138d78082ceccb18195b3b036fdf6f0dc5d5ecdd3324ede94571e47fcc2'
SENTINEL = 'I_ACKNOWLEDGE_READER_INVENTORY_LOOPBACK_ONLY\n'


def load_source():
    path = Path(__file__).with_name('t2_relay51_tmpfs_reader_inventory.py')
    if hashlib.sha256(path.read_bytes()).hexdigest() != SOURCE_SHA:
        raise RuntimeError('source_pin')
    spec = importlib.util.spec_from_file_location('inventory', path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    if module.LIVE_READONLY_ADMISSION:
        raise RuntimeError('live_admission_enabled')
    return module


def check_private(path: Path, mode: int) -> None:
    info = path.lstat()
    if (info.st_uid != os.getuid() or stat.S_IMODE(info.st_mode) != mode or
        (stat.S_ISREG(info.st_mode) and info.st_nlink != 1)):
        raise RuntimeError('private_identity:' + path.name)


def wait_group_gone(module, pid: int, seconds: float) -> bool:
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if module.group_settled(pid, 0.3):
            return True
    return False


def run(args) -> None:
    root = Path(os.environ['RUNNER_TEMP']).resolve()
    out = Path(args.out)
    if out.parent != root / 'reader-inventory-loopback' or out.name != 'cases':
        raise RuntimeError('out_path')
    for path in (out.parent, out):
        check_private(path, 0o700)
    for path in (Path(args.key), Path(args.known), Path(args.sentinel)):
        if path.parent != out.parent or path.is_symlink():
            raise RuntimeError('fixture_input_path')
        check_private(path, 0o600)
    if Path(args.sentinel).read_text() != SENTINEL:
        raise RuntimeError('sentinel')
    if Path(args.known).read_text().count('\n') != 1 or not Path(args.known).read_text().startswith('[127.0.0.1]:22229 '):
        raise RuntimeError('known_host_not_loopback_only')
    net = subprocess.run(['ip', '-4', '-o', 'addr', 'show'], capture_output=True, timeout=3)
    if (net.returncode or len(net.stdout) > 16384 or
        re.search(rb'10\.255\.255\.|192\.168\.24\.|\b(?:wmbh\d+|ath\d+|eth5)\b', net.stdout)):
        raise RuntimeError('target_network_refused')
    module = load_source()
    base = ['ssh', '-F', '/dev/null', '-i', args.key, '-p', '22229',
            '-o', 'IdentitiesOnly=yes', '-o', 'BatchMode=yes',
            '-o', 'PasswordAuthentication=no', '-o', 'StrictHostKeyChecking=yes',
            '-o', f'UserKnownHostsFile={args.known}', '-o', 'GlobalKnownHostsFile=/dev/null',
            '-o', 'ForwardAgent=no', '-o', 'ClearAllForwardings=yes',
            '-o', 'ControlMaster=no', '-o', 'ConnectTimeout=2']

    def argv(tail: str = '') -> list[str]:
        proxy = 'sh -c ' + shlex.quote('exec nc 127.0.0.1 22229')
        ssh = [*base, '-o', 'HostKeyAlias=[127.0.0.1]:22229',
               '-o', f'ProxyCommand={proxy}', f'{args.user}@127.0.0.1', 'sh -s']
        if not tail:
            return ssh
        # The old ProxyCommand tail was terminated by ssh itself, so it did
        # not exercise a delayed inherited output FD. Keep the real proxy in
        # the same group and add a separate finite descendant after ssh rc0.
        script = '"$@"; rc=$?; (sleep ' + tail + '; printf LATE_LOCAL >&2) & exit "$rc"'
        return ['sh', '-c', script, 'inventory-local-tail', *ssh]

    def case(name: str, command: str, tail: str = '', timeout: float = 5.0,
             interrupt: bool = False, expect: str = 'success') -> None:
        stage = out / name
        stage.mkdir(mode=0o700, exist_ok=False)
        module.ssh_argv = lambda: argv(tail)
        module.REMOTE = command
        module.SSH_TIMEOUT = timeout
        module.ABORT = False
        prior = signal.getsignal(signal.SIGTERM)
        if interrupt:
            signal.signal(signal.SIGTERM, lambda signum, frame: setattr(module, 'ABORT', True))
            timer = threading.Timer(0.25, lambda: os.kill(os.getpid(), signal.SIGTERM))
            timer.start()
        try:
            try:
                rc, raw, err = module.ssh(stage, 1)
            except BaseException as exc:
                result = type(exc).__name__ + ':' + str(exc)
                raw = b''; err = b''; rc = -999
            else:
                result = 'success'
        finally:
            if interrupt:
                timer.join(timeout=1)
                signal.signal(signal.SIGTERM, prior)
        owner = (stage / 'sample1.owner').read_text()
        found = re.fullmatch(r'pid=(\d+) pgid=(\d+)\n', owner)
        if not found or found.group(1) != found.group(2):
            raise RuntimeError('owner_shape:' + name)
        pid = int(found.group(1))
        (stage / 'case.result').write_text(result + '\n')
        try:
            if expect == 'success':
                if result != 'success' or rc != 0 or b'OK' not in raw or not wait_group_gone(module, pid, 2):
                    raise RuntimeError('success_case:' + name + ':' + result)
                if tail and b'LATE_LOCAL' not in err:
                    raise RuntimeError('late_output_missing')
                if (stage / 'sample1.remote_unresolved').exists():
                    raise RuntimeError('false_remote_unresolved')
            elif expect == 'unresolved':
                if (result != 'RuntimeError:local_ssh_group_unresolved' or
                    not (stage / 'sample1.local_unresolved').is_file() or
                    not (stage / 'sample1.remote_unresolved').is_file()):
                    raise RuntimeError('unresolved_case:' + result)
            else:
                if result == 'success' or not (stage / 'sample1.remote_unresolved').is_file():
                    raise RuntimeError('failure_case:' + name + ':' + result)
        finally:
            # The loopback tail is a direct fixture descendant with a finite
            # 10 s lifetime. Never signal a departed leader's reused PGID.
            if not wait_group_gone(module, pid, 12):
                raise RuntimeError('fixture_local_group_not_terminal:' + name)
        print('inventory_' + name + '=passed', flush=True)

    case('normal', "printf 'OK\\n'\n")
    case('late_output', "printf 'OK\\n'\n", tail='0.25')
    case('timeout', 'sleep 10\n', timeout=1.0, expect='failure')
    case('sigterm', "sleep 1; printf 'OK\\n'\n", interrupt=True, expect='failure')
    case('leader_exit', "printf 'OK\\n'\n", tail='10', expect='unresolved')
    print('inventory_loopback_all=passed', flush=True)


if __name__ == '__main__':
    p = argparse.ArgumentParser()
    p.add_argument('--out', required=True)
    p.add_argument('--key', required=True)
    p.add_argument('--known', required=True)
    p.add_argument('--sentinel', required=True)
    p.add_argument('--user', required=True)
    a = p.parse_args()
    run(a)
