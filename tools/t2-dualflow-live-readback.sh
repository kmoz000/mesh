#!/bin/sh
# Read-only .38/.51 dual-flow admission and comparison receipt. No network writes.
# Caller supplies independently reviewed SHA-256 of each canonical command output
# (captured text plus one LF), and an outer SSH deadline if timeout is absent.
set -eu
set +x
LC_ALL=C; export LC_ALL
umask 077

fail() { printf 'dualflow_readback_error=%s\n' "$1" >&2; exit 2; }
decimal() { case "$1" in ''|*[!0-9]*) return 1;; *) return 0;; esac; }
mac_ok() { printf '%s\n' "$1" | grep -Eiq '^[0-9a-f]{2}(:[0-9a-f]{2}){5}$'; }
sha_ok() { printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{64}$'; }
run() {
    if command -v timeout >/dev/null 2>&1; then timeout 5 "$@"; else "$@"; fi
}
emit() { printf 'begin=%s\n%s\nend=%s\n' "$1" "$2" "$1"; }
bounded() {
    size=$(printf '%s' "$1" | wc -c) || return 1
    decimal "$size" && [ "$size" -le "$2" ]
}
has_addr() { printf '%s\n' "$2" | grep -Fq " inet $1 "; }
route_on() { printf '%s\n' "$3" | grep -Eq "^$1 from $2 (via [0-9.]+ )?dev $4( |$)"; }
neighbor_ok() {
    printf '%s\n' "$3" | awk -v ip="$1" -v mac="$2" '
        NR==1 {
            if ($1!=ip) bad=1
            for (i=2;i<=NF;i++) {
                if ($i=="dev" && $(i+1)!="br-lan") bad=1
                if ($i=="lladdr") {seen++; if (tolower($(i+1))!=mac) bad=1}
            }
            state=$NF
            if (state!="REACHABLE" && state!="STALE" && state!="DELAY" &&
                state!="PROBE" && state!="PERMANENT") bad=1
        }
        END {exit !(NR==1 && seen==1 && !bad)}'
}
ifidx() { [ -r "/sys/class/net/$1/ifindex" ] || fail "missing_$1"; cat "/sys/class/net/$1/ifindex"; }
unbridged() { [ ! -e "/sys/class/net/$1/master" ] || fail "bridged_$1"; }
counter() {
    for key in rx_bytes tx_bytes rx_packets tx_packets; do
        value=$(cat "/sys/class/net/$1/statistics/$key") || fail "counter_$1"
        decimal "$value" || fail "counter_malformed_$1"
        printf 'counter.%s.%s=%s\n' "$1" "$key" "$value"
    done
}

role=${1:-}; phase=${2:-}; expected_boot=${3:-}
case "$phase" in before|during|after) :;; *) fail phase;; esac
case "$role" in root|relay) :;; *) fail role;; esac
[ "$(id -u)" = 0 ] || fail root_required
command -v ip >/dev/null 2>&1 && command -v iptables >/dev/null 2>&1 &&
    command -v netstat >/dev/null 2>&1 || fail network_tool_missing
if command -v timeout >/dev/null 2>&1; then
    command_bound=device_timeout_5s
else
    decimal "${DUALFLOW_HOST_CALL_TIMEOUT_SEC:-}" &&
        [ "$DUALFLOW_HOST_CALL_TIMEOUT_SEC" -ge 1 ] &&
        [ "$DUALFLOW_HOST_CALL_TIMEOUT_SEC" -le 20 ] || fail host_deadline_ack_required
    command_bound=host_ssh_timeout_${DUALFLOW_HOST_CALL_TIMEOUT_SEC}s_required
fi
[ -n "$expected_boot" ] &&
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$expected_boot" ] || fail boot

if [ "$role" = root ]; then
    [ "$#" -eq 13 ] || fail root_arguments
    expected_br=$4; expected_six=$5; expected_five=$6; expected_wan=$7
    peer_six=$8; peer_five=$9; expected_input_sha=${10}; expected_custom_sha=${11}
    expected_rules_sha=${12}; expected_tables_sha=${13}
    for value in "$expected_br" "$expected_six" "$expected_five" "$expected_wan"; do
        decimal "$value" || fail root_ifindex_argument
    done
else
    [ "$#" -eq 12 ] || fail relay_arguments
    expected_six=$4; expected_five=$5; expected_wired=$6
    peer_six=$7; peer_five=$8; expected_input_sha=$9; expected_custom_sha=${10}
    expected_rules_sha=${11}; expected_tables_sha=${12}
    for value in "$expected_six" "$expected_five" "$expected_wired"; do
        decimal "$value" || fail relay_ifindex_argument
    done
fi
mac_ok "$peer_six" && mac_ok "$peer_five" || fail peer_mac_argument
sha_ok "$expected_input_sha" && sha_ok "$expected_custom_sha" &&
    sha_ok "$expected_rules_sha" && sha_ok "$expected_tables_sha" || fail baseline_hash_argument
peer_six=$(printf '%s' "$peer_six" | tr 'A-F' 'a-f')
peer_five=$(printf '%s' "$peer_five" | tr 'A-F' 'a-f')

input=$(run iptables -w 2 -S INPUT) || fail input_read
custom=$(run iptables -w 2 -S input_rule) || fail input_rule_read
bounded "$input" 16384 && bounded "$custom" 4096 || fail firewall_output_oversize
input_sha=$(printf '%s\n' "$input" | sha256sum | cut -d ' ' -f 1)
custom_sha=$(printf '%s\n' "$custom" | sha256sum | cut -d ' ' -f 1)
[ "$input_sha" = "$expected_input_sha" ] &&
    [ "$custom_sha" = "$expected_custom_sha" ] || fail firewall_changed
if [ "$role" = relay ]; then
    [ "$(printf '%s\n' "$input" | head -n 1)" = '-P INPUT ACCEPT' ] || fail relay_input_policy
    [ "$custom" = '-N input_rule' ] || fail relay_custom_input_nonempty
    ! printf '%s\n' "$input" | grep -Eq -- '^-A INPUT .* -j (DROP|REJECT)( |$)' ||
        fail relay_generic_input_denial
    ! printf '%s\n' "$input" | grep -Eq -- '^-A INPUT .* (-i|--in-interface) wmbhsta[01]( |$)' ||
        fail relay_sta_input_jump
fi

rules=$(run ip -4 rule show) || fail ip_rules_read
tables=$(run ip -4 route show table all) || fail ip_tables_read
bounded "$rules" 8192 && bounded "$tables" 32768 || fail routing_output_oversize
rules_sha=$(printf '%s\n' "$rules" | sha256sum | cut -d ' ' -f 1)
tables_sha=$(printf '%s\n' "$tables" | sha256sum | cut -d ' ' -f 1)
[ "$rules_sha" = "$expected_rules_sha" ] &&
    [ "$tables_sha" = "$expected_tables_sha" ] || fail routing_baseline_changed
udp=$(run netstat -anu) || fail udp_ports_read
bounded "$udp" 16384 || fail udp_output_oversize
if [ "$phase" != during ]; then
    if [ "$role" = relay ]; then
        ! printf '%s\n' "$udp" | grep -Eq '(^|[:.])5201[[:space:]]' || fail udp5201_busy
    else
        ! printf '%s\n' "$udp" | grep -Eq '(^|[:.])5216[01][[:space:]]' || fail udp_source_busy
    fi
fi

if [ "$role" = root ]; then
    [ "$(ifidx br-lan)" = "$expected_br" ] &&
    [ "$(ifidx wmbh0)" = "$expected_six" ] &&
    [ "$(ifidx wmbh1)" = "$expected_five" ] &&
    [ "$(ifidx eth0)" = "$expected_wan" ] || fail root_ifindex_changed
    unbridged eth0
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || fail root_wan_carrier
    master_six=$(readlink /sys/class/net/wmbh0/master) || fail root_ap_bridge_read
    master_five=$(readlink /sys/class/net/wmbh1/master) || fail root_ap_bridge_read
    case "$master_six" in */br-lan) :;; *) fail root_ap_bridge;; esac
    case "$master_five" in */br-lan) :;; *) fail root_ap_bridge;; esac
    br_addr=$(run ip -4 -o addr show dev br-lan) || fail root_bridge_addr_read
    wan_addr=$(run ip -4 -o addr show dev eth0) || fail root_wan_addr_read
    has_addr 10.98.99.1/30 "$br_addr" && has_addr 10.99.99.1/30 "$br_addr" &&
    has_addr 192.168.24.250/24 "$wan_addr" || fail root_address
    default=$(run ip -4 route show default) || fail root_default_read
    printf '%s\n' "$default" | awk '
        /^default via 192\.168\.24\.1 dev eth0( |$)/ {good++}
        {total++} END {exit !(good==1 && total==1)}' || fail root_wan_default_set
    route_six=$(run ip -4 route get 10.98.99.2 from 10.98.99.1) || fail root_six_route_read
    route_five=$(run ip -4 route get 10.99.99.2 from 10.99.99.1) || fail root_five_route_read
    tuple_six=$(run ip -4 route get 10.98.99.2 from 10.98.99.1 ipproto udp sport 52160 dport 5201) ||
        fail root_six_tuple_route_unsupported
    tuple_five=$(run ip -4 route get 10.99.99.2 from 10.99.99.1 ipproto udp sport 52161 dport 5201) ||
        fail root_five_tuple_route_unsupported
    route_on 10.98.99.2 10.98.99.1 "$route_six" br-lan &&
    route_on 10.99.99.2 10.99.99.1 "$route_five" br-lan &&
    route_on 10.98.99.2 10.98.99.1 "$tuple_six" br-lan &&
    route_on 10.99.99.2 10.99.99.1 "$tuple_five" br-lan || fail root_routes
    neigh_six=$(run ip neigh show 10.98.99.2 dev br-lan) || fail root_six_neighbor_read
    neigh_five=$(run ip neigh show 10.99.99.2 dev br-lan) || fail root_five_neighbor_read
    neighbor_ok 10.98.99.2 "$peer_six" "$neigh_six" &&
    neighbor_ok 10.99.99.2 "$peer_five" "$neigh_five" || fail root_neighbor_nud
    fdb=$(run bridge fdb show br br-lan) || fail root_fdb_read
    printf '%s\n' "$fdb" | awk -v mac="$peer_six" '
        tolower($1)==mac {n++; if ($2!="dev" || $3!="wmbh0" || $4!="master" || $5!="br-lan") bad=1}
        END {exit !(n==1 && !bad)}' || fail root_six_fdb
    printf '%s\n' "$fdb" | awk -v mac="$peer_five" '
        tolower($1)==mac {n++; if ($2!="dev" || $3!="wmbh1" || $4!="master" || $5!="br-lan") bad=1}
        END {exit !(n==1 && !bad)}' || fail root_five_fdb
    radio_six=$(run iw dev wmbh0 info) || fail root_six_radio_read
    radio_five=$(run iw dev wmbh1 info) || fail root_five_radio_read
    printf '%s\n' "$radio_six" | grep -Fq '(6595 MHz)' &&
    printf '%s\n' "$radio_five" | grep -Fq '(5745 MHz)' || fail root_radio_frequency
    emit br_lan_addr "$br_addr"; emit eth0_addr "$wan_addr"
    emit root_default "$default"; emit root_route6 "$route_six"; emit root_route5 "$route_five"
    emit root_tuple6 "$tuple_six"; emit root_tuple5 "$tuple_five"
    emit root_neighbor6 "$neigh_six"; emit root_neighbor5 "$neigh_five"; emit root_fdb "$fdb"
    emit root_radio6 "$radio_six"; emit root_radio5 "$radio_five"
    counter br-lan; counter wmbh0; counter wmbh1; counter eth0
else
    [ "$(ifidx wmbhsta0)" = "$expected_six" ] &&
    [ "$(ifidx wmbhsta1)" = "$expected_five" ] &&
    [ "$(ifidx eth5)" = "$expected_wired" ] || fail relay_ifindex_changed
    unbridged wmbhsta0; unbridged wmbhsta1; unbridged eth5
    [ "$(cat /sys/class/net/eth5/carrier)" = 1 ] || fail relay_wired_carrier
    [ -n "${SSH_CONNECTION:-}" ] || fail relay_wired_ssh_missing
    read -r ssh_src ssh_srcport ssh_dst ssh_dstport <<EOF
$SSH_CONNECTION
EOF
    [ "$ssh_src" = 192.168.24.250 ] && [ "$ssh_dst" = 192.168.24.245 ] &&
    [ "$ssh_dstport" = 22001 ] && decimal "$ssh_srcport" || fail relay_wired_ssh_wrong
    addr_six=$(run ip -4 -o addr show dev wmbhsta0) || fail relay_six_addr_read
    addr_five=$(run ip -4 -o addr show dev wmbhsta1) || fail relay_five_addr_read
    addr_wired=$(run ip -4 -o addr show dev eth5) || fail relay_wired_addr_read
    has_addr 10.98.99.2/30 "$addr_six" && has_addr 10.99.99.2/30 "$addr_five" &&
    has_addr 192.168.24.245/24 "$addr_wired" || fail relay_addresses
    default=$(run ip -4 route show default) || fail relay_default_read
    printf '%s\n' "$default" | awk '
        /^default via 10\.98\.99\.1 dev wmbhsta0 metric 100 *$/ {six++}
        /^default via 10\.99\.99\.1 dev wmbhsta1 metric 300 *$/ {five++}
        /^default via 192\.168\.24\.1 dev eth5 .*metric 500 *$/ {wired++}
        {total++} END {exit !(six==1 && five==1 && wired==1 && total==3)}' || fail relay_default_set
    route_six=$(run ip -4 route get 10.98.99.1 from 10.98.99.2) || fail relay_six_route_read
    route_five=$(run ip -4 route get 10.99.99.1 from 10.99.99.2) || fail relay_five_route_read
    route_wired=$(run ip -4 route get 192.168.24.250 from 192.168.24.245 oif eth5) || fail relay_wired_route_read
    route_on 10.98.99.1 10.98.99.2 "$route_six" wmbhsta0 &&
    route_on 10.99.99.1 10.99.99.2 "$route_five" wmbhsta1 &&
    printf '%s\n' "$route_wired" | grep -Fq 'dev eth5' || fail relay_routes
    status_six=$(run wpa_cli -i wmbhsta0 status) || fail relay_six_assoc_read
    status_five=$(run wpa_cli -i wmbhsta1 status) || fail relay_five_assoc_read
    for item in "wpa_state=COMPLETED" "freq=6595" "bssid=$peer_six"; do
        printf '%s\n' "$status_six" | grep -Fixq "$item" || fail relay_six_assoc
    done
    for item in "wpa_state=COMPLETED" "freq=5745" "bssid=$peer_five"; do
        printf '%s\n' "$status_five" | grep -Fixq "$item" || fail relay_five_assoc
    done
    printf 'relay_ssh_source=%s relay_ssh_destination=%s relay_ssh_port=%s\n' \
        "$ssh_src" "$ssh_dst" "$ssh_dstport"
    emit relay_addr6 "$addr_six"; emit relay_addr5 "$addr_five"; emit relay_eth5_addr "$addr_wired"
    emit relay_default "$default"; emit relay_route6 "$route_six"; emit relay_route5 "$route_five"
    emit relay_eth5_route "$route_wired"
    printf 'relay_assoc6=%s,%s,%s\n' COMPLETED 6595 "$peer_six"
    printf 'relay_assoc5=%s,%s,%s\n' COMPLETED 5745 "$peer_five"
    counter wmbhsta0; counter wmbhsta1; counter eth5
fi

printf 'dualflow_readback_role=%s phase=%s boot=%s utc=%s\n' \
    "$role" "$phase" "$expected_boot" "$(date -u +%FT%TZ)"
printf 'command_bound=%s evidence_scope=topology_snapshot_not_flow_proof\n' "$command_bound"
printf 'firewall_input_sha256=%s firewall_custom_sha256=%s\n' "$input_sha" "$custom_sha"
emit firewall_input "$input"; emit firewall_custom "$custom"
printf 'ip_rules_sha256=%s ip_tables_sha256=%s\n' "$rules_sha" "$tables_sha"
emit ip_rules "$rules"; emit ip_tables "$tables"
emit udp_sockets "$udp"
cpu=$(run sed -n '/^cpu/p' /proc/stat) || fail cpu_read
memory=$(run sed -n '/^MemAvailable:\|^SwapTotal:\|^SwapFree:/p' /proc/meminfo) || fail memory_read
emit cpu "$cpu"; emit memory "$memory"
for thermal in /sys/class/thermal/thermal_zone*/temp; do
    [ -f "$thermal" ] || continue
    zone=${thermal%/temp}; zone=${zone##*/}
    temp=$(run cat "$thermal") || fail thermal_read
    decimal "$temp" || fail thermal_malformed
    printf 'thermal.%s.millidegC=%s\n' "$zone" "$temp"
done
printf 'liveness_probe=external_host_required\n'
printf 'dualflow_readback=passed\n'
