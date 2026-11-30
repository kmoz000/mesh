#!/usr/bin/env python3
"""Fault tests for the actual same-br-lan shell guard in an isolated container.

Only absolute hardware paths and commands are redirected. The shell control flow,
watchdog, restore, and boot actions are executed from the supplied guard source.
"""
import hashlib
import os
import secrets
from pathlib import Path
import shutil
import subprocess
import time

ROOT = Path('/tmp/mock')
STATE = Path('/root/wmesh-same-t1')
CONFIG = Path('/etc/config/dhcp')
GENERATED = Path('/var/etc/dnsmasq.conf.cfg01411c')
ACTIVE = Path('/etc/wmesh-same.active')
OLD_POOL = 'dhcp-range=set:lan,192.168.200.127,192.168.200.251,255.255.255.0,12h\n'
SHIM = Path('/tmp/mock/bin')
GUARD = Path('/root/guard.sh')


def put(path, value=''):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(value)


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest() + '\n'


def run(*args, ok=True, env=None):
    current = os.environ.copy()
    current['PATH'] = str(SHIM) + ':' + current['PATH']
    if env:
        current.update(env)
    p = subprocess.run(args, env=current, text=True, capture_output=True, timeout=12)
    if ok and p.returncode:
        raise AssertionError(f'{args}: exit {p.returncode}\n{p.stdout}\n{p.stderr}')
    return p


def setup_shims():
    SHIM.mkdir(parents=True, exist_ok=True)
    shim = SHIM / 'mock'
    shim.write_text('''#!/bin/sh
name=${0##*/}
case "$name" in
ip)
  case "$*" in
    '-o -4 addr show dev br-lan')
      echo '1: br-lan inet 192.168.200.2/24 brd 192.168.200.255 scope global br-lan'
      [ ! -e /tmp/mock/alias ] || echo '1: br-lan inet 192.168.201.1/24 scope global secondary br-lan'
      ;;
    'netns list') [ ! -e /tmp/mock/ns ] || echo 'vst1 (id: 1)' ;;
    'link show hst1') [ -e /tmp/mock/veth ] ;;
    '-4 route show 192.168.201.0/24') [ ! -e /tmp/mock/root-mode ] || echo '192.168.201.0/24 via 10.98.98.2 dev br-lan' ;;
    '-4 route show default') [ ! -e /tmp/mock/root-mode ] || echo 'default via 192.168.1.1 dev eth0' ;;
    '-4 addr show dev br-lan') [ ! -e /tmp/mock/root-mode ] || echo 'inet 192.168.200.1/24 brd 192.168.200.255 scope global br-lan' ;;
    '-4 route get 10.98.98.2 from 10.98.98.1') [ ! -e /tmp/mock/root-mode ] || echo '10.98.98.2 dev br-lan src 10.98.98.1' ;;
    '-4 route get 10.255.255.39 from 10.255.255.38') [ ! -e /tmp/mock/root-mode ] || echo '10.255.255.39 dev wantastic0 src 10.255.255.38' ;;
    '-4 route get 192.168.201.10 from 10.98.98.1') [ ! -e /tmp/mock/root-mode ] || echo '192.168.201.10 via 10.98.98.2 dev br-lan src 10.98.98.1' ;;
    '-4 addr del 192.168.201.1/24 dev br-lan') rm -f /tmp/mock/alias ;;
    'netns del vst1') rm -f /tmp/mock/ns ;;
    'link del hst1') rm -f /tmp/mock/veth ;;
    *) exit 0 ;;
  esac ;;
iptables) exit 1 ;;
uci)
  case "$*" in
    '-q get dhcp.lan.ignore') sed -n 's/^ignore=//p' /etc/config/dhcp ;;
    '-q get dhcp.lan.start') echo 127 ;;
    '-q get dhcp.lan.limit') echo 125 ;;
    *) exit 1 ;;
  esac ;;
pidof) [ -e /tmp/mock/dnsmasq-running ] && echo 1234 ;;
*) exit 1 ;;
esac
''')
    shim.chmod(0o755)
    for name in ('ip', 'iptables', 'uci', 'pidof'):
        (SHIM / name).symlink_to(shim)
    service = Path('/etc/init.d/dnsmasq')
    put(service, '''#!/bin/sh
echo "$* ready=$([ -e /tmp/mock/br-ready ] && echo yes || echo no)" >> /tmp/mock/service.log
case "$1" in
  restart)
    if [ -e /tmp/mock/br-ready ]; then
      echo 'dhcp-range=set:lan,192.168.200.127,192.168.200.251,255.255.255.0,12h' > /var/etc/dnsmasq.conf.cfg01411c
      : > /tmp/mock/dnsmasq-running
      exit 0
    fi
    exit 1 ;;
esac
exit 1
''')
    service.chmod(0o755)


def setup_guard():
    source = Path('/source/guard.sh').read_text()
    source = source.replace('/proc/sys/kernel/random/boot_id', '/tmp/mock/proc/boot_id')
    source = source.replace('/proc/uptime', '/tmp/mock/proc/uptime')
    source = source.replace('/sys/class/net/', '/tmp/mock/sys/class/net/')
    GUARD.write_text(source)
    GUARD.chmod(0o700)
    put(ROOT / 'proc/boot_id', 'boot-a\n')
    put(ROOT / 'proc/uptime', '1000.00 1000.00\n')
    put(ROOT / 'sys/class/net/br-lan/ifindex', '4\n')
    put(ROOT / 'sys/class/net/wmbhsta0/ifindex', '5\n')
    put('/etc/config/network', 'network fixture\n')
    put('/usr/sbin/wmeshd', 'daemon fixture\n')
    setup_shims()


def reset_case(*, changed=True, alias=True, applied=False):
    shutil.rmtree(STATE, ignore_errors=True)
    STATE.mkdir(parents=True)
    for path in (ACTIVE, Path('/etc/rc.d/S14wmesh-same-restore'),
                 Path('/etc/rc.d/S95wmesh-same-verify'),
                 Path('/etc/init.d/wmesh-same-restore'),
                 Path('/etc/init.d/wmesh-same-verify'),
                 ROOT / 'alias', ROOT / 'ns', ROOT / 'veth',
                 ROOT / 'br-ready', ROOT / 'dnsmasq-running'):
        path.unlink(missing_ok=True)
    original = 'ignore=0\n'
    put(STATE / 'dhcp', original)
    put(STATE / 'dhcp.sha', sha(STATE / 'dhcp'))
    put(CONFIG, 'ignore=1\n' if changed else original)
    put(GENERATED, '' if changed else OLD_POOL)
    put(STATE / 'active')
    put(STATE / 'boot', 'boot-a\n')
    put(STATE / 'seconds', '0\n')
    if applied:
        put(STATE / 'deadline', '1000\n')
    put(STATE / 'br.ifindex', '4\n')
    put(STATE / 'sta.ifindex', '5\n')
    put(STATE / 'network.sha', sha('/etc/config/network'))
    put(STATE / 'daemon.sha', sha('/usr/sbin/wmeshd'))
    put(STATE / 'trial.sha', sha(CONFIG))
    if applied:
        put(STATE / 'applied')
    if alias:
        put(ROOT / 'alias')
    put(ROOT / 'br-ready')
    put(ROOT / 'dnsmasq-running')
    put(ACTIVE, 't1\n')
    for hook in ('/etc/rc.d/S14wmesh-same-restore',
                 '/etc/rc.d/S95wmesh-same-verify',
                 '/etc/init.d/wmesh-same-restore',
                 '/etc/init.d/wmesh-same-verify'):
        put(hook, 'hook\n')


def restored():
    assert CONFIG.read_text() == 'ignore=0\n'
    assert OLD_POOL == GENERATED.read_text()
    assert not (ROOT / 'alias').exists()
    assert not ACTIVE.exists()
    assert not (STATE / 'active').exists()
    assert (STATE / 'restored').exists()


def test_killed_session_watchdog():
    reset_case(applied=True)
    # No initiating shell exists; the detached watcher must restore on deadline.
    run('/bin/sh', str(GUARD), 'watch', 't1')
    restored()
    print('PASS killed initiating session: watcher restored stock DHCP and alias')


def test_predicate_diagnostic_and_cleanup_race():
    reset_case(applied=True)
    put(STATE / 'deadline', '1100\n')
    put(STATE / 'boot', 'different-boot\n')
    p = run('/bin/sh', str(GUARD), 'check', 't1', ok=False)
    assert p.returncode != 0, 'failed path must never report healthy'
    assert 'predicate_failed:path_boot' in (STATE / 'timeline').read_text()
    # A concurrent explicit restore marks cleanup during an in-flight
    # predicate. The watcher must record the race without declaring drift.
    slow_cat = SHIM / 'cat'
    slow_cat.write_text('#!/bin/sh\ncase "$1" in /tmp/mock/proc/boot_id) sleep 1;; esac\nexec /bin/cat "$@"\n')
    slow_cat.chmod(0o755)
    proc = subprocess.Popen(['/bin/sh', str(GUARD), 'watch', 't1'],
                            env={**os.environ, 'PATH': str(SHIM) + ':' + os.environ['PATH']},
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        for _ in range(30):
            if (STATE / 'watch.ready').exists():
                break
            time.sleep(0.05)
        assert (STATE / 'watch.ready').exists(), 'watcher did not start'
        time.sleep(0.2)
        put(STATE / 'cleaning')
        (STATE / 'active').unlink()
        stdout, stderr = proc.communicate(timeout=5)
        assert proc.returncode == 0, (stdout, stderr)
        events = (STATE / 'events').read_text() if (STATE / 'events').exists() else ''
        timeline = (STATE / 'timeline').read_text()
        assert 'drift' not in events and 'watch_cleanup_race' in timeline, (events, timeline)
    finally:
        slow_cat.unlink(missing_ok=True)
        if proc.poll() is None:
            proc.kill()
            proc.communicate()
    print('PASS predicate diagnostics and concurrent cleanup marker race')


def test_partial_add():
    reset_case(applied=False)
    run('/bin/sh', str(GUARD), 'watch', 't1')
    restored()
    print('PASS partial alias/UCI add: watcher restored before applied marker')


def test_restore_retry_after_service_failure():
    reset_case(applied=True)
    (ROOT / 'br-ready').unlink()
    proc = subprocess.Popen(['/bin/sh', str(GUARD), 'restore', 't1'],
                            env={**os.environ, 'PATH': str(SHIM) + ':' + os.environ['PATH']},
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    time.sleep(0.3)
    assert proc.poll() is None, 'restore should retry after dnsmasq restart failure'
    assert ACTIVE.exists(), 'marker must persist during failed restore'
    put(ROOT / 'br-ready')
    stdout, stderr = proc.communicate(timeout=7)
    assert proc.returncode == 0, (stdout, stderr)
    restored()
    print('PASS restore retry: transient dnsmasq failure retained marker and released lock')


def test_postboot_delay():
    reset_case(applied=True)
    (ROOT / 'br-ready').unlink()
    (ROOT / 'dnsmasq-running').unlink()
    put(GENERATED, '')
    put(ROOT / 'proc/boot_id', 'boot-b\n')
    run('/bin/sh', str(GUARD), 'boot', 't1')
    assert CONFIG.read_text() == 'ignore=0\n'
    assert ACTIVE.exists(), 'boot must retain marker until runtime is verified'
    # Reboot discards the temporary alias. The late verifier waits for br-lan.
    (ROOT / 'alias').unlink(missing_ok=True)
    proc = subprocess.Popen(['/bin/sh', str(GUARD), 'postboot_wait', 't1'],
                            env={**os.environ, 'PATH': str(SHIM) + ':' + os.environ['PATH']},
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    time.sleep(0.3)
    assert ACTIVE.exists(), 'must not clear marker while br-lan/dnsmasq are absent'
    put(ROOT / 'br-ready')
    # Advance the monotonic fixture beyond the throttled restart deadline.
    put(ROOT / 'proc/uptime', '1011.00 1011.00\n')
    try:
        stdout, stderr = proc.communicate(timeout=7)
    except subprocess.TimeoutExpired:
        proc.kill()
        stdout, stderr = proc.communicate()
        log = (ROOT / 'service.log').read_text() if (ROOT / 'service.log').exists() else ''
        raise AssertionError(f'postboot stuck: generated={GENERATED.read_text()!r} config={CONFIG.read_text()!r} br={(ROOT / "br-ready").exists()} dns={(ROOT / "dnsmasq-running").exists()} service={log!r} stdout={stdout!r} stderr={stderr!r}')
    assert proc.returncode == 0, (stdout, stderr)
    restored()
    print('PASS delayed postboot br-lan/dnsmasq: marker retained then verified')


def test_root_deadline_gate():
    now = str(int(time.time()))
    env = {'WMESH_SAME_APPLY': 'YES',
           'WMESH_SAME_OWNER_TOKEN': secrets.token_hex(8),
           'WMESH_ROOT_GUARD_CHECKED_EPOCH': now}
    for remaining in ('109', '0'):
        p = run('/bin/sh', str(GUARD), 'start', 't1', '75', ok=False,
                env={**env, 'WMESH_ROOT_GUARD_REMAINING_S': remaining})
        assert 'root_guard_deadline' in p.stderr, p.stderr
    p = run('/bin/sh', str(GUARD), 'start', 't1', '75', ok=False,
            env={**env, 'WMESH_ROOT_GUARD_REMAINING_S': '110'})
    assert 'root_guard_deadline' not in p.stderr, p.stderr
    assert p.returncode != 0, 'fixture preflight should stop before any mutation'
    assert CONFIG.read_text() == 'ignore=0\n'
    print('PASS root/relay deadline: insufficient remaining time rejected before mutation')


def test_root_guard_monotonic_deadline():
    source = Path('/source/root-guard.sh').read_text()
    source = source.replace('/proc/sys/kernel/random/boot_id', '/tmp/mock/proc/boot_id')
    source = source.replace('/proc/uptime', '/tmp/mock/proc/uptime')
    root_script = Path('/root/root-guard.sh')
    root_script.write_text(source)
    root_script.chmod(0o700)
    state = Path('/tmp/wmesh-dhcp-root-t1')
    state.mkdir(parents=True, exist_ok=True)
    put(ROOT / 'root-mode')
    put(ROOT / 'proc/boot_id', 'boot-a\n')
    put(state / 'boot', 'boot-a\n')
    put(state / 'network.sha', sha('/etc/config/network'))
    put(state / 'dhcp.sha', sha(CONFIG))
    put(state / 'daemon.sha', sha('/usr/sbin/wmeshd'))
    put(state / 'active')
    put(state / 'applied')
    put(state / 'armed.uptime', '1000\n')
    put(ROOT / 'proc/uptime', '1011.00 1011.00\n')
    p = run('/bin/sh', str(root_script), 'deadline', 'root', 't1')
    assert 'root_guard_remaining_s=109' in p.stdout, p.stdout
    put(ROOT / 'proc/uptime', '1120.00 1120.00\n')
    p = run('/bin/sh', str(root_script), 'deadline', 'root', 't1', ok=False)
    assert p.returncode != 0, 'expired root guard must reject receipt'
    print('PASS root guard monotonic deadline: exact remaining time and expiry')


if __name__ == '__main__':
    setup_guard()
    test_killed_session_watchdog()
    test_predicate_diagnostic_and_cleanup_race()
    test_partial_add()
    test_restore_retry_after_service_failure()
    test_postboot_delay()
    test_root_deadline_gate()
    test_root_guard_monotonic_deadline()
