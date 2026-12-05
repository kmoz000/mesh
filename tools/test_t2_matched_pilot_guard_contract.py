import unittest

from t2_matched_pilot_guard_contract import (
    AdmissionError, active_guard, artifact_and_cpu, terminal_guard,
    three_health_callbacks,
)

BOOT = "12345678-1234-1234-1234-123456789abc"
NONCE = "a" * 32


def receipt(pid=42, start=500):
    return f"{BOOT} {NONCE} {pid} {start}\n"


class ContractTest(unittest.TestCase):
    def test_exact_active_owner(self):
        args = dict(boot=BOOT, nonce=NONCE, initial=receipt(), ready=receipt(),
                    role="root", service_pid=42,
                    service_command=("/bin/sh", f"/tmp/wmesh-matched-service-v1-root-{NONCE}/guard.sh",
                                     "watch", "root", NONCE),
                    observed_pid=42, observed_start=500, observed_state="S",
                    watcher_history=(receipt(),), procd_generations=(receipt(),),
                    exact_exits={})
        self.assertEqual(active_guard(**args).pid, 42)
        for mutation in (dict(service_pid=43), dict(observed_start=501),
                         dict(observed_state="Z"), dict(ready=receipt(42, 501)),
                         dict(observed_state="?"),
                         dict(service_command=("/bin/sh", "foreign", "watch", "root", NONCE))):
            with self.subTest(mutation=mutation), self.assertRaises(AdmissionError):
                active_guard(**(args | mutation))
        with self.assertRaises(AdmissionError):
            active_guard(**(args | dict(ready=receipt(43, 501), service_pid=43,
                                       observed_pid=43, observed_start=501,
                                       watcher_history=(receipt(), receipt(43, 501)),
                                       procd_generations=(receipt(), receipt(43, 501)))))
        with self.assertRaises(AdmissionError):
            active_guard(**(args | dict(ready=receipt(43, 501), service_pid=43,
                                       observed_pid=43, observed_start=501,
                                       watcher_history=(receipt(), receipt(43, 501)),
                                       procd_generations=(receipt(), receipt(43, 501)),
                                       exact_exits={(99, 999): True})))
        active_guard(**(args | dict(ready=receipt(43, 501), service_pid=43,
                                   observed_pid=43, observed_start=501,
                                   watcher_history=(receipt(), receipt(43, 501)),
                                   procd_generations=(receipt(), receipt(43, 501)),
                                   exact_exits={(42, 500): True})))
        with self.assertRaises(AdmissionError):
            active_guard(**(args | dict(ready=receipt(44, 502), service_pid=44,
                                       observed_pid=44, observed_start=502,
                                       watcher_history=(receipt(), receipt(44, 502)),
                                       procd_generations=(receipt(), receipt(43, 501), receipt(44, 502)),
                                       exact_exits={(42, 500): True})))

    def test_terminal_all_generations_and_children(self):
        receipts = {name: receipt(pid, 500 + pid) for name, pid in
                    (("watch.initial", 42), ("watch.ready", 43),
                     ("watch.pre-stop", 43), ("watch.post-stop", 44),
                     ("child.0.owner", 45))}
        exits = {(pid, 500 + pid): True for pid in (42, 43, 44, 45)}
        receipts["child.rtt.owner"] = receipt(46, 546)
        exits[(46, 546)] = True
        args = dict(boot=BOOT, nonce=NONCE, receipts=receipts,
                    role="root", arm="A",
                    watcher_history=(receipts["watch.initial"], receipts["watch.ready"],
                                     receipts["watch.post-stop"]),
                    procd_generations=(receipts["watch.initial"], receipts["watch.ready"],
                                       receipts["watch.post-stop"]),
                    service_absent=True, exact_exits=exits, stopped=True,
                    disarmed=True, quarantine=False, active=False)
        terminal_guard(**args)
        for mutation in (dict(exact_exits=exits | {(42, 542): False}),
                         dict(service_absent=False), dict(quarantine=True),
                         dict(watcher_history=(receipts["watch.initial"],)),
                         dict(watcher_history=(receipts["watch.initial"], receipts["watch.post-stop"])),
                         dict(receipts={k: v for k, v in receipts.items() if k != "child.rtt.owner"}),
                         dict(receipts={k: v for k, v in receipts.items() if k != "watch.initial"})):
            with self.subTest(mutation=mutation), self.assertRaises(AdmissionError):
                terminal_guard(**(args | mutation))
        relay_receipts = {k: v for k, v in receipts.items() if not k.startswith("child.")}
        relay_receipts["child.6.owner"] = receipt(47, 547)
        with self.assertRaises(AdmissionError):
            terminal_guard(**(args | dict(role="relay", arm="C", receipts=relay_receipts)))

    def test_three_fresh_latched_health_callbacks(self):
        samples = {host: dict(mono_ns=10_000_000_000, good_streak=2,
                              latched_bad=False, alive=True)
                   for host in ("root", "39", "wired51")}
        three_health_callbacks(samples, now_mono_ns=11_000_000_000)
        for mutation in (dict(mono_ns=1), dict(latched_bad=True),
                         dict(good_streak=1), dict(alive=False)):
            changed = {k: v.copy() for k, v in samples.items()}
            changed["wired51"].update(mutation)
            with self.subTest(mutation=mutation), self.assertRaises(AdmissionError):
                three_health_callbacks(changed, now_mono_ns=11_000_000_000)

    def test_abi_cpu_and_output_budget(self):
        sha = "b" * 64
        args = dict(expected_sha=sha, observed_sha=sha,
                    expected_boot=BOOT, observed_boot=BOOT, pid=42, start=500,
                    sample_pid_before=42, sample_start_before=500,
                    sample_pid_after=42, sample_start_after=500,
                    elf_machine="AArch64",
                    elf_interpreter=False, executable=True, runtime_exit=0,
                    begin_mono_ns=10_000_000_000, end_mono_ns=10_100_000_000,
                    cpu_ticks_before=100, cpu_ticks_after=101, ticks_per_second=100,
                    output_bytes=100, output_cap=131072)
        artifact_and_cpu(**args)
        for mutation in (dict(observed_sha="c" * 64), dict(elf_interpreter=True),
                         dict(cpu_ticks_after=126), dict(runtime_exit=1),
                         dict(observed_boot="00000000-0000-0000-0000-000000000000"),
                         dict(sample_start_after=501),
                         dict(ticks_per_second=401, cpu_ticks_after=201),
                         dict(end_mono_ns=15_000_000_001),
                         dict(end_mono_ns=10_000_000_000), dict(output_bytes=131073)):
            with self.subTest(mutation=mutation), self.assertRaises(AdmissionError):
                artifact_and_cpu(**(args | mutation))


if __name__ == "__main__":
    unittest.main()
