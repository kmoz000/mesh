#!/usr/bin/env python3
"""Disposable Linux tmpfs hole-punch mechanics fixture. No target path exists.

Run only as root inside a disposable hosted VM, with a private tmpfs mount and
an off-mount private archive directory. This program never touches rsyslog.
"""

import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import resource
import signal
import stat
import subprocess
import sys
import time
import select

PUNCH = 0x02 | 0x01  # FALLOC_FL_PUNCH_HOLE | FALLOC_FL_KEEP_SIZE
CHUNK = 4 * 1024 * 1024
SENTINEL = b"t2-holepunch-disposable-vm-only\n"
LIBC = ctypes.CDLL(None, use_errno=True)
LIBC.fallocate.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_longlong, ctypes.c_longlong]
LIBC.fallocate.restype = ctypes.c_int
LIBC.prctl.argtypes = [ctypes.c_int, ctypes.c_ulong, ctypes.c_ulong, ctypes.c_ulong, ctypes.c_ulong]
LIBC.prctl.restype = ctypes.c_int
PR_SET_PDEATHSIG = 1
MAX_CHUNK_NS = 500_000_000
MAX_WRITER_GAP_NS = 500_000_000
MAX_RSS_KIB = 256 * 1024


def fail(reason):
    raise RuntimeError(reason)


def checked_private(path, mode, owner=0):
    info = os.lstat(path)
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != owner or stat.S_IMODE(info.st_mode) != mode:
        fail("private_dir_identity")
    return info


def checked_file(path, mode=0o600):
    info = os.lstat(path)
    if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != mode:
        fail("private_file_identity")
    return info


def exact_tmpfs_mount(path):
    target = str(path)
    found = []
    with open("/proc/self/mountinfo", encoding="ascii") as stream:
        for line in stream:
            pre, sep, post = line.partition(" - ")
            if not sep:
                fail("mountinfo_format")
            fields = pre.split()
            if len(fields) < 5:
                fail("mountinfo_fields")
            if fields[4] == target:
                found.append(post.split()[0])
    if found != ["tmpfs"]:
        fail("not_exact_private_tmpfs")


def preflight(stage, archive):
    if sys.platform != "linux" or os.geteuid() != 0:
        fail("linux_root_required")
    checked_private(stage, 0o700)
    checked_private(archive, 0o700)
    stage = stage.resolve(strict=True)
    archive = archive.resolve(strict=True)
    if stage == archive or archive == stage.parent or stage == archive.parent:
        fail("archive_not_separate")
    checked_private(stage, 0o700)
    checked_private(archive, 0o700)
    if os.stat(stage).st_dev == os.stat(archive).st_dev or list(archive.iterdir()):
        fail("archive_not_empty_off_mount")
    exact_tmpfs_mount(stage)
    sentinel = stage / "vm.sentinel"
    checked_file(sentinel)
    if sentinel.read_bytes() != SENTINEL:
        fail("vm_sentinel")
    if sorted(p.name for p in stage.iterdir()) != ["vm.sentinel"]:
        fail("stage_not_empty")
    forbidden = {"br-lan", "wmbh0", "wmbh1", "eth5"}
    interfaces = {p.name for p in Path("/sys/class/net").iterdir()}
    if interfaces & forbidden or any(name.startswith("ath") for name in interfaces):
        fail("target_interface_present")
    proc = subprocess.run(["ip", "-4", "-o", "addr", "show"], check=False, capture_output=True, timeout=3)
    if proc.returncode != 0 or len(proc.stdout) > 4096 or proc.stderr:
        fail("ip_inventory")
    if any(x in proc.stdout for x in (b"192.168.24.", b"10.255.255.", b"10.98.98.")):
        fail("target_address_present")
    page = os.sysconf("SC_PAGE_SIZE")
    if page < 4096 or page & (page - 1):
        fail("page_size")
    return stage, archive, page


def write_exclusive(path, data):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC | os.O_NOFOLLOW, 0o600)
    try:
        if isinstance(data, str):
            data = data.encode("ascii")
        if os.write(fd, data) != len(data):
            fail("short_receipt_write")
        os.fsync(fd)
    finally:
        os.close(fd)
    checked_file(path)


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def sha_range(fd, start, length):
    digest = hashlib.sha256()
    offset = start
    end = start + length
    while offset < end:
        data = os.pread(fd, min(65536, end - offset), offset)
        if not data:
            fail("short_hash_read")
        digest.update(data)
        offset += len(data)
    return digest.hexdigest()


def make_file(path, archive_file, prefix_bytes):
    # Real allocation: no sparse shortcut. The 123-byte tail checks alignment.
    fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC | os.O_NOFOLLOW, 0o600)
    af = os.open(archive_file, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC | os.O_NOFOLLOW, 0o600)
    h = hashlib.sha256()
    try:
        seed = bytes(range(256)) * 256
        left = prefix_bytes
        while left:
            data = seed[: min(left, len(seed))]
            if os.write(fd, data) != len(data) or os.write(af, data) != len(data):
                fail("short_seed_write")
            h.update(data)
            left -= len(data)
        suffix = b"UNARCHIVED_SUFFIX" * 4096
        if os.write(fd, suffix) != len(suffix):
            fail("short_suffix_write")
        os.fsync(fd)
        os.fsync(af)
    finally:
        os.close(af)
        os.close(fd)
    return h.hexdigest(), suffix


def proc_start(pid):
    raw = Path(f"/proc/{pid}/stat").read_text(encoding="ascii")
    end = raw.rfind(")")
    fields = raw[end + 2 :].split()
    if end < 0 or len(fields) < 20 or not fields[19].isdecimal() or int(fields[19]) == 0:
        fail("proc_start")
    return int(fields[19])


def start_writer(path, times_path):
    read_fd, write_fd = os.pipe2(os.O_CLOEXEC)
    parent_pid = os.getpid()
    pid = os.fork()
    if pid == 0:
        os.close(read_fd)
        if LIBC.prctl(PR_SET_PDEATHSIG, signal.SIGKILL, 0, 0, 0) != 0 or os.getppid() != parent_pid:
            os._exit(111)
        fd = os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CLOEXEC | os.O_NOFOLLOW)
        tf = os.open(times_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC | os.O_NOFOLLOW, 0o600)
        try:
            stopping = False

            def on_term(_sig, _frame):
                nonlocal stopping
                stopping = True

            signal.signal(signal.SIGTERM, on_term)
            owner = f"{os.getpid()} {proc_start(os.getpid())} {fd}\n"
            write_exclusive(path.parent / "writer.owner", owner)
            sync_dir(path.parent)
            if os.write(write_fd, owner.encode()) != len(owner):
                os._exit(112)
            os.close(write_fd)
            seq = 0
            while not stopping:
                now = time.monotonic_ns()
                tag = f"APPEND_{seq:08d}_{now}\n".encode()
                if os.write(fd, tag) != len(tag):
                    os._exit(113)
                row = f"{seq} {now}\n".encode()
                if os.write(tf, row) != len(row):
                    os._exit(114)
                seq += 1
                time.sleep(0.002)
        finally:
            os.fsync(tf)
            os.close(fd)
            os.close(tf)
        os._exit(0)
    os.close(write_fd)
    try:
        try:
            if not select.select([read_fd], [], [], 3)[0]:
                fail("writer_ready_timeout")
            ready = os.read(read_fd, 80).decode("ascii")
        finally:
            os.close(read_fd)
        values = ready.split()
        if len(values) != 3 or values[0] != str(pid) or not values[1].isdecimal() or not values[2].isdecimal() or proc_start(pid) != int(values[1]):
            fail("writer_receipt")
        if (path.parent / "writer.owner").read_text(encoding="ascii") != ready:
            fail("writer_owner_mismatch")
        fd = int(values[2])
        fdinfo = Path(f"/proc/{pid}/fdinfo/{fd}").read_text(encoding="ascii")
        flags = [line.split()[1] for line in fdinfo.splitlines() if line.startswith("flags:\t")]
        if len(flags) != 1 or (int(flags[0], 8) & os.O_APPEND) == 0 or os.readlink(f"/proc/{pid}/fd/{fd}") != str(path):
            fail("writer_fd_not_append")
        return pid, int(values[1]), fd
    except Exception:
        # The unreaped child cannot have PID reuse; drain even if its receipt
        # was malformed. This is fixture ownership, never a target process.
        try:
            os.kill(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        os.waitpid(pid, 0)
        raise


def stop_writer(pid, _start, _fd):
    # This is the fixture's direct unreaped child. waitpid ownership prevents
    # PID reuse until reaped even if /proc becomes unreadable during cleanup.
    got, status = os.waitpid(pid, os.WNOHANG)
    if got == pid:
        return status
    os.kill(pid, signal.SIGTERM)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        got, status = os.waitpid(pid, os.WNOHANG)
        if got == pid:
            return status
        time.sleep(0.02)
    os.kill(pid, signal.SIGKILL)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        got, status = os.waitpid(pid, os.WNOHANG)
        if got == pid:
            return status
        time.sleep(0.02)
    fail("writer_not_reaped")


def punch(fd, offset, length):
    before = time.monotonic_ns()
    rc = LIBC.fallocate(fd, PUNCH, offset, length)
    elapsed = time.monotonic_ns() - before
    return rc, ctypes.get_errno() if rc else 0, elapsed


def vm_pause(stage, phase):
    write_exclusive(stage / f"vm.pause.{phase}", f"{os.getpid()} {proc_start(os.getpid())}\n")
    sync_dir(stage)
    os.kill(os.getpid(), signal.SIGSTOP)


def writer_fd_state(path, owner):
    pid, start, fd = owner
    if proc_start(pid) != start or os.readlink(f"/proc/{pid}/fd/{fd}") != str(path):
        fail("writer_identity_drift")
    data = Path(f"/proc/{pid}/fdinfo/{fd}").read_text(encoding="ascii")
    rows = dict(row.split(":", 1) for row in data.splitlines() if ":" in row)
    flags = int(rows["flags"].strip(), 8)
    position = int(rows["pos"].strip())
    if not flags & os.O_APPEND or position < 0:
        fail("writer_fd_flags_or_pos")
    return {"pid": pid, "start": start, "fd": fd, "flags": rows["flags"].strip(), "pos": position}


def run(stage, archive, page, scale_mib, inject_post_punch_abort, pause_phase):
    # The 123-byte tail is archived but intentionally never punched.
    n = scale_mib * 1024 * 1024 + 123
    write_exclusive(stage / "actor.owner", f"{os.getpid()} {proc_start(os.getpid())}\n")
    sync_dir(stage)
    if os.statvfs(stage).f_bavail * os.statvfs(stage).f_frsize < n + 32 * 1024 * 1024:
        fail("private_tmpfs_space")
    if os.statvfs(archive).f_bavail * os.statvfs(archive).f_frsize < n + 128 * 1024 * 1024:
        fail("private_archive_space")
    boundary = n // page * page
    if CHUNK % page:
        fail("chunk_not_page_aligned")
    path = stage / "all.log.synthetic"
    archive_file = archive / "prefix.bin"
    digest, suffix = make_file(path, archive_file, n)
    checked_file(path)
    checked_file(archive_file)
    sync_dir(stage)
    sync_dir(archive)
    archive_fd = os.open(archive_file, os.O_RDONLY | os.O_CLOEXEC | os.O_NOFOLLOW)
    file_fd = os.open(path, os.O_RDWR | os.O_CLOEXEC | os.O_NOFOLLOW)
    writer = None
    try:
        file_identity = os.fstat(file_fd)
        if file_identity.st_size != n + len(suffix) or sha_range(archive_fd, 0, n) != digest:
            fail("archive_prefix_mismatch")
        if sha_range(file_fd, 0, n) != digest:
            fail("live_prefix_mismatch")
        tail_hash = sha_range(file_fd, boundary, n - boundary)
        suffix_hash = sha_range(file_fd, n, len(suffix))
        manifest = f"prefix.bin {n} {digest} {file_identity.st_dev} {file_identity.st_ino}\n"
        write_exclusive(archive / "archive.manifest", manifest)
        sync_dir(archive)
        write_exclusive(archive / "archive.complete", hashlib.sha256(manifest.encode()).hexdigest() + "\n")
        sync_dir(archive)
        writer = start_writer(path, archive / "writer.times")
        write_exclusive(stage / "punch.intent", f"{file_identity.st_dev} {file_identity.st_ino} {n} {boundary} {digest} {tail_hash} {suffix_hash}\n")
        sync_dir(stage)
        latencies = []
        for index, offset in enumerate(range(0, boundary, CHUNK)):
            length = min(CHUNK, boundary - offset)
            current = os.fstat(file_fd)
            live = os.stat(path, follow_symlinks=False)
            if (current.st_dev, current.st_ino, current.st_size < n + len(suffix)) != (file_identity.st_dev, file_identity.st_ino, False) or (live.st_dev, live.st_ino) != (current.st_dev, current.st_ino):
                fail("live_inode_or_size_drift")
            if proc_start(writer[0]) != writer[1]:
                fail("writer_lost")
            before = {"size": current.st_size, "blocks": current.st_blocks, "free_bytes": os.statvfs(stage).f_bavail * os.statvfs(stage).f_frsize, "writer": writer_fd_state(path, writer)}
            write_exclusive(stage / f"chunk.{index:04d}.before", json.dumps(before, sort_keys=True) + "\n")
            write_exclusive(stage / f"chunk.{index:04d}.intent", f"{offset} {length}\n")
            sync_dir(stage)
            rc, err, elapsed = punch(file_fd, offset, length)
            latencies.append(elapsed)
            if pause_phase == "post-punch" and index == 0:
                vm_pause(stage, "post-punch")
            if inject_post_punch_abort and index == 0:
                fail("injected_post_punch_before_done")
            if rc != 0:
                fail(f"punch_errno_{err}")
            if sha_range(file_fd, offset, length) != hashlib.sha256(b"\0" * length).hexdigest():
                fail("chunk_not_zero")
            after_stat = os.fstat(file_fd)
            after = {"size": after_stat.st_size, "blocks": after_stat.st_blocks, "free_bytes": os.statvfs(stage).f_bavail * os.statvfs(stage).f_frsize, "writer": writer_fd_state(path, writer), "syscall_ns": elapsed}
            write_exclusive(stage / f"chunk.{index:04d}.after", json.dumps(after, sort_keys=True) + "\n")
            write_exclusive(stage / f"chunk.{index:04d}.done", f"{offset} {length} {elapsed}\n")
            sync_dir(stage)
        if sha_range(file_fd, boundary, n - boundary) != tail_hash or sha_range(file_fd, n, len(suffix)) != suffix_hash:
            fail("tail_or_suffix_changed")
        if os.fstat(file_fd).st_size <= file_identity.st_size:
            fail("writer_no_append")
        writer_status = stop_writer(*writer)
        writer = None
        if writer_status != 0:
            fail("writer_abnormal_exit")
        write_exclusive(stage / "writer.terminal", f"{writer_status}\n")
        rows = (archive / "writer.times").read_text(encoding="ascii").splitlines()
        times = [int(row.split()[1]) for row in rows if len(row.split()) == 2]
        if len(times) < 2 or len(times) != len(rows):
            fail("writer_timing_rows")
        expected = bytearray()
        for seq, row in enumerate(rows):
            parts = row.split()
            if len(parts) != 2 or parts[0] != str(seq) or not parts[1].isdecimal():
                fail("writer_sequence_rows")
            expected.extend(f"APPEND_{seq:08d}_{parts[1]}\n".encode())
        if os.fstat(file_fd).st_size != file_identity.st_size + len(expected):
            fail("writer_append_size")
        if sha_range(file_fd, file_identity.st_size, len(expected)) != hashlib.sha256(expected).hexdigest():
            fail("writer_append_bytes")
        max_gap = max(b - a for a, b in zip(times, times[1:]))
        max_rss = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
        if max(latencies) > MAX_CHUNK_NS or max_gap > MAX_WRITER_GAP_NS or max_rss > MAX_RSS_KIB:
            fail("writer_or_punch_latency_cap")
        write_exclusive(stage / "writer.latency", f"{max_gap}\n")
        write_exclusive(stage / "punch.complete", json.dumps({"boundary": boundary, "prefix_sha256": digest, "max_chunk_ns": max(latencies), "max_writer_gap_ns": max_gap, "max_rss_kib": max_rss, "chunks": len(latencies)}, sort_keys=True) + "\n")
        sync_dir(stage)
        return 0
    finally:
        if writer is not None:
            status = stop_writer(*writer)
            write_exclusive(stage / "writer.terminal", f"{status}\n")
            sync_dir(stage)
        os.close(file_fd)
        os.close(archive_fd)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", required=True, type=Path)
    parser.add_argument("--archive", required=True, type=Path)
    parser.add_argument("--scale-mib", type=int, choices=(16, 800), default=16)
    parser.add_argument("--inject-post-punch-abort", action="store_true")
    parser.add_argument("--vm-pause", choices=("pre-owner", "post-punch"))
    args = parser.parse_args()
    stage, archive, page = preflight(args.stage, args.archive)
    if args.vm_pause == "pre-owner":
        vm_pause(stage, "pre-owner")
    def on_interrupt(_sig, _frame):
        fail("fixture_interrupted")

    signal.signal(signal.SIGTERM, on_interrupt)
    signal.signal(signal.SIGINT, on_interrupt)
    signal.signal(signal.SIGALRM, on_interrupt)
    signal.alarm(300)
    try:
        return run(stage, archive, page, args.scale_mib, args.inject_post_punch_abort, args.vm_pause)
    except Exception as exc:
        write_exclusive(stage / "quarantine", f"{type(exc).__name__}:{exc}\n")
        sync_dir(stage)
        print(f"holepunch_vm_error={type(exc).__name__}:{exc}", file=sys.stderr)
        return 3


if __name__ == "__main__":
    sys.exit(main())
