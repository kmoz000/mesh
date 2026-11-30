#!/usr/bin/env python3
"""Commission single-link parent bindings using preauthenticated OpenSSH host aliases."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
import json
import re
import shlex
import subprocess
import sys


class Refused(ValueError):
    pass


# BusyBox ash exports fd 3 to stat/readlink. Check and consume the same object
# even while the daemon atomically replaces its snapshot.
TRUSTED_STATUS = r'''
fail() { printf '%s\n' "$1" >&2; exit 1; }
[ ! -L "$status" ] && [ -f "$status" ] || fail untrusted_status_path
exec 3<"$status"
fd=/proc/self/fd/3
[ -f "$fd" ] && [ "$(readlink "$fd")" = "$status" ] || fail untrusted_status_path
[ "$(stat -L -c '%u' "$fd")" = 0 ] || fail untrusted_status_owner
mode=$(stat -L -c '%a' "$fd")
case "$mode" in ''|*[!0-7]*) fail invalid_status_mode;; esac
[ $((0$mode & 022)) -eq 0 ] || fail writable_status_file
snap=$(cat <&3)
exec 3<&-
'''


# Return only public daemon and station fields. The root keystore is opened only
# by the root validator. Never transmit the daemon argv, WPA configuration or keys.
READ_STATE = r'''
set -eu
export LC_ALL=C
role=$1
status=/tmp/wmesh-status.json
''' + TRUSTED_STATUS + r'''
get() { printf '%s\n' "$snap" | jsonfilter -e "$1"; }
put() { printf '%s=%s\n' "$1" "$2"; }
[ "$(get '@.role')" = "$role" ] || fail role_mismatch
net=$(get '@.network_id')
node=$(get '@.node_id')
pid=
for p in $( { pidof cameshd || :; pidof wmeshd || :; } | tr ' ' '\n' | sort -u); do
    [ -r "/proc/$p/cmdline" ] || continue
    procarg() { tr '\000' '\n' < "/proc/$p/cmdline" | awk -v k="$1" '$0==k {if (getline>0) print}'; }
    [ "$(tr '\000' '\n' < "/proc/$p/cmdline" | sed -n '2p')" = "$role" ] || continue
    [ -z "$pid" ] || fail ambiguous_daemon
    [ "$(procarg -status)" = "$status" ] && [ "$(procarg -net)" = "$net" ] || fail status_daemon_mismatch
    idarg=$(procarg -id)
    [ -z "$idarg" ] || [ "$idarg" = "$node" ] || fail daemon_id_mismatch
    if [ "$role" = controller ]; then
        [ "$(procarg -agents)" = /etc/wmeshd/agents.txt ] || fail running_keystore_mismatch
    else
        [ "$(procarg -controller-id)" = "$(get '@.controller.id')" ] || fail assigned_root_mismatch
    fi
    pid=$p
done
[ -n "$pid" ] || fail no_live_daemon
put role "$role"
put node "$node"
put network "$net"
put at "$(get '@.at')"
put now "$(date +%s)"
put boot "$(cat /proc/sys/kernel/random/boot_id)"
put pid "$pid"
put start_ticks "$(sed 's/^.*) //' "/proc/$pid/stat" | awk '{print $20}')"
[ "$role" = agent ] || exit 0
[ "$(get '@.controller.alive')" = true ] && [ "$(get '@.backhaul.managed')" = true ] &&
    [ "$(get '@.backhaul.up')" = true ] && [ "$(get '@.backhaul.selected_path')" = single ] || fail inactive_single_link
iface=$(get '@.backhaul.interface')
case "$iface" in ''|*[!a-zA-Z0-9_.-]*|[-.]* ) fail invalid_station_ifname;; esac
[ "${#iface}" -le 15 ] || fail invalid_station_ifname
ctrl() { wpa_cli -p /var/run/wpa_supplicant -i "$iface" "$@"; }
w=$(ctrl status)
field() { printf '%s\n' "$w" | sed -n "s/^$1=//p"; }
[ "$(field wpa_state)" = COMPLETED ] && [ "$(field key_mgmt)" = SAE ] || fail unsecured_station
ssid=$(field ssid)
[ -n "$ssid" ] && [ "$ssid" = "$(get '@.backhaul.ssid')" ] || fail ssid_mismatch
id=$(field id)
case "$id" in ''|*[!0-9]*) fail invalid_network_profile;; esac
[ "$(ctrl get_network "$id" ieee80211w)" = 2 ] || fail pmf_not_required
case "$(field pairwise_cipher)" in CCMP|CCMP-256|GCMP|GCMP-256) ;; *) fail insecure_pairwise_cipher;; esac
local_mac=$(field address)
bssid=$(field bssid)
freq=$(field freq)
sys=/sys/class/net/$iface
[ "$(cat "$sys/address")" = "$local_mac" ] || fail station_address_mismatch
iwinfo=$(iw dev "$iface" info)
[ "$(printf '%s\n' "$iwinfo" | awk '$1=="type"{print $2}')" = managed ] || fail not_managed_station
ix=$(cat "$sys/ifindex")
[ "$(printf '%s\n' "$iwinfo" | awk '$1=="ifindex"{print $2}')" = "$ix" ] || fail station_index_mismatch
iwlink=$(iw dev "$iface" link)
[ "$(printf '%s\n' "$iwlink" | awk '$1=="Connected" && $2=="to"{print $3}')" = "$bssid" ] &&
    [ "$(printf '%s\n' "$iwlink" | awk '$1=="freq:"{print $2}')" = "$freq" ] || fail kernel_peer_mismatch
put root "$(get '@.controller.id')"
put agent_boot "$(get '@.boot')"
put iface "$iface"
put ifindex "$ix"
put sta "$local_mac"
put bssid "$bssid"
put freq "$freq"
put profile "$id"
'''


def remote(host, argv, data, config):
    args = ["ssh", "-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
            "-oUpdateHostKeys=no", "-oClearAllForwardings=yes", "-oConnectTimeout=6"]
    if config:
        args.extend(["-F", config])
    args.extend(["--", host, shlex.join(argv)])
    try:
        result = subprocess.run(args, input=data, capture_output=True, timeout=25,
                                encoding="utf-8", check=False)
    except (OSError, UnicodeError, subprocess.TimeoutExpired):
        raise Refused(f"{host}: SSH command could not complete") from None
    if result.returncode:
        # A remote diagnostic can contain arbitrary data. Show only our fixed tokens.
        reason = result.stderr.strip()
        if not re.fullmatch(r"[a-z_]{1,48}", reason):
            reason = "remote command failed"
        raise Refused(f"{host}: {reason} (exit {result.returncode})")
    return result.stdout


def identity(value, n):
    return re.fullmatch(r"[0-9a-f]{%d}" % n, value) and int(value, 16) != 0


def station_mac(value):
    return (re.fullmatch(r"(?:[0-9a-f]{2}:){5}[0-9a-f]{2}", value)
            and not int(value[:2], 16) & 1 and value != "00:00:00:00:00:00")


def snapshot(host, role, config):
    raw = remote(host, ["sh", "-s", "--", role], READ_STATE, config)
    fields = {}
    for line in raw.splitlines():
        k, sep, v = line.partition("=")
        if not sep or k in fields:
            raise Refused(f"{host}: malformed snapshot")
        fields[k] = v
    required = {"role", "node", "network", "boot", "pid", "start_ticks", "at", "now"}
    if role == "agent":
        required.update({"root", "agent_boot", "iface", "ifindex", "sta", "bssid", "freq", "profile"})
    if fields.keys() != required or fields["role"] != role:
        raise Refused(f"{host}: incomplete runtime identity")
    try:
        at = datetime.fromisoformat(fields.pop("at").replace("Z", "+00:00"))
        age = int(fields.pop("now")) - at.timestamp()
    except (ValueError, OverflowError):
        raise Refused(f"{host}: invalid runtime timestamp") from None
    if at.utcoffset() is None or not -1 <= age <= 8:
        raise Refused(f"{host}: stale runtime status")
    if (not identity(fields["node"], 32) or not identity(fields["network"], 16)
            or not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", fields["boot"])
            or any(not re.fullmatch(r"[1-9][0-9]*", fields[k]) for k in ("pid", "start_ticks"))):
        raise Refused(f"{host}: invalid runtime identity")
    if role == "agent" and (
            not identity(fields["root"], 32) or not identity(fields["agent_boot"], 16)
            or not re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}", fields["iface"])
            or not fields["freq"].isdigit() or int(fields["freq"]) <= 0
            or not fields["ifindex"].isdigit() or int(fields["ifindex"]) <= 0
            or not fields["profile"].isdigit() or not station_mac(fields["sta"])
            or not station_mac(fields["bssid"]) or fields["bssid"] == fields["sta"]):
        raise Refused(f"{host}: invalid station identity")
    return fields


def snapshots(root, relays, config):
    with ThreadPoolExecutor(max_workers=min(8, 1 + len(relays))) as pool:
        return list(pool.map(lambda h: snapshot(h, "controller" if h == root else "agent", config),
                             [root, *relays]))


def commission(root, relays, config, binary, install):
    hosts = [root, *relays]
    if (not relays or len(set(hosts)) != len(hosts) or
            any(not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9._-]*", h) for h in hosts)):
        raise Refused("use distinct OpenSSH host aliases for root and relays")
    if not binary.startswith("/") or any(ord(ch) < 32 for ch in binary):
        raise Refused("--root-bin requires an absolute remote pathname")
    before = snapshots(root, relays, config)
    controller, *agents = before
    rows = []
    for agent in agents:
        if agent["network"] != controller["network"] or agent["root"] != controller["node"]:
            raise Refused("relay network or assigned controller differs")
        rows.append({"node_id": agent["node"], "station_mac": agent["sta"], "bssid": agent["bssid"]})
    if (controller["node"] in {r["node_id"] for r in rows} or
            any(len({r[k] for r in rows}) != len(rows) for k in ("node_id", "station_mac"))):
        raise Refused("duplicate node or station identity")
    cmd = [binary, "parent-capable", "commission", "-net", controller["network"],
           "-id", controller["node"], "-agents", "/etc/wmeshd/agents.txt"]
    data = json.dumps(rows, separators=(",", ":")) + "\n"
    reply = remote(root, cmd, data, config)
    try:
        result = json.loads(reply)
    except (json.JSONDecodeError, RecursionError):
        raise Refused("root returned an invalid receipt") from None
    expected = [{"node_id": r["node_id"], "station_mac": r["station_mac"]} for r in rows]
    if (not isinstance(result, dict) or set(result) != {"schema", "network_id", "root_id", "stations"} or
            result["schema"] != "wmesh.admin-stations.v1" or result["root_id"] != controller["node"] or
            result["network_id"] != controller["network"] or not isinstance(result["stations"], list) or
            any(not isinstance(r, dict) or set(r) != {"node_id", "station_mac"} or
                not isinstance(r["node_id"], str) for r in result["stations"]) or
            sorted(result["stations"], key=lambda r: r["node_id"]) != sorted(expected, key=lambda r: r["node_id"])):
        raise Refused("root returned a different station mapping")
    if snapshots(root, relays, config) != before:
        raise Refused("daemon or wireless association changed during verification")
    if install and remote(root, [*cmd, "-install"], data, config) != reply:
        raise Refused("root install receipt differs from verified mapping")
    return reply


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("-F", "--ssh-config", metavar="FILE", help="OpenSSH host alias configuration")
    parser.add_argument("--root-bin", default="/usr/sbin/cameshd", help="absolute cameshd path on root")
    parser.add_argument("--install", action="store_true", help="install the verified mapping on root")
    parser.add_argument("root", metavar="ROOT")
    parser.add_argument("relays", nargs="+", metavar="RELAY")
    options = parser.parse_args()
    try:
        sys.stdout.write(commission(options.root, options.relays, options.ssh_config,
                                    options.root_bin, options.install))
    except Refused as exc:
        parser.exit(1, f"commissioning refused: {exc}\n")
