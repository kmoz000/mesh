#!/usr/bin/env python3
"""Commission single-link parent bindings using preauthenticated OpenSSH host aliases."""

import argparse
import hashlib
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
from ipaddress import IPv4Interface
import json
from pathlib import Path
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
put ssid_sha256 "$(printf '%s' "$ssid" | sha256sum | awk '{print $1}')"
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
        required.update({"root", "agent_boot", "iface", "ifindex", "sta", "bssid", "freq", "profile", "ssid_sha256"})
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
            or not re.fullmatch(r"[0-9a-f]{64}", fields["ssid_sha256"])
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


# Collect addresses only on the authenticated AP/STA, or its actual bridge.
# No inference from the management address, firmware defaults or a /30 layout.
LINK_ADDRS = r'''
set -eu
fail() { echo "$1" >&2; exit 1; }
if [ "$1" = root ]; then
    iface=
    for path in /sys/class/net/*; do
        [ "$(cat "$path/address")" = "$2" ] || continue
        name=${path##*/}
        [ "$(iw dev "$name" info | awk '$1=="type"{print $2}')" = AP ] || continue
        [ -z "$iface" ] || fail ambiguous_ap
        iface=$name
    done
    [ -n "$iface" ] || fail missing_ap
else
    iface=$2
fi
device=$iface
if [ -L "/sys/class/net/$iface/master" ]; then
    device=$(basename "$(readlink "/sys/class/net/$iface/master")")
    [ -d "/sys/class/net/$device/bridge" ] || fail unsupported_master
fi
echo "$device"
ip -4 -o addr show dev "$device" scope global | awk '$3=="inet"{print $4}'
'''

RETURN_ROUTE = r'''
set -eu
ip -4 route get "$2" from "$3" | awk -v dst="$2" -v src="$3" -v dev="$1" '
    NR==1 && $1==dst { for(i=2;i<NF;i++){if($i=="from" && $(i+1)==src) s=1; if($i=="dev" && $(i+1)==dev) d=1; if($i=="via") via=1} }
    END{exit !(s && d && !via)}' || { echo wrong_root_return_route >&2; exit 1; }
'''


def link_addrs(host, role, identity, config):
    rows = remote(host, ["sh", "-s", "--", role, identity], LINK_ADDRS, config).splitlines()
    if not rows or not re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}", rows[0]):
        raise Refused("unknown backhaul address owner")
    try:
        return rows[0], {IPv4Interface(value) for value in rows[1:]}
    except ValueError:
        raise Refused("invalid backhaul address assignment") from None


def select_pair(root_addresses, relay_addresses):
    pairs = {(str(a.ip), str(b.ip)) for a in root_addresses for b in relay_addresses
             if a.ip != b.ip and a.ip in b.network and b.ip in a.network}
    if len(pairs) != 1:
        raise Refused("expected one directly connected root and relay address pair")
    return pairs.pop()


# A root-owned private stage holds a single one-shot marker. Capture the live
# relay locally once more immediately before linking the complete proof. Bind
# the bilateral observation window to this relay's boot clock, independent of
# host clock skew and any transport delay.
RELAY_CLOCK = "set -eu; cat /proc/sys/kernel/random/boot_id; cut -d. -f1 /proc/uptime"

PROOF_BEGIN = r'''
set -eu
umask 077
export LC_ALL=C
stage=$1; digest=$2; deadline=$3; station=$4; root_ip=$5; source_ip=$6
fail() { echo "$1" >&2; exit 1; }
cd -P "$stage"
[ "$(pwd -P)" = "$stage" ] && [ "$(stat -c '%u:%a' .)" = 0:700 ] || fail unsafe_proof_directory
[ -f cameshd ] && [ ! -L cameshd ] && [ -x cameshd ] || fail missing_preflight_binary
[ ! -e parent-owner ] && [ ! -L parent-owner ] || fail proof_already_exists
[ "$(./cameshd parent-capable source -station-if "$station" -root-ip "$root_ip")" = "$source_ip" ] || fail source_changed
state=$(set -- agent
'''

PROOF_END = r'''
ctrl list_networks | awk -F '\t' -v id="$id" -v ssid="$ssid" -v bssid="$bssid" '
    index($4,"[CURRENT]"){n++; if($1==id && $2==ssid && ($3=="any" || tolower($3)==bssid)) correct++}
    END{exit !(n==1 && correct==1)}' || fail profile_changed
)
observed=$(printf '%s\n' "$state" | sed '/^at=/d; /^now=/d' | sort | sha256sum | awk '{print $1}')
[ "$observed" = "$digest" ] || fail relay_identity_changed
value() { printf '%s\n' "$state" | sed -n "s/^$1=//p"; }
at=$(value at)
now=$(date +%s)
oldest=$(date -u -d "@$((now-8))" '+%Y-%m-%dT%H:%M:%SZ')
latest=$(date -u -d "@$((now+1))" '+%Y-%m-%dT%H:%M:%SZ')
awk -v at="$at" -v lo="$oldest" -v hi="$latest" 'BEGIN{exit !(length(at)==20 && at >= lo && at <= hi)}' || fail stale_relay_status
# Only the candidate's existing consumer can acquire profile ownership.
tmp=$(mktemp .parent-owner.XXXXXX)
trap 'rm -f "$tmp"' EXIT
printf 'ifname=%s\nifindex=%s\nnetwork_id=%s\nbssid=%s\n' "$station" "$(value ifindex)" "$(value profile)" "$(value bssid)" > "$tmp"
chmod 600 "$tmp"
[ "$(cut -d. -f1 /proc/uptime)" -lt "$deadline" ] || fail commissioning_expired
ln -T "$tmp" parent-owner || fail proof_publication_refused
printf 'issued_proof=%s/parent-owner\nproof_max_age_s=30\n' "$stage"
'''


def issue_profile_proof(relay, config, stage, agent, root_ip, source_ip, clock):
    if (len(clock) != 2 or clock[0] != agent["boot"] or not re.fullmatch(r"[0-9]{1,12}", clock[1])):
        raise Refused("relay boot changed during commissioning")
    expected = "".join(f"{key}={value}\n" for key, value in sorted(agent.items()))
    digest = hashlib.sha256(expected.encode()).hexdigest()
    return remote(relay, ["sh", "-s", "--", stage, digest, str(int(clock[1]) + 30),
                          agent["iface"], root_ip, source_ip], PROOF_BEGIN + READ_STATE + PROOF_END, config)


def render_relay(root, relay, config, root_bin, stage, *, issue_proof=False):
    if not re.fullmatch(r"/tmp/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*", stage):
        raise Refused("use an existing private relay stage directly under /tmp")
    # Reuse the enrolled, two-ended station/AP evidence and the root's validator.
    # The dry run does not publish its administrative mapping.
    if root == relay or any(not re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9._-]*", h) for h in (root, relay)):
        raise Refused("use distinct OpenSSH host aliases for root and relay")
    clock = remote(relay, ["sh", "-s"], RELAY_CLOCK, config).splitlines() if issue_proof else None
    before = snapshots(root, [relay], config)
    if not issue_proof:
        commission(root, [relay], config, root_bin, False)
    _, agent = before
    def addresses():
        return (link_addrs(root, "root", agent["bssid"], config),
                link_addrs(relay, "relay", agent["iface"], config))
    root_link, relay_link = addresses()
    root_ip, source_ip = select_pair(root_link[1], relay_link[1])
    verify_return = ["sh", "-s", "--", root_link[0], source_ip, root_ip]
    remote(root, verify_return, RETURN_ROUTE, config)
    script = Path(__file__).with_name("t2-parent-controller-render.sh").read_text()
    receipt = remote(relay, ["sh", "-s", "--", stage, "relay", agent["iface"], root_ip, source_ip], script, config)
    remote(root, verify_return, RETURN_ROUTE, config)
    if issue_proof:
        commission(root, [relay], config, root_bin, False)
    if addresses() != (root_link, relay_link) or snapshots(root, [relay], config) != before:
        raise Refused("endpoint identity, association or addressing changed during render")
    if issue_proof:
        receipt += issue_profile_proof(relay, config, stage, agent, root_ip, source_ip, clock)
    return receipt + f"observed_root_ip={root_ip}\nobserved_relay_source={source_ip}\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("-F", "--ssh-config", metavar="FILE", help="OpenSSH host alias configuration")
    parser.add_argument("--root-bin", default="/usr/sbin/cameshd", help="absolute cameshd path on root")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--render-relay", metavar="STAGE", help="render future relay init using its private verified stage; requires one relay")
    mode.add_argument("--issue-relay-proof", metavar="STAGE", help="verify the bilateral render and explicitly issue one 30-second adopted-profile proof inside STAGE")
    mode.add_argument("--install", action="store_true", help="install the verified mapping on root")
    parser.add_argument("root", metavar="ROOT")
    parser.add_argument("relays", nargs="+", metavar="RELAY")
    options = parser.parse_args()
    try:
        if options.render_relay or options.issue_relay_proof:
            if len(options.relays) != 1:
                raise Refused("relay render requires exactly one relay")
            sys.stdout.write(render_relay(options.root, options.relays[0], options.ssh_config,
                                          options.root_bin, options.render_relay or options.issue_relay_proof,
                                          issue_proof=bool(options.issue_relay_proof)))
        else:
            sys.stdout.write(commission(options.root, options.relays, options.ssh_config,
                                        options.root_bin, options.install))
    except Refused as exc:
        parser.exit(1, f"commissioning refused: {exc}\n")
