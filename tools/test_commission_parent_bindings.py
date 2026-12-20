import datetime
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "commission_bindings", Path(__file__).with_name("commission-parent-bindings.py"))
tool = importlib.util.module_from_spec(spec)
spec.loader.exec_module(tool)

ROOT = {"node": "01" * 16, "network": "03" * 8}
RELAY = {"root": ROOT["node"], "network": ROOT["network"], "node": "02" * 16,
         "sta": "02:00:00:00:00:01", "bssid": "02:00:00:00:00:02"}
MAPPING = json.dumps({"schema": "wmesh.admin-stations.v1", "network_id": ROOT["network"],
                      "root_id": ROOT["node"], "stations": [{"node_id": RELAY["node"],
                                                             "station_mac": RELAY["sta"]}]}) + "\n"


class CommissionTests(unittest.TestCase):
    @unittest.skipUnless(sys.platform.startswith("linux") and os.getuid() == 0, "Linux root fixture")
    def test_one_shot_profile_proof_with_replaced_station_or_stale_observation(self):
        agent = dict(RELAY, role="agent", boot="3f2504e0-4f89-11d3-9a0c-0305e82c3301",
                     iface="station5", ifindex="248", profile="7", freq="5745",
                     pid="224", start_ticks="1621", agent_boot="ba" * 8, ssid_sha256="c" * 64)
        root_ip, source_ip = "198.18.23.41", "198.18.23.42"
        uptime = int(float(Path("/proc/uptime").read_text().split()[0]))
        def local(host, argv, data, config):
            p = subprocess.run(argv, input=data, text=True, capture_output=True)
            if p.returncode:
                raise tool.Refused(p.stderr)
            return p.stdout
        # Substitute only the RF/status acquisition. The real Unix publisher,
        # clock, account, directory checks and no-clobber link run in the fixture.
        read = """cat ./observed
id=7; ssid=qa; bssid=02:00:00:00:00:02
ctrl() { test "$1" = list_networks && cat ./networks; }
"""
        with tempfile.TemporaryDirectory(dir="/tmp") as name, \
                patch.object(tool, "remote", side_effect=local), patch.object(tool, "READ_STATE", read):
            d = Path(name)
            stagebin = d / "cameshd"
            stagebin.write_text('#!/bin/sh\n[ "$1/$2" = parent-capable/source ] || exit 1\necho 198.18.23.42\n')
            stagebin.chmod(0o700)
            marker = d / "parent-owner"
            def issue(seconds=0, **changed):
                fields = dict(agent, **changed)
                current = datetime.datetime.now(datetime.timezone.utc)
                fields["at"] = (current + datetime.timedelta(seconds=seconds)).strftime("%Y-%m-%dT%H:%M:%SZ")
                fields["now"] = str(int(current.timestamp()))
                (d / "observed").write_text("".join(f"{k}={v}\n" for k, v in fields.items()))
                return tool.issue_profile_proof("relay", None, name, agent, root_ip, source_ip,
                                                [agent["boot"], str(uptime)])
            (d / "networks").write_text("7\tqa\tany\t[CURRENT]\n")
            for changed in [dict(ifindex="249"), dict(profile="8"), dict(role="controller"),
                            dict(ssid_sha256="d" * 64), dict(seconds=-40)]:
                with self.subTest(changed=changed), self.assertRaises(tool.Refused):
                    issue(**changed)
                self.assertFalse(marker.exists())
            (d / "networks").write_text("8\tqa\tany\t[CURRENT]\n")
            with self.assertRaises(tool.Refused):
                issue()
            self.assertFalse(marker.exists())
            (d / "networks").write_text("7\tqa\tany\t[CURRENT]\n")
            uptime -= 32
            with self.assertRaisesRegex(tool.Refused, "commissioning_expired"):
                issue()
            uptime += 32
            marker.symlink_to(d / "absent")
            with self.assertRaisesRegex(tool.Refused, "proof_already_exists"):
                issue()
            self.assertFalse((d / "absent").exists())
            marker.unlink()
            self.assertIn("proof_max_age_s=30", issue())
            self.assertEqual(marker.read_text(), "ifname=station5\nifindex=248\nnetwork_id=7\nbssid=02:00:00:00:00:02\n")
            self.assertEqual(marker.stat().st_mode & 0o777, 0o600)
            os.utime(marker, (7, 7))
            with self.assertRaisesRegex(tool.Refused, "proof_already_exists"):
                issue()
            self.assertEqual(marker.stat().st_mtime, 7)
            self.assertFalse(list(d.glob(".parent-owner.*")))

    def test_relay_address_pair_uses_common_backhaul_assignment(self):
        v4 = tool.IPv4Interface
        root = {v4("192.168.11.1/24"), v4("198.18.23.41/29")}
        relay = {v4("198.18.23.42/29")}
        self.assertEqual(tool.select_pair(root, relay), ("198.18.23.41", "198.18.23.42"))
        for candidates in [relay | {v4("192.168.11.3/24")}, {v4("192.0.2.19/24")}]:
            with self.assertRaises(tool.Refused):
                tool.select_pair(root, candidates)

    def test_root_return_route_checks_destination_source_device_and_direct_hop(self):
        selected = "198.18.23.42 from 198.18.23.41 dev br-wireless"
        for route, expected in [(selected, 0), (selected.replace("br-wireless", "wan"), 1),
                                (selected.replace("from", "via 198.18.23.1 from"), 1),
                                (selected.replace(".41", ".43"), 1)]:
            script = 'ip() { echo "$ROUTE"; }\n' + tool.RETURN_ROUTE
            result = subprocess.run(["sh", "-c", script, "sh", "br-wireless", "198.18.23.42", "198.18.23.41"],
                                    env=dict(os.environ, ROUTE=route), capture_output=True)
            self.assertEqual(result.returncode, expected)

    def run_flow(self, before=None, after=None, responses=(MAPPING,), install=False):
        before = before or [ROOT, RELAY]
        with patch.object(tool, "snapshots", side_effect=[before, after or before]), \
                patch.object(tool, "remote", side_effect=responses) as remote:
            self.remote = remote
            return tool.commission("root-ap", ["relay-" + str(i) for i in range(len(before) - 1)],
                                   "config", "/tmp/test cameshd", install)

    def test_dry_emits_only_verified_mapping(self):
        self.assertEqual(self.run_flow(), MAPPING)
        self.remote.assert_called_once()
        host, argv, data, config = self.remote.call_args.args
        self.assertEqual((host, config), ("root-ap", "config"))
        self.assertEqual(argv, ["/tmp/test cameshd", "parent-capable", "commission", "-net",
                                ROOT["network"], "-id", ROOT["node"], "-agents", "/etc/wmeshd/agents.txt"])
        self.assertEqual(json.loads(data), [{"node_id": RELAY["node"], "station_mac": RELAY["sta"],
                                            "bssid": RELAY["bssid"]}])

    def test_install_revalidates_identical_inputs(self):
        self.assertEqual(self.run_flow(responses=(MAPPING, MAPPING), install=True), MAPPING)
        original, installed = [c.args for c in self.remote.call_args_list]
        self.assertEqual(installed, (original[0], [*original[1], "-install"], *original[2:]))

    def test_reject_changed_runtime_before_install(self):
        for change in [{"node": "ff" * 16}, {"bssid": "02:00:00:00:00:03"}, {"pid": "new"}]:
            with self.subTest(change=change), self.assertRaisesRegex(tool.Refused, "changed"):
                self.run_flow(after=[ROOT, dict(RELAY, **change)], install=True)
            self.remote.assert_called_once()

    def test_reject_duplicate_cross_network_or_wrong_root(self):
        for before in [[ROOT, RELAY, RELAY], [ROOT, dict(RELAY, root=RELAY["node"])],
                       [ROOT, dict(RELAY, network="0a" * 8)], [ROOT, dict(RELAY, node=ROOT["node"])]]:
            with self.subTest(before=before), self.assertRaises(tool.Refused):
                self.run_flow(before=before)
            self.remote.assert_not_called()

    def test_reject_bad_validator_replies_or_install_mismatch(self):
        for bad in ["invalid", "null", MAPPING.replace(RELAY["sta"], RELAY["bssid"]),
                    MAPPING.replace('"stations": [', '"stations": [null,')]:
            with self.subTest(reply=bad), self.assertRaises(tool.Refused):
                self.run_flow(responses=(bad,), install=True)
            self.remote.assert_called_once()
        with self.assertRaisesRegex(tool.Refused, "install receipt"):
            self.run_flow(responses=(MAPPING, MAPPING + "\n"), install=True)

    def test_snapshot_uses_fresh_timestamp_and_eight_byte_boot_id(self):
        fields = dict(RELAY, role="agent", boot="3f2504e0-4f89-11d3-9a0c-0305e82c3301",
                      pid="11", start_ticks="21", at="1970-01-01T00:00:10Z", now="14",
                      agent_boot="04" * 8, iface="wmbhsta0", ifindex="13", freq="6595", profile="0", ssid_sha256="c" * 64)
        for delta, valid in [({}, True), ({"now": "40"}, False), ({"agent_boot": "04" * 16}, False),
                             ({"sta": RELAY["bssid"]}, False)]:
            raw = "\n".join(f"{k}={v}" for k, v in dict(fields, **delta).items())
            with self.subTest(delta=delta), patch.object(tool, "remote", return_value=raw):
                if valid:
                    result = tool.snapshot("relay", "agent", None)
                    self.assertEqual(result["sta"], RELAY["sta"])
                    self.assertNotIn("at", result)
                else:
                    with self.assertRaises(tool.Refused):
                        tool.snapshot("relay", "agent", None)

    def test_ssh_uses_known_hosts_noninteractive_and_quotes_remote_arguments(self):
        result = subprocess.CompletedProcess([], 0, "ok", "")
        with patch.object(subprocess, "run", return_value=result) as run:
            self.assertEqual(tool.remote("root-ap", ["/tmp/test cameshd"], "", "config"), "ok")
        argv = run.call_args.args[0]
        self.assertIn("-oStrictHostKeyChecking=yes", argv)
        self.assertIn("-oBatchMode=yes", argv)
        self.assertEqual(argv[-5:], ["-F", "config", "--", "root-ap", "'/tmp/test cameshd'"])

    def read_status(self, path):
        script = 'set -eu; status=$1\n' + tool.TRUSTED_STATUS + 'printf "%s" "$snap"'
        return subprocess.run(["sh", "-c", script, "sh", str(path)], text=True, capture_output=True)

    def test_refuses_symlink_and_directory_before_opening(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "status"
            path.write_text("fixture")
            link = path.with_name("symlink")
            link.symlink_to(path)
            for target in [link, Path(tmp)]:
                with self.subTest(target=target):
                    result = self.read_status(target)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(result.stderr.strip(), "untrusted_status_path")
                    self.assertEqual(result.stdout, "")

    @unittest.skipUnless(Path("/proc/self/fd").is_dir(), "Linux procfs required")
    def test_regular_file_checks_open_fd_owner_and_mode(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = (Path(tmp) / "status").resolve()
            path.write_text("fixture")
            for mode in [0o644, 0o664, 0o646]:
                path.chmod(mode)
                result = self.read_status(path)
                if os.geteuid() != 0:
                    self.assertEqual(result.stderr.strip(), "untrusted_status_owner")
                elif mode == 0o644:
                    self.assertEqual((result.returncode, result.stdout), (0, "fixture"))
                else:
                    self.assertEqual(result.stderr.strip(), "writable_status_file")

    def test_remote_script_is_posix_shell_syntax(self):
        subprocess.run(["sh", "-n"], input=tool.READ_STATE, text=True, check=True)


if __name__ == "__main__":
    unittest.main()
