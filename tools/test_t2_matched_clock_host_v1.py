"""Pure admission and receipt checks; no SSH or T2 access."""
import argparse
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
from unittest import mock

SOURCE = Path(__file__).with_name("t2-matched-clock-host-v1.py")
spec = importlib.util.spec_from_file_location("clock_host", SOURCE)
host = importlib.util.module_from_spec(spec)
spec.loader.exec_module(host)

BOOT = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
NONCE = "0123456789abcdef0123456789abcdef"

class Contract(unittest.TestCase):
    def test_live_admission_precedes_any_resource_or_network(self):
        self.assertFalse(host.LIVE_ADMISSION)
        with mock.patch.object(host, "ssh_argv", side_effect=AssertionError("network")):
            with self.assertRaisesRegex(host.ClockError, "live_admission_disabled"):
                host.Run(object())

    def test_single_attempt_claim_and_exact_path_latch(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            claim_dir = base / "claims"
            claim_dir.mkdir(mode=0o700)
            token = "a" * 32
            with mock.patch.object(host, "CLAIM_ROOT", claim_dir):
                host.claim_attempt(token, "b" * 32, base / "out")
                receipt = claim_dir / (token + ".json")
                self.assertEqual(json.loads(receipt.read_text())["token"], token)
                self.assertEqual(os.stat(receipt).st_mode & 0o777, 0o600)
                with self.assertRaises(FileExistsError):
                    host.claim_attempt(token, "c" * 32, base / "out2")
            key = base / "key"
            key.write_text("x")
            out = base / "docs/validation/evidence" / ("t2-clock-target-" + token)
            args = mock.Mock(run_token=token, out=out, key=key)
            with mock.patch.object(host, "RUN_TOKEN", token), \
                 mock.patch.object(host, "WORKSPACE", base), \
                 mock.patch.object(host, "EXPECTED_PATHS", {"key": key}):
                host.exact_input_paths(args)
                other = base / "other"
                other.write_text("x")
                args.key = other
                with self.assertRaisesRegex(host.ClockError, "unexpected_input_path"):
                    host.exact_input_paths(args)

    def test_preflight_only_is_inert_and_never_claims_token(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            evidence = base / "docs/validation/evidence"
            evidence.mkdir(parents=True)
            key = base / "key"
            key.write_text("fixture")
            key.chmod(0o600)
            out = evidence / ("t2-clock-preflight-" + "c" * 32)
            args = argparse.Namespace(key=key, known_hosts=key, known_hosts39=key,
                leaf=key, udp=key, rtt=key, guardian=key, init_template=key,
                out=out, run_token="preflight-only", preflight_only=True)
            with mock.patch.object(host, "WORKSPACE", base), \
                 mock.patch.object(host, "EXPECTED_PATHS", {"key": key}), \
                 mock.patch.object(host, "pinned", return_value=b"fixture"), \
                 mock.patch.object(host, "claim_attempt", side_effect=AssertionError("token_claim")):
                run = host.Run(args, preflight_only=True)
                with mock.patch.object(run, "preflight") as preflight, \
                     mock.patch.object(run, "audit_local_terminal") as audit:
                    run.execute()
                preflight.assert_called_once_with()
                audit.assert_called_once_with("preflight_only")
                for method, argv in ((run.stage, ("root",)), (run.start, ("root",)),
                                     (run.guard, ("root", "stop", "label")),
                                     (run.upload, ("root", "x", b"x", "a" * 64)),
                                     (run.complete_and_stop, ("root",)),
                                     (run.retire, ("root",))):
                    with self.assertRaisesRegex(host.ClockError, "preflight_only_mutation_forbidden"):
                        method(*argv)
                args.run_token = host.RUN_TOKEN
                with self.assertRaisesRegex(host.ClockError, "unexpected_preflight_evidence_path"):
                    host.exact_input_paths(args, preflight_only=True)
            self.assertTrue(out.exists())

    def test_post_fault_readback_uses_one_shared_deadline(self):
        run = host.Run.__new__(host.Run)
        run.nonce = "a" * 32
        run.boot = {"root": BOOT, "relay": BOOT}
        run.staged = {"root", "relay"}
        run.armed = {"root"}
        run.deadline = {"root": 100}
        run.event = mock.Mock()
        clock = [0.0]
        timeouts = []
        def now():
            return clock[0]
        def remote(_role, _label, _cmd, timeout=15, **_kwargs):
            timeouts.append(timeout)
            self.assertEqual(_kwargs.get("deadline"), 20.0)
            clock[0] += timeout + 1.0
            raise host.ClockError("injected_ssh_loss")
        run.call = remote
        with mock.patch.object(host.time, "monotonic", side_effect=now):
            run.quarantine_evidence("fault", deadline=20.0)
        self.assertTrue(timeouts)
        self.assertTrue(all(0 < value <= 3 for value in timeouts))
        self.assertLessEqual(clock[0], 20.0)
        self.assertTrue(any(call.args[0] == "post_fault_readback_budget_exhausted"
                            for call in run.event.call_args_list))

    def test_owner_exact_identity(self):
        raw = f"{BOOT} {NONCE} 312 90123 wmesh-clock-abi-root-{NONCE}-watch\n".encode()
        self.assertEqual(host.parse_owner(raw, BOOT, NONCE,
                         f"wmesh-clock-abi-root-{NONCE}-watch"), (312, 90123))
        for bad in (raw.replace(b"90123", b"0"), raw + b"other\n", raw.replace(b"312", b"-312")):
            with self.assertRaises(host.ClockError):
                host.parse_owner(bad, BOOT, NONCE,
                                 f"wmesh-clock-abi-root-{NONCE}-watch")

    def test_proc_terminal_rejects_same_live_and_unreadable(self):
        # /proc/PID/stat fields 3..22 after the last closing parenthesis.
        fields = ["S"] + ["0"] * 18 + ["90123"]
        live = f"312 (name with ) parenthesis) {' '.join(fields)}\n".encode()
        self.assertFalse(host.proc_terminal(live, 312, 90123))
        self.assertTrue(host.proc_terminal(b"absent\n", 312, 90123))
        self.assertTrue(host.proc_terminal(live.replace(b"90123", b"90124"), 312, 90123))
        with self.assertRaises(host.ClockError):
            host.proc_terminal(b"unreadable\n", 312, 90123)

    def test_route_and_direct_39_shapes(self):
        self.assertEqual(host.exact_defaults((host.ROOT_DEFAULT + "\n").encode(), "root"),
                         (host.ROOT_DEFAULT,))
        with self.assertRaises(host.ClockError):
            host.exact_defaults((host.ROOT_DEFAULT + "\n" + host.ROOT_DEFAULT + "\n").encode(), "root")
        good = (f"boot={BOOT}\ndefault=default via 10.98.98.1 dev wmbhsta0 metric 100\n"
                "carrier=0\n1 packets received\n").encode()
        host.validate_39(good, BOOT)
        with self.assertRaises(host.ClockError):
            host.validate_39(good.replace(b"metric 100\n", b"metric 100\ndefault=default via x\n"), BOOT)

    def test_captured_39_route_trailing_space_and_mutations(self):
        # Byte-faithful target run2 receipt 037, including route trailing SP.
        raw = ("boot=ca6c9a17-1b59-4e82-9844-dee69d2c5a70\n"
               "default=default via 10.98.98.1 dev wmbhsta0 metric 100 \n"
               "carrier=0\nPING 10.98.98.1 (10.98.98.1): 56 data bytes\n"
               "64 bytes from 10.98.98.1: seq=0 ttl=64 time=1.652 ms\n\n"
               "--- 10.98.98.1 ping statistics ---\n"
               "1 packets transmitted, 1 packets received, 0% packet loss\n"
               "round-trip min/avg/max = 1.652/1.652/1.652 ms\n").encode()
        boot = "ca6c9a17-1b59-4e82-9844-dee69d2c5a70"
        host.validate_39(raw, boot)
        for bad in (raw.replace(b"via 10.98.98.1", b"via 10.98.98.2"),
                    raw.replace(b"metric 100 \n", b"metric 300 \n"),
                    raw.replace(b"carrier=0\n", b"default=default via x\ncarrier=0\n")):
            with self.assertRaisesRegex(host.ClockError, "relay39_route"):
                host.validate_39(bad, boot)

    def test_transact_result_exact_owner_and_canonical_output(self):
        good = f"transact_disarmed {BOOT} {NONCE} root 321 90123\n".encode()
        self.assertEqual(host.transact_result(good, BOOT, NONCE, "root"), (321, 90123))
        for bad in (good.replace(b"root", b"relay"), good.replace(b"321", b"0"),
                    good.replace(b"90123", b"90124\nextra"), good + b"extra\n",
                    good.replace(b" root ", b"  root ")):
            with self.assertRaises(host.ClockError):
                host.transact_result(bad, BOOT, NONCE, "root")

    def test_tmp_headroom_gate_parser(self):
        row = b"Filesystem 1024-blocks Used Available Capacity Mounted on\ntmpfs 900000 799716 100284 89% /tmp\n"
        self.assertEqual(host.tmp_available_kib(row), 100284)
        with self.assertRaises(host.ClockError):
            host.tmp_available_kib(row.replace(b"/tmp", b"/var"))

    def test_wired_path_and_stage_allowlist(self):
        host.wired_route(b"192.168.24.245 from 192.168.24.250 dev eth0 uid 0 \n    cache \n")
        host.wired_ssh_connection(b"192.168.24.250 49152 192.168.24.245 22001\n")
        for bad in (b"192.168.24.245 from 192.168.24.250 dev wmbh0\n",
                    b"192.168.24.245 from 192.168.24.250 dev eth0\ncache\nforeign\n"):
            with self.assertRaises(host.ClockError):
                host.wired_route(bad)
        with self.assertRaises(host.ClockError):
            host.wired_ssh_connection(b"10.98.99.1 49152 192.168.24.245 22001\n")
        names = host.stage_allowlist("relay", "wmesh-clock-abi-relay-" + NONCE + "-watch")
        self.assertIn("gate.relay-udp", names)
        self.assertIn("terminal.child.relay-rtt.proc", names)
        self.assertNotIn("vm.pause", names)
        self.assertNotIn("foreign", names)

    def test_archived_leaf_exact_stage_namespace(self):
        run = host.Run.__new__(host.Run)
        run.nonce = NONCE
        self.assertEqual(run.stage_path(), "/tmp/wmesh-matched-clock-abi-" + NONCE)
        source = SOURCE.read_text()
        self.assertIn("/tmp/wmesh-matched-clock-target-*", source)
        self.assertIn("/tmp/wmesh-matched-clock-abi-*", source)

    def test_relay_log_gate_and_mutations(self):
        fields = ["S"] + ["0"] * 18 + ["2057"]
        stat = "1521 (rsyslogd) " + " ".join(fields)
        crond_fields = ["S"] + ["0"] * 18 + ["2168"]
        crond_stat = "2075 (crond) " + " ".join(crond_fields)
        raw = (f"boot={BOOT}\nssh=192.168.24.250 48068 192.168.24.245 22001\n"
               f"writer_pid=1521\nwriter_stat={stat}\nwriter_exe=/usr/sbin/rsyslogd\n"
               "writer_fd=/tmp/log/all.log\nlog_stat=17:15751:768451236:1:644:0\n"
               "fd_stat=17:15751:768451236:1:644:0\nconfig_stat=17:88:500:1:664:0\n"
               f"config_sha={host.LOG_CONFIG_SHA}\ntmp_available_kib=100284\n"
               "uptime=12345.12\ncron_minute=30\nlogrotate_running=0\n"
               f"crond_pid=2075\ncrond_stat={crond_stat}\ncrond_cmd=/usr/sbin/crond -f -c /etc/crontabs -l 5 \n"
               f"cron_stat=17:89:500:1:600:0\ncron_sha={host.CRON_CONFIG_SHA}\n"
               f"cron_line={host.CRON_LINE}\n").encode()
        self.assertEqual(host.parse_log_probe(raw, BOOT)["log_inode"], 15751)
        for mutated in (raw.replace(b"1:664:0", b"1:644:0"),
                        raw.replace(b"fd_stat=17:15751", b"fd_stat=17:15752"),
                        raw.replace(b"tmp_available_kib=100284", b"tmp_available_kib=49151"),
                        raw.replace(b"cron_minute=30", b"cron_minute=59"),
                        raw.replace(b"logrotate_running=0", b"logrotate_running=1"),
                        raw.replace(b"(rsyslogd) S", b"(rsyslogd) T"),
                        raw.replace(b"(crond) S", b"(crond) t"),
                        raw.replace(b"-c /etc/crontabs -l 5", b"-c /other -l 5"),
                        raw.replace(b"-l 5 \n", b"-l 5 -c /other \n"),
                        raw.replace(host.CRON_CONFIG_SHA.encode(), b"0" * 64),
                        raw.replace(b"cron_line=0 * * * *", b"cron_line=5 * * * *")):
            with self.assertRaises(host.ClockError):
                host.parse_log_probe(mutated, BOOT)
        run = host.Run.__new__(host.Run)
        run.log_lock = threading.Lock()
        run.log_baseline = run.log_last = None
        run.boot = {"relay": BOOT}
        run.event = mock.Mock()
        run.call = mock.Mock(side_effect=[raw, raw.replace(b"768451236", b"768451250")
                                          .replace(b"uptime=12345.12", b"uptime=12346.12")])
        run.log_probe("first")
        run.log_probe("second")
        self.assertEqual(run.log_last["log_size"], 768451250)

    def test_every_ssh_failure_drains_exact_local_group(self):
        for failure in (subprocess_timeout(), OSError("fsync"), KeyboardInterrupt(), host.SignalAbort("TERM")):
            with self.subTest(failure=type(failure).__name__), tempfile.TemporaryDirectory() as directory:
                run = host.Run.__new__(host.Run)
                run.out = Path(directory)
                run.seq = 0
                run.io_lock = threading.Lock()
                run.active_lock = threading.Lock()
                run.spawn_lock = threading.Lock()
                run.active_processes = {}
                run.local_owners = {}
                run.unresolved_local = {}
                run.key = run.hosts = run.hosts39 = Path("/dev/null")
                run.event = mock.Mock()
                child = mock.Mock(pid=123456, stdin=io.BytesIO(), returncode=0)
                if isinstance(failure, OSError):
                    child.communicate.return_value = (b"", b"")
                else:
                    child.communicate.side_effect = failure
                with mock.patch.object(host, "ssh_argv", return_value=["mock-ssh"]), \
                     mock.patch.object(host.subprocess, "Popen", return_value=child), \
                     mock.patch.object(host, "local_start_receipt", return_value="Sat Dec  6 06:30:44 2026"), \
                     mock.patch.object(host, "wait_local_group_quiescent", return_value=True), \
                     mock.patch.object(host, "drain_local_group") as drain, \
                     mock.patch.object(host.os, "fsync", side_effect=failure if isinstance(failure, OSError) else None):
                    with self.assertRaises(type(failure)):
                        run.call("root", "failure", "true")
                drain.assert_called_once_with(child, seconds=5.0)
                self.assertEqual(run.active_processes, {})

    def test_group_drain_requires_live_matching_leader(self):
        child = mock.Mock(pid=123456, stdin=io.BytesIO())
        child.poll.return_value = None
        with mock.patch.object(host.os, "getpgid", return_value=123456), \
             mock.patch.object(host.os, "killpg") as kill, \
             mock.patch.object(host, "group_gone", return_value=True):
            host.drain_local_group(child)
        kill.assert_called_once_with(123456, host.signal.SIGKILL)
        child.poll.return_value = 0
        with mock.patch.object(host, "group_gone", return_value=False), \
             mock.patch.object(host.os, "killpg") as kill:
            with self.assertRaisesRegex(host.ClockError, "unowned_after_leader_exit"):
                host.drain_local_group(child)
        kill.assert_not_called()

    def test_post_fault_call_propagates_absolute_deadline(self):
        with tempfile.TemporaryDirectory() as directory:
            run = host.Run.__new__(host.Run)
            run.out, run.seq = Path(directory), 0
            run.io_lock, run.active_lock, run.spawn_lock = (threading.Lock(), threading.Lock(), threading.Lock())
            run.active_processes = {}
            run.local_owners = {}
            run.unresolved_local = {}
            run.key = run.hosts = run.hosts39 = Path("/dev/null")
            run.event = mock.Mock()
            child = mock.Mock(pid=123456, stdin=io.BytesIO(), returncode=None)
            child.communicate.side_effect = subprocess_timeout()
            with mock.patch.object(host, "ssh_argv", return_value=["mock-ssh"]), \
                 mock.patch.object(host.subprocess, "Popen", return_value=child), \
                 mock.patch.object(host, "local_start_receipt", side_effect=AssertionError("slow ps used")), \
                 mock.patch.object(host, "drain_local_group") as drain, \
                 mock.patch.object(host.time, "monotonic", side_effect=[0, 1, 2]):
                with self.assertRaises(host.subprocess.TimeoutExpired):
                    run.call("root", "fault-read", "true", timeout=3, deadline=10)
            self.assertEqual(child.communicate.call_args.kwargs["timeout"], 3)
            drain.assert_called_once_with(child, seconds=5.0)
            self.assertEqual(run.local_owners[123456]["start_lstart"], "omitted_post_fault")

    def test_signal_unmask_occurs_after_active_registration(self):
        with tempfile.TemporaryDirectory() as directory:
            run = host.Run.__new__(host.Run)
            run.out, run.seq = Path(directory), 0
            run.io_lock, run.active_lock, run.spawn_lock = (threading.Lock(), threading.Lock(), threading.Lock())
            run.active_processes = {}
            run.local_owners = {}
            run.unresolved_local = {}
            run.key = run.hosts = run.hosts39 = Path("/dev/null")
            run.event = mock.Mock()
            child = mock.Mock(pid=123456, stdin=io.BytesIO(), returncode=None)
            child.communicate.side_effect = host.SignalAbort("TERM")
            transitions = []
            def mask(how, _signals):
                transitions.append(how)
                if how == host.signal.SIG_SETMASK:
                    self.assertIs(run.active_processes[123456], child)
                return set()
            with mock.patch.object(host, "ssh_argv", return_value=["mock-ssh"]), \
                 mock.patch.object(host.subprocess, "Popen", return_value=child), \
                 mock.patch.object(host, "local_start_receipt", return_value="Sat Dec  6 06:30:44 2026"), \
                 mock.patch.object(host.signal, "pthread_sigmask", side_effect=mask), \
                 mock.patch.object(host, "drain_local_group"):
                with self.assertRaises(host.SignalAbort):
                    run.call("root", "signal", "true")
            self.assertEqual(transitions, [host.signal.SIG_BLOCK, host.signal.SIG_SETMASK])
            self.assertEqual(run.active_processes, {})

    def test_unresolved_group_needs_independent_terminal_readback(self):
        run = host.Run.__new__(host.Run)
        run.active_lock = threading.Lock()
        run.unresolved_local = {123456: {"pid": 123456, "pgid": 123456,
                                          "start_lstart": "Sat Dec  6 06:30:44 2026"}}
        run.event = mock.Mock()
        with mock.patch.object(host, "local_group_members", return_value=(123457,)), \
             mock.patch.object(host, "group_gone", return_value=False), \
             mock.patch.object(host.time, "sleep", return_value=None), \
             mock.patch.object(host.time, "monotonic", side_effect=[0, 1, 2, 4]):
            with self.assertRaisesRegex(host.ClockError, "local_ssh_group_quarantine"):
                run.audit_local_terminal("before_stage")
        self.assertIn(123456, run.unresolved_local)
        with mock.patch.object(host, "local_group_members", return_value=()), \
             mock.patch.object(host, "group_gone", return_value=True), \
             mock.patch.object(host.time, "sleep", return_value=None), \
             mock.patch.object(host.time, "monotonic", side_effect=[0, 1, 2, 4]):
            run.audit_local_terminal("later")
        self.assertEqual(run.unresolved_local, {})

def subprocess_timeout():
    import subprocess
    return subprocess.TimeoutExpired(["mock-ssh"], 1)

if __name__ == "__main__":
    unittest.main()
