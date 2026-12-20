#!/bin/sh
# Guarded temporary relay br-lan DHCPv4 migration. Never reloads network/radio.
set -eu
set +x
umask 077
action=${1:-}; id=${2:-}
case "$id" in ''|*[!a-zA-Z0-9]*) exit 2;; esac
[ "${#id}" -le 8 ] || exit 2
case "$0" in /*) self=$0;; *) echo absolute_script_required >&2; exit 2;; esac
case "$self" in /root/*) ;; *) echo persistent_root_script_required >&2; exit 2;; esac
state=/root/wmesh-same-$id
active=/etc/wmesh-same.active
bootlink=/etc/rc.d/S14wmesh-same-restore
lateboot=/etc/rc.d/S95wmesh-same-verify
boothook=/etc/init.d/wmesh-same-restore
latehook=/etc/init.d/wmesh-same-verify
config=/etc/config/dhcp
generated=/var/etc/dnsmasq.conf.cfg01411c
ns=vs$id; host=hs$id; client=cs$id
gw=192.168.201.1; lease=192.168.201.10; mac=02:11:22:33:44:55
fail() { echo "same_lan_error=$1" >&2; exit 1; }
hash() { sha256sum "$1" | awk '{print $1}'; }
uptime() { awk '{print int($1)}' /proc/uptime; }
timeline() {
    [ -d "$state" ] || return 0
    printf 'epoch=%s uptime=%s pid=%s cleaning=%s event=%s\n' \
        "$(date -u +%s)" "$(uptime)" "$$" \
        "$([ -f "$state/cleaning" ] && echo yes || echo no)" "$1" >> "$state/timeline" 2>/dev/null || :
}
predicate_fail() { timeline "predicate_failed:$1"; return 1; }
has201() { ip -o -4 addr show dev br-lan | grep -Fq "inet $gw/24 "; }
has200() { ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.2/24 '; }
has_ns() { ip netns list | grep -q "^$ns[[:space:]]"; }
has_veth() { ip link show "$host" >/dev/null 2>&1; }
rule_dhcp() { iptables -C INPUT -i br-lan -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT 2>/dev/null; }
rule_out() { iptables -C FORWARD -i br-lan -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT 2>/dev/null; }
rule_back() { iptables -C FORWARD -i wmbhsta0 -o br-lan -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT 2>/dev/null; }
old_pool() { grep -Fq 'dhcp-range=set:lan,192.168.200.127,192.168.200.251,255.255.255.0,12h' "$generated"; }
no_old_pool() {
    [ -f "$generated" ] && pidof dnsmasq >/dev/null &&
    ! grep -Fq 'dhcp-range=set:lan,192.168.200.' "$generated"
}
known_leases() {
    [ -f /tmp/dhcp.leases ] || return 1
    awk 'NF { if ($2=="02:00:00:00:22:39" && $3=="192.168.200.137") a++; else if ($2=="66:40:d2:5f:33:5a" && $3=="192.168.200.215") b++; else bad=1 } END {exit bad || a>1 || b>1}' /tmp/dhcp.leases
}
lease_subset() {
    known_leases && [ -f "$state/leases" ] || return 1
    while IFS= read -r line; do
        [ -n "$line" ] || continue
        grep -Fqx "$line" "$state/leases" || return 1
    done < /tmp/dhcp.leases
}
client_free() {
    stations=$(hostapd_cli -p /var/run/hostapd-wifi3 -i ath3 all_sta) || return 1
    fdb=$(bridge fdb show dev ath3) || return 1
    [ -z "$stations" ] && [ "$(cat /sys/class/net/eth5/carrier)" = 0 ] &&
    ! printf '%s\n' "$fdb" | grep -Ev 'permanent|self|^$'
}
owned_process() {
    pidfile=$1; marker=$2
    [ -f "$pidfile" ] || return 1
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$state/boot")" ] || return 1
    pid=$(cat "$pidfile")
    case "$pid" in ''|*[!0-9]*) return 1;; esac
    [ -r "/proc/$pid/cmdline" ] && tr '\000' ' ' < "/proc/$pid/cmdline" | grep -Fq "$marker"
}
path_ok() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$state/boot")" ] || { predicate_fail path_boot; return 1; }
    [ "$(cat /sys/class/net/br-lan/ifindex)" = "$(cat "$state/br.ifindex")" ] || { predicate_fail path_bridge_ifindex; return 1; }
    [ "$(cat /sys/class/net/wmbhsta0/ifindex)" = "$(cat "$state/sta.ifindex")" ] || { predicate_fail path_sta_ifindex; return 1; }
    [ "$(hash /etc/config/network)" = "$(cat "$state/network.sha")" ] || { predicate_fail path_network_hash; return 1; }
    [ "$(hash /usr/sbin/wmeshd)" = "$(cat "$state/daemon.sha")" ] || { predicate_fail path_daemon_hash; return 1; }
    ip -4 route show default | grep -q 'dev eth0' || { predicate_fail path_default_route; return 1; }
    ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' || { predicate_fail path_root_route; return 1; }
    ping -I wantastic0 -c 1 -W 1 10.255.255.38 >/dev/null 2>&1 || { predicate_fail path_management_ping; return 1; }
    wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status | grep -q '^wpa_state=COMPLETED$' || { predicate_fail path_sta_state; return 1; }
    wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status | grep -q '^bssid=02:03:7f:12:dd:df$' || { predicate_fail path_bssid; return 1; }
    has200 || { predicate_fail path_management_address; return 1; }
}
preflight() {
    [ "$(id -u)" = 0 ] && [ ! -e "$state" ] && [ ! -e "$active" ] && [ ! -e "$bootlink" ] && [ ! -e "$lateboot" ] || fail existing_trial
    [ ! -e /etc/wmeshd-wired-client-v2.active ] && [ ! -e /etc/wmesh-relay-lan.active ] &&
    [ ! -e /etc/wmesh-dhcp.active ] || fail other_trial
    [ -f "$config" ] && [ -f "$generated" ] && [ -x /etc/init.d/dnsmasq ] || fail missing_dhcp
    [ -x /usr/sbin/tcpdump ] && [ -x /usr/bin/nslookup ] || fail missing_dhcp_proof_tools
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ] &&
    [ "$(uci -q get dhcp.lan.ignore)" = 0 ] &&
    [ "$(uci -q get dhcp.lan.start)" = 127 ] &&
    [ "$(uci -q get dhcp.lan.limit)" = 125 ] && old_pool || fail wrong_dhcp_baseline
    has200 && ! has201 && [ -z "$(ip -4 route show 192.168.201.0/24)" ] || fail wrong_address_baseline
    ! has_ns && ! has_veth && ! rule_dhcp && ! rule_out && ! rule_back || fail residual_trial
    known_leases && client_free || fail client_or_lease_present
    [ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] || fail forwarding_disabled
    ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null 2>&1 || fail radio_down
    echo preflight=ok
}
trial_ok() {
    [ -f "$state/active" ] || { predicate_fail active_missing; return 1; }
    [ -f "$state/applied" ] || { predicate_fail applied_missing; return 1; }
    path_ok || return 1
    client_free || { predicate_fail client_inventory; return 1; }
    has201 || { predicate_fail client_gateway_alias; return 1; }
    lease_subset || { predicate_fail stock_lease_drift; return 1; }
    [ "$(uci -q get dhcp.lan.ignore)" = 1 ] || { predicate_fail stock_dhcp_not_ignored; return 1; }
    no_old_pool || { predicate_fail stock_dhcp_old_pool; return 1; }
    [ "$(hash "$config")" = "$(cat "$state/trial.sha")" ] || { predicate_fail trial_dhcp_hash; return 1; }
    owned_process "$state/dnsmasq.pid" "$state/private.leases" || { predicate_fail private_dnsmasq; return 1; }
    [ -s "$state/private.leases" ] && grep -Fq "$mac $lease " "$state/private.leases" || { predicate_fail private_lease; return 1; }
    [ -s "$state/dhcp-server-packets.txt" ] || { predicate_fail captured_server_packets; return 1; }
    [ -s "$state/dns.result" ] || { predicate_fail dns_result; return 1; }
    has_ns || { predicate_fail client_namespace; return 1; }
    has_veth || { predicate_fail client_veth; return 1; }
    rule_dhcp || { predicate_fail dhcp_rule; return 1; }
    rule_out || { predicate_fail forwarding_out_rule; return 1; }
    rule_back || { predicate_fail forwarding_back_rule; return 1; }
    ip netns exec "$ns" ip -4 addr show dev "$client" | grep -q "inet $lease/24" || { predicate_fail client_address; return 1; }
    ip netns exec "$ns" ip -4 route show default | grep -q "via $gw dev $client" || { predicate_fail client_default_route; return 1; }
    ip netns exec "$ns" ping -I "$lease" -c 1 -W 1 10.98.98.1 >/dev/null 2>&1 || { predicate_fail client_root_ping; return 1; }
}
runtime_restored() {
    [ "$(hash "$config")" = "$(cat "$state/dhcp.sha")" ] &&
    [ "$(uci -q get dhcp.lan.ignore)" = 0 ] &&
    [ "$(uci -q get dhcp.lan.start)" = 127 ] &&
    [ "$(uci -q get dhcp.lan.limit)" = 125 ] &&
    old_pool && pidof dnsmasq >/dev/null && has200 && ! has201 &&
    ! owned_process "$state/dnsmasq.pid" "$state/private.leases" &&
    ! owned_process "$state/capture.pid" "$state/dhcp.pcap" &&
    ! has_ns && ! has_veth && ! rule_dhcp && ! rule_out && ! rule_back
}
cleanup() (
    [ -d "$state" ] || return 0
    mkdir "$state/restore.lock" 2>/dev/null || return 1
    trap 'rmdir "$state/restore.lock" 2>/dev/null || :' EXIT
    : > "$state/cleaning"
    timeline cleanup_begin
    timeline cleanup_marked
    [ -f "$state/dhcp" ] && [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha")" ] || return 1
    owned_process "$state/dnsmasq.pid" "$state/private.leases" && kill "$(cat "$state/dnsmasq.pid")" 2>/dev/null || :
    owned_process "$state/capture.pid" "$state/dhcp.pcap" && kill "$(cat "$state/capture.pid")" 2>/dev/null || :
    rule_back && iptables -D FORWARD -i wmbhsta0 -o br-lan -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT || :
    rule_out && iptables -D FORWARD -i br-lan -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT || :
    rule_dhcp && iptables -D INPUT -i br-lan -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT || :
    has_ns && ip netns del "$ns" || :
    has_veth && ip link del "$host" || :
    cp -p "$state/dhcp" "$config" || return 1
    has201 && ip -4 addr del "$gw/24" dev br-lan || :
    /etc/init.d/dnsmasq restart || return 1
    runtime_restored || return 1
    timeline cleanup_verified
    : > "$state/restored"
    rm -f "$state/active" "$active" "$bootlink" "$lateboot" "$boothook" "$latehook"
    printf 'restored=%s\n' "$id"
)
case "$action" in
preflight) preflight;;
start)
    [ "${WMESH_SAME_APPLY:-}" = YES ] || fail apply_gate
    owner_token=${WMESH_SAME_OWNER_TOKEN:-}
    case "$owner_token" in ''|*[!a-f0-9]*) fail bad_owner_token;; esac
    [ "${#owner_token}" = 16 ] || fail bad_owner_token
    seconds=${3:-}; case "$seconds" in ''|*[!0-9]*) fail bad_duration;; esac
    # Observe for 60 s; retain a bounded 15 s collection/cleanup margin.
    [ "$seconds" = 75 ] || fail bad_duration
    root_remaining=${WMESH_ROOT_GUARD_REMAINING_S:-}
    root_checked=${WMESH_ROOT_GUARD_CHECKED_EPOCH:-}
    case "$root_remaining:$root_checked" in *[!0-9:]*|:*|*:) fail missing_root_guard_receipt;; esac
    now=$(date -u +%s)
    [ "$root_remaining" -ge "$((seconds+35))" ] &&
    [ "$now" -ge "$root_checked" ] && [ "$now" -le "$((root_checked+5))" ] || fail root_guard_deadline
    preflight
    mkdir -m 0700 "$state"
    printf '%s\n' "$owner_token" > "$state/owner.token"
    cp -p "$config" "$state/dhcp"; hash "$state/dhcp" > "$state/dhcp.sha"
    hash /etc/config/network > "$state/network.sha"
    hash /usr/sbin/wmeshd > "$state/daemon.sha"
    cat /proc/sys/kernel/random/boot_id > "$state/boot"
    cat /sys/class/net/br-lan/ifindex > "$state/br.ifindex"
    cat /sys/class/net/wmbhsta0/ifindex > "$state/sta.ifindex"
    hash /tmp/dhcp.leases > "$state/leases.sha"
    cp -p /tmp/dhcp.leases "$state/leases"
    printf '%s\n' "$seconds" > "$state/seconds"
    printf '%s\n' "$id" > "$active"; : > "$state/active"
    printf '#!/bin/sh\nexec /bin/sh %s boot %s\n' "$self" "$id" > "$boothook"
    printf '#!/bin/sh\nexec /bin/sh %s postboot %s\n' "$self" "$id" > "$latehook"
    chmod 0700 "$boothook" "$latehook"
    ln -s ../init.d/wmesh-same-restore "$bootlink"
    ln -s ../init.d/wmesh-same-verify "$lateboot"
    done_apply=0
    trap '[ "$done_apply" = 1 ] || /bin/sh "$self" restore "$id" >/dev/null 2>&1 || :' EXIT HUP INT TERM
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$self" watch "$id" > "$state/watch.log" 2>&1 || fail watcher_start
    n=0; until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 8 ] || fail watcher_unready; sleep 1
    done
    path_ok && lease_subset && client_free || fail baseline_drift
    [ "$(date -u +%s)" -le "$((root_checked+15))" ] || fail root_guard_receipt_expired
    ip -4 addr add "$gw/24" dev br-lan
    uci set dhcp.lan.ignore=1; uci commit dhcp
    /etc/init.d/dnsmasq restart
    no_old_pool || fail stock_dhcp_still_serves_200
    hash "$config" > "$state/trial.sha"
    /usr/sbin/dnsmasq --conf-file=/dev/null --port=0 --interface=br-lan --bind-interfaces \
        --dhcp-range="$lease,$lease,255.255.255.0,1h" --dhcp-host="$mac,$lease" \
        --dhcp-option=3,"$gw" --dhcp-option=6,192.168.200.2 \
        --pid-file="$state/dnsmasq.pid" --dhcp-leasefile="$state/private.leases" --log-dhcp
    ip netns add "$ns"
    ip link add "$host" type veth peer name "$client"
    ip link set "$client" address "$mac"
    ip link set "$client" netns "$ns"
    ip link set "$host" master br-lan
    ip link set "$host" up
    ip netns exec "$ns" ip link set lo up
    ip netns exec "$ns" ip link set "$client" up
    iptables -I INPUT 1 -i br-lan -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT
    iptables -I FORWARD 1 -i br-lan -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT
    iptables -I FORWARD 1 -i wmbhsta0 -o br-lan -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT
    cat > "$state/lease.sh" <<'EOS'
#!/bin/sh
case "$1" in
bound|renew)
  printf 'ip=%s router=%s serverid=%s interface=%s\n' "$ip" "$router" "$serverid" "$interface" > "$WMESH_LEASE_RESULT"
  ip addr add "$ip/24" dev "$interface"
  ip route add default via "$router" dev "$interface"
  ;;
esac
EOS
    chmod 0700 "$state/lease.sh"
    start-stop-daemon -S -b -m -p "$state/capture.pid" -x /usr/sbin/tcpdump -- \
        -i br-lan -U -w "$state/dhcp.pcap" 'udp port 67 or 68' > "$state/capture.log" 2>&1 || fail capture_start
    n=0; until owned_process "$state/capture.pid" "$state/dhcp.pcap" && [ -f "$state/dhcp.pcap" ]; do
        n=$((n+1)); [ "$n" -le 10 ] || fail capture_unready; sleep 1
    done
    WMESH_LEASE_RESULT="$state/lease.result" ip netns exec "$ns" /sbin/udhcpc -i "$client" -s "$state/lease.sh" -q -n -t 4 -T 2 -p "$state/client.pid"
    # Probe a second, unknown client MAC while stock DHCP is disabled. It
    # must not elicit a legacy .200 offer; the packet capture audits both
    # exchanges. The first client's address is restored after this probe.
    ip netns exec "$ns" ip -4 addr flush dev "$client"
    ip netns exec "$ns" ip -4 route del default dev "$client" 2>/dev/null || :
    ip netns exec "$ns" ip link set "$client" down
    ip netns exec "$ns" ip link set "$client" address 02:11:22:33:44:56
    ip netns exec "$ns" ip link set "$client" up
    ip netns exec "$ns" /sbin/udhcpc -i "$client" -s /bin/true -q -n -t 2 -T 1 -p "$state/unknown.pid" > "$state/unknown-dhcp.log" 2>&1 || :
    ip netns exec "$ns" ip link set "$client" down
    ip netns exec "$ns" ip link set "$client" address "$mac"
    ip netns exec "$ns" ip link set "$client" up
    ip netns exec "$ns" ip -4 addr add "$lease/24" dev "$client"
    ip netns exec "$ns" ip -4 route add default via "$gw" dev "$client"
    sleep 1
    owned_process "$state/capture.pid" "$state/dhcp.pcap" && kill "$(cat "$state/capture.pid")" 2>/dev/null || :
    n=0; while owned_process "$state/capture.pid" "$state/dhcp.pcap"; do
        n=$((n+1)); [ "$n" -le 5 ] || fail capture_not_stopped; sleep 1
    done
    /usr/sbin/tcpdump -nn -r "$state/dhcp.pcap" 'udp src port 67' > "$state/dhcp-server-packets.txt" 2> "$state/capture-parse.log" || fail capture_parse
    awk 'index($0,"IP 192.168.201.1.67 >"){n++; next} NF{bad=1} END{exit bad || n!=2}' "$state/dhcp-server-packets.txt" || fail multiple_or_missing_dhcp_authority
    /usr/sbin/tcpdump -nn -vvv -r "$state/dhcp.pcap" 'udp src port 68' > "$state/dhcp-client-packets.txt" 2> "$state/client-capture-parse.log" || fail client_capture_parse
    awk '
        / IP / {if (unknown && discover) found=1; unknown=0; discover=0}
        /Client-Ethernet-Address 02:11:22:33:44:56/ {unknown=1}
        /DHCP-Message.*Discover/ {discover=1}
        END {if (unknown && discover) found=1; exit !found}
    ' "$state/dhcp-client-packets.txt" || fail unknown_mac_discover_not_captured
    grep -Fx "ip=$lease router=$gw serverid=$gw interface=$client" "$state/lease.result" || fail wrong_lease
    ip netns exec "$ns" /usr/bin/nslookup localhost 192.168.200.2 > "$state/dns.result" 2>&1 || fail advertised_dns_unreachable
    grep -Fq '127.0.0.1' "$state/dns.result" || fail advertised_dns_wrong_answer
    printf '%s\n' "$(( $(uptime) + seconds ))" > "$state/deadline.tmp"
    mv "$state/deadline.tmp" "$state/deadline"
    : > "$state/applied"
    timeline trial_applied
    trial_ok || fail trial_verify
    done_apply=1; trap - EXIT HUP INT TERM
    echo "trial=$id lease=$lease gateway=$gw seconds=$seconds"
    ;;
restore)
    n=0; until cleanup; do n=$((n+1)); [ "$n" -le 30 ] || fail cleanup_pending; sleep 1; done
    ;;
watch)
    : > "$state/watch.ready"
    started=$(uptime); seconds=$(cat "$state/seconds")
    setup_limit=$seconds; [ "$setup_limit" -le 30 ] || setup_limit=30
    timeline watch_ready
    while [ -f "$state/active" ]; do
        if [ -f "$state/applied" ]; then
            if [ ! -f "$state/deadline" ]; then
                timeline deadline_missing
                echo drift >> "$state/events"
                break
            fi
            deadline=$(cat "$state/deadline")
            case "$deadline" in ''|*[!0-9]*) timeline deadline_invalid; echo drift >> "$state/events"; break;; esac
            [ "$(uptime)" -lt "$deadline" ] || break
            if [ ! -f "$state/cleaning" ] && ! trial_ok; then
                # Explicit restore may start while trial_ok's source-bound
                # probe runs; retain the precise failed predicate and both
                # cleanup marker times before classifying a path drift.
                if [ -f "$state/cleaning" ]; then timeline watch_cleanup_race; continue; fi
                timeline watch_drift
                echo drift >> "$state/events"
                break
            fi
        elif [ "$(uptime)" -ge "$((started+setup_limit))" ]; then
            timeline apply_timeout
            echo apply_timeout >> "$state/events"
            break
        fi
        sleep 1
    done
    [ -f "$state/active" ] || exit 0
    if [ -f "$state/cleaning" ]; then
        timeline cleanup_in_progress_at_deadline
        n=0
        while [ -f "$state/active" ] && [ "$n" -lt 10 ]; do
            n=$((n+1)); sleep 1
        done
        [ -f "$state/active" ] || exit 0
    fi
    timeline watchdog_cleanup
    echo watchdog_cleanup >> "$state/events"
    until /bin/sh "$self" restore "$id"; do sleep 1; done
    ;;
boot)
    [ -f "$state/dhcp" ] && [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha")" ] || fail bad_snapshot
    cp -p "$state/dhcp" "$config"
    : > "$state/boot_restored"
    ;;
postboot)
    [ -f "$state/boot_restored" ] || exit 0
    if [ -f "$state/postboot.pid" ]; then
        p=$(cat "$state/postboot.pid")
        case "$p" in ''|*[!0-9]*) p=0;; esac
        if [ -r "/proc/$p/cmdline" ] && tr '\000' ' ' < "/proc/$p/cmdline" | grep -Fq "$self postboot_wait $id"; then exit 0; fi
        rm -f "$state/postboot.pid"
    fi
    start-stop-daemon -S -b -m -p "$state/postboot.pid" -x /bin/sh -- "$self" postboot_wait "$id" > "$state/postboot.log" 2>&1
    ;;
postboot_wait)
    next_restart=0
    while [ -f "$state/active" ]; do
        if runtime_restored; then
            : > "$state/restored"
            rm -f "$state/active" "$active" "$bootlink" "$lateboot" "$boothook" "$latehook"
            exit 0
        fi
        now=$(uptime)
        if [ "$now" -ge "$next_restart" ] && [ -e /sys/class/net/br-lan ] &&
           [ "$(hash "$config")" = "$(cat "$state/dhcp.sha")" ] &&
           { ! old_pool || ! pidof dnsmasq >/dev/null; }; then
            /etc/init.d/dnsmasq restart || :
            next_restart=$((now+10))
        fi
        sleep 2
    done
    ;;
check) trial_ok && echo trial=healthy;;
restored) [ -f "$state/restored" ] && [ ! -f "$state/active" ] && runtime_restored && echo restored=verified;;
*) exit 2;;
esac
