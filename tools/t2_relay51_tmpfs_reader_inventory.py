#!/usr/bin/env python3
"""Inert, bounded .51 tmpfs owner/reader inventory over pinned wired SSH."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess
import time

LIVE_READONLY_ADMISSION = False  # Separate source review before any T2 call.
REPO = Path('/Users/kimo/wantasticmesh')
KEY = Path('/Users/kimo/.ssh/wantastic_t2_lab_rsa')
KNOWN = REPO / 'docs/validation/evidence/t2-matched-inert-preflight-verify3-2026-12-05/known_hosts.pinned'
KNOWN_SHA = '86f49f1e26e9984368ed0963a710b9745e17768c508dbf78b5e48954a287bdf6'
OUT = Path('/Users/kimo/.local/state/wmesh-tmpfs-reader-inventory/2026-12-06-attempt1')
SAMPLES = 2
GAP_SECONDS = 30
SSH_TIMEOUT = 20
MAX_STDOUT = 96 * 1024
MAX_STDERR = 4096
ABORT = False

REMOTE = r'''set -eu
printf 'boot='; cat /proc/sys/kernel/random/boot_id
printf 'utc='; date -u +%Y-%m-%dT%H:%M:%SZ
printf 'tmp_mount='; stat -c '%d:%i %a %u %F' /tmp
printf 'log_path='; stat -c '%d:%i %s %h %a %u %b' /tmp/log/all.log
printf 'tmp_df='; df -Pk /tmp | tail -1
set -- $(pidof rsyslogd)
[ "$#" -eq 1 ]
writer=$1
printf 'writer_pid=%s\n' "$writer"
printf 'writer_stat='; cat "/proc/$writer/stat"
printf 'writer_exe='; readlink "/proc/$writer/exe"
printf 'writer_fd11='; stat -Lc '%d:%i %s %h %a %u' "/proc/$writer/fd/11"
printf 'writer_fd11_target='; readlink "/proc/$writer/fd/11"
printf 'writer_fd11_flags='; awk '$1=="flags:" {print $2}' "/proc/$writer/fdinfo/11"
printf 'space_mem='; awk '/^(MemAvailable|SwapFree):/ {printf "%s=%s ", $1,$2} END {print ""}' /proc/meminfo
printf 'tmp_selected_log_run='; du -sk /tmp/log /tmp/run 2>/dev/null
ino=$(stat -c %i /tmp/log/all.log)
dev=$(stat -c %d /tmp/log/all.log)
tmpdev=$(stat -c %d /tmp)
[ "$dev" = "$tmpdev" ]
mountpair=$(awk '$5=="/tmp" {print $3}' /proc/self/mountinfo)
case "$mountpair" in *:*) ;; *) printf 'mountpair_unavailable\n'; exit 3;; esac
major=${mountpair%%:*}; minor=${mountpair#*:}
mapdev=$(printf '%02x:%02x' "$major" "$minor")
printf 'scan_begin inode=%s dev=%s\n' "$ino" "$dev"
np=0; nf=0; errors=0; truncated=0
for p in /proc/[0-9]*; do
  [ -d "$p" ] || continue
  np=$((np+1)); [ "$np" -le 256 ] || { printf 'scan_overflow=pids\n'; exit 3; }
  [ -r "$p/stat" ] || { errors=$((errors+1)); continue; }
  pid=${p#/proc/}
  [ -r "$p/fd" ] && [ -x "$p/fd" ] || { errors=$((errors+1)); continue; }
  for f in "$p"/fd/*; do
    [ "$f" = "$p/fd/*" ] && continue
    [ -L "$f" ] || { errors=$((errors+1)); continue; }
    nf=$((nf+1)); [ "$nf" -le 8192 ] || { printf 'scan_overflow=fds\n'; exit 3; }
    pair=$(stat -Lc '%d:%i' "$f" 2>/dev/null) || { errors=$((errors+1)); continue; }
    [ "$pair" = "$dev:$ino" ] || continue
    target=$(readlink "$f" 2>/dev/null) || { errors=$((errors+1)); continue; }
        printf 'reader_fd pid=%s fd=%s pair=%s target=%s\n' "$pid" "${f##*/}" "$pair" "$target"
        printf 'reader_stat pid=%s ' "$pid"; cat "$p/stat" || errors=$((errors+1))
        printf 'reader_exe pid=%s ' "$pid"; readlink "$p/exe" || errors=$((errors+1))
        printf 'reader_fdinfo pid=%s fd=%s ' "$pid" "${f##*/}"
        awk '/^(flags|pos|mnt_id|ino):/ {printf "%s%s ",$1,$2} END {print ""}' "$p/fdinfo/${f##*/}" || errors=$((errors+1))
  done
  if [ -r "$p/maps" ]; then
    map_prefix=$(head -c 65537 "$p/maps" 2>/dev/null) || { errors=$((errors+1)); continue; }
    bytes=$(printf '%s' "$map_prefix" | wc -c)
    if [ "$bytes" -ge 65536 ]; then
      truncated=$((truncated+1))
      continue
    fi
    printf '%s\n' "$map_prefix" | awk -v ino="$ino" -v dev="$mapdev" '$4==dev && $5==ino {print "reader_map pid=" pid " " $0}' pid="$pid" || errors=$((errors+1))
  else
    errors=$((errors+1))
  fi
done
printf 'scan_end pids=%s fds=%s errors=%s maps_over64k=%s\n' "$np" "$nf" "$errors" "$truncated"
set -- $(pidof rsyslogd)
[ "$#" -eq 1 ] && [ "$1" = "$writer" ]
printf 'writer_stat_end='; cat "/proc/$writer/stat"
printf 'writer_exe_end='; readlink "/proc/$writer/exe"
printf 'writer_fd11_end='; stat -Lc '%d:%i %s %h %a %u' "/proc/$writer/fd/11"
printf 'writer_fd11_flags_end='; awk '$1=="flags:" {print $2}' "/proc/$writer/fdinfo/11"
printf 'log_path_end='; stat -c '%d:%i %s %h %a %u %b' /tmp/log/all.log
printf 'boot_end='; cat /proc/sys/kernel/random/boot_id
'''


def save(out: Path, name: str, raw: bytes) -> str:
    fd = os.open(out / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        os.fchmod(fd, 0o600)
        if os.write(fd, raw) != len(raw):
            raise RuntimeError('short_local_write')
        os.fsync(fd)
    finally:
        os.close(fd)
    dirfd = os.open(out, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(dirfd)
    finally:
        os.close(dirfd)
    return hashlib.sha256(raw).hexdigest()


def group_gone(pid: int) -> bool:
    try:
        os.killpg(pid, 0)
    except ProcessLookupError:
        return True
    return False


def group_members(pgid: int) -> list[int]:
    p = subprocess.run(['ps', '-A', '-o', 'pid=,pgid='], capture_output=True, timeout=2)
    if p.returncode or p.stderr or len(p.stdout) > 32768:
        raise RuntimeError('local_ps_unreadable')
    members = []
    for line in p.stdout.decode('ascii', 'strict').splitlines():
        pair = line.split()
        if len(pair) != 2 or not all(x.isdigit() for x in pair):
            raise RuntimeError('local_ps_shape')
        if int(pair[1]) == pgid:
            members.append(int(pair[0]))
    return members


def group_settled(pgid: int, seconds: float) -> bool:
    deadline = time.monotonic() + seconds
    clear = 0
    while time.monotonic() < deadline:
        if not group_members(pgid) and group_gone(pgid):
            clear += 1
            if clear >= 2:
                return True
        else:
            clear = 0
        time.sleep(0.1)
    return False


def drain_group(p: subprocess.Popen[bytes]) -> None:
    if p.poll() is None:
        if os.getpgid(p.pid) != p.pid:
            raise RuntimeError('local_group_identity')
        os.killpg(p.pid, signal.SIGKILL)
    elif group_settled(p.pid, 2.0):
        return
    else:
        raise RuntimeError('local_group_unowned_after_leader_exit')
    p.wait(timeout=5)
    if not group_settled(p.pid, 2.0):
        raise RuntimeError('local_group_unresolved')


def ssh_argv() -> list[str]:
    base = ['ssh', '-F', '/dev/null', '-i', str(KEY), '-p', '22001',
            '-o', 'IdentitiesOnly=yes', '-o', 'PreferredAuthentications=publickey',
            '-o', 'PasswordAuthentication=no', '-o', 'BatchMode=yes',
            '-o', 'ConnectTimeout=5', '-o', 'StrictHostKeyChecking=yes',
            '-o', f'UserKnownHostsFile={KNOWN}', '-o', 'GlobalKnownHostsFile=/dev/null',
            '-o', 'UpdateHostKeys=no', '-o', 'ForwardAgent=no',
            '-o', 'ClearAllForwardings=yes', '-o', 'RequestTTY=no',
            '-o', 'ControlMaster=no', '-o', 'HostKeyAlgorithms=+ssh-rsa',
            '-o', 'PubkeyAcceptedAlgorithms=+ssh-rsa']
    proxy = shlex.join([*base, 'root@10.255.255.38', 'nc 192.168.24.245 22001'])
    return [*base, '-o', 'HostKeyAlias=[10.255.255.51]:22001',
            '-o', f'ProxyCommand={proxy}', 'root@192.168.24.245', 'sh -s']


def ssh(out: Path, index: int) -> tuple[int, bytes, bytes]:
    cmd = ssh_argv()
    out_fd = os.open(out / f'sample{index}.stdout', os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        err_fd = os.open(out / f'sample{index}.stderr', os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    except BaseException:
        os.close(out_fd)
        raise
    p: subprocess.Popen[bytes] | None = None
    try:
        with os.fdopen(out_fd, 'wb') as stdout, os.fdopen(err_fd, 'wb') as stderr:
            oldmask = signal.pthread_sigmask(signal.SIG_BLOCK, (signal.SIGINT, signal.SIGTERM, signal.SIGHUP))
            try:
                bounded = ['/bin/sh', '-c', 'set -eu; ulimit -f 192; exec "$@"', 'inventory-ssh', *cmd]
                p = subprocess.Popen(bounded, stdin=subprocess.PIPE, stdout=stdout,
                                     stderr=stderr, start_new_session=True)
                save(out, f'sample{index}.owner', f'pid={p.pid} pgid={p.pid}\n'.encode())
            finally:
                signal.pthread_sigmask(signal.SIG_SETMASK, oldmask)
            p.communicate(input=REMOTE.encode(), timeout=SSH_TIMEOUT)
            if not group_settled(p.pid, 2.0):
                raise RuntimeError('local_proxy_unsettled')
            stdout.flush(); os.fsync(stdout.fileno())
            stderr.flush(); os.fsync(stderr.fileno())
        raw = (out / f'sample{index}.stdout').read_bytes()
        err = (out / f'sample{index}.stderr').read_bytes()
        if len(raw) > MAX_STDOUT or len(err) > MAX_STDERR or ABORT:
            raise RuntimeError('receipt_oversize_or_aborted')
        return p.returncode, raw, err
    except BaseException as exc:
        if p is not None:
            save(out, f'sample{index}.remote_unresolved',
                 f'remote_terminal=unverified local_pid={p.pid}\n'.encode())
            try:
                drain_group(p)
            except BaseException as drain_exc:
                save(out, f'sample{index}.local_unresolved',
                     (f'pid={p.pid} pgid={p.pid} reason={type(drain_exc).__name__}:{drain_exc}\n').encode())
                raise RuntimeError('local_ssh_group_unresolved') from exc
        raise


def one_line(raw: str, key: str) -> str:
    values = re.findall(r'^' + re.escape(key) + r'=(.*)$', raw, re.M)
    if len(values) != 1:
        raise RuntimeError('missing_or_duplicate_' + key)
    return values[0]


def proc_start(raw: str, pid: int) -> int:
    if not raw.startswith(f'{pid} (') or ') ' not in raw:
        raise RuntimeError('writer_stat_shape')
    fields = raw.rsplit(') ', 1)[1].split()
    if len(fields) < 20 or not fields[19].isdigit() or int(fields[19]) <= 0:
        raise RuntimeError('writer_start_shape')
    return int(fields[19])


def main() -> None:
    if not LIVE_READONLY_ADMISSION:
        raise RuntimeError('read_only_target_admission_disabled')
    if KEY.is_symlink() or not KEY.is_file() or KEY.stat().st_mode & 0o077:
        raise RuntimeError('key_identity')
    if KNOWN.is_symlink() or not KNOWN.is_file() or hashlib.sha256(KNOWN.read_bytes()).hexdigest() != KNOWN_SHA:
        raise RuntimeError('known_hosts_identity')
    parent = OUT.parent
    if parent.is_symlink() or not parent.is_dir() or parent.stat().st_uid != os.getuid() or parent.stat().st_mode & 0o077:
        raise RuntimeError('private_parent')
    OUT.mkdir(mode=0o700, exist_ok=False)
    def mark_abort(signum, frame):
        global ABORT
        ABORT = True
    signal.signal(signal.SIGINT, mark_abort)
    signal.signal(signal.SIGTERM, mark_abort)
    signal.signal(signal.SIGHUP, mark_abort)
    records = []
    boots = []
    identities = []
    for index in range(1, SAMPLES + 1):
        if ABORT:
            raise RuntimeError('interrupted_before_sample')
        began = time.monotonic_ns()
        rc, stdout, stderr = ssh(OUT, index)
        digest = hashlib.sha256(stdout).hexdigest()
        save(OUT, f'sample{index}.rc', f'{rc}\n'.encode())
        records.append({'index': index, 'monotonic_ns': began,
                        'rc': rc, 'stdout_sha256': digest})
        if rc:
            raise RuntimeError('remote_inventory_failed')
        raw = stdout.decode('utf-8', errors='strict')
        a = re.findall(r'^boot=([0-9a-f-]{36})$', raw, re.M)
        b = re.findall(r'^boot_end=([0-9a-f-]{36})$', raw, re.M)
        marker = re.findall(r'^scan_end pids=(\d+) fds=(\d+) errors=(\d+) maps_over64k=(\d+)$', raw, re.M)
        if len(a) != 1 or len(b) != 1 or a != b or len(marker) != 1:
            raise RuntimeError('inventory_shape')
        pid_raw = one_line(raw, 'writer_pid')
        if not pid_raw.isdigit() or int(pid_raw) <= 0:
            raise RuntimeError('writer_pid_shape')
        pid = int(pid_raw)
        start = proc_start(one_line(raw, 'writer_stat'), pid)
        if start != proc_start(one_line(raw, 'writer_stat_end'), pid):
            raise RuntimeError('writer_generation_changed')
        exe0 = one_line(raw, 'writer_exe')
        exe1 = one_line(raw, 'writer_exe_end')
        if exe0 != exe1 or not exe0.startswith('/') or not exe0.endswith('/rsyslogd'):
            raise RuntimeError('writer_executable_changed')
        flags0 = one_line(raw, 'writer_fd11_flags')
        flags1 = one_line(raw, 'writer_fd11_flags_end')
        if not re.fullmatch(r'0[0-7]+', flags0) or flags0 != flags1 or not int(flags0, 8) & 0o2000:
            raise RuntimeError('writer_fd_not_append')
        path0 = one_line(raw, 'log_path').split()
        path1 = one_line(raw, 'log_path_end').split()
        fd0 = one_line(raw, 'writer_fd11').split()
        fd1 = one_line(raw, 'writer_fd11_end').split()
        if (len(path0) != 6 or len(path1) != 6 or len(fd0) != 5 or len(fd1) != 5 or
            path0[0] != path1[0] or path0[0] != fd0[0] or fd0[0] != fd1[0] or
            path0[2:5] != path1[2:5] or fd0[2:] != fd1[2:] or
            not path0[1].isdigit() or not path1[1].isdigit() or
            int(path1[1]) < int(path0[1])):
            raise RuntimeError('log_inode_or_writer_fd_changed')
        boots.append(a[0])
        identities.append((pid, start, path0[0]))
        if marker[0][2] != '0' or marker[0][3] != '0':
            raise RuntimeError('reader_scan_inconclusive')
        if index < SAMPLES:
            time.sleep(GAP_SECONDS)
    if ABORT or len(set(boots)) != 1 or len(set(identities)) != 1:
        raise RuntimeError('boot_writer_changed_or_interrupted')
    summary = {'scope': 'read_only_inventory_not_floor_proof',
               'boot_sha256': hashlib.sha256(boots[0].encode()).hexdigest(),
               'samples': records}
    save(OUT, 'summary.json', (json.dumps(summary, sort_keys=True) + '\n').encode())
    manifest = '\n'.join(f'{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}'
                         for path in sorted(OUT.iterdir()) if path.name != 'SHA256SUMS') + '\n'
    save(OUT, 'SHA256SUMS', manifest.encode())
    if ABORT:
        raise RuntimeError('interrupted_before_completion')
    fd = os.open(OUT, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
    print('read_only_inventory_complete')


if __name__ == '__main__':
    main()
