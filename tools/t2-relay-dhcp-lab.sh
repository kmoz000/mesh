#!/bin/sh
# Temporary two-router DHCP+L3 lab. No UCI, radio, br-lan or daemon changes.
set -eu
set +x
umask 077
action=${1:-}; role=${2:-}; id=${3:-}
case "$role" in root|relay) ;; *) exit 2;; esac
case "$id" in ''|*[!a-zA-Z0-9]*) exit 2;; esac
[ "${#id}" -le 7 ] || exit 2
case "$0" in /*) self=$0;; *) exit 2;; esac
state="/tmp/wmesh-dhcp-$role-$id"
br="bl$id"; host="vh$id"; client="vc$id"; ns="vn$id"
prefix=192.168.201.0/24; gw=192.168.201.1; lease=192.168.201.10
mac=02:11:22:33:44:55
event() { printf '%s\n' "$1" >> "$state/events"; }
hash() { sha256sum "$1" | awk '{print $1}'; }
has_ns() { ip netns list | grep -q "^$ns[[:space:]]"; }
has_br() { ip link show "$br" >/dev/null 2>&1; }
route_root() { ip -4 route show "$prefix" | grep -Fq 'via 10.98.98.2 dev br-lan'; }
rule_out() { iptables -C FORWARD -i "$br" -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT 2>/dev/null; }
rule_back() { iptables -C FORWARD -i wmbhsta0 -o "$br" -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT 2>/dev/null; }
rule_dhcp() { iptables -C INPUT -i "$br" -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT 2>/dev/null; }
base_ok() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$state/boot")" ] &&
    [ "$(hash /etc/config/network)" = "$(cat "$state/network.sha")" ] &&
    [ "$(hash /etc/config/dhcp)" = "$(cat "$state/dhcp.sha")" ] &&
    [ "$(hash /usr/sbin/wmeshd)" = "$(cat "$state/daemon.sha")" ] &&
    ip -4 route show default | grep -q 'dev eth0' || return 1
    if [ "$role" = root ]; then
        ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.1/24' &&
        ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan' &&
        ip -4 route get 10.255.255.39 from 10.255.255.38 | grep -q 'dev wantastic0'
    else
        ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.2/24' &&
        ip -4 addr show dev wmbhsta0 | grep -q 'inet 10.98.98.2/30' &&
        ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' &&
        ip -4 route get 10.255.255.38 from 10.255.255.39 | grep -q 'dev wantastic0' &&
        wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status | grep -q '^bssid=02:03:7f:12:dd:df$'
    fi
}
preflight() {
    [ "$(id -u)" = 0 ] && [ ! -e "$state" ] || return 1
    [ -z "$(ip -4 route show "$prefix")" ] || return 1
    if [ "$role" = relay ]; then
        ! has_ns && ! has_br &&
        [ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] &&
        [ -x /usr/sbin/dnsmasq ] && [ -x /sbin/udhcpc ] &&
        ! rule_out && ! rule_back && ! rule_dhcp
    fi
}
verify() {
    [ -f "$state/active" ] && [ -f "$state/applied" ] && base_ok || return 1
    if [ "$role" = root ]; then
        route_root && ip -4 route get "$lease" from 10.98.98.1 | grep -q 'via 10.98.98.2 dev br-lan'
    else
        has_br && has_ns && rule_out && rule_back && rule_dhcp &&
        ip -4 addr show dev "$br" | grep -q "inet $gw/24" &&
        bridge link show dev "$host" | grep -q "master $br" &&
        [ -f "$state/dnsmasq.pid" ] && kill -0 "$(cat "$state/dnsmasq.pid")" 2>/dev/null
    fi
}
cleanup() {
    [ -d "$state" ] || return 0
    : > "$state/cleaning"
    if [ "$role" = root ]; then
        route_root && ip -4 route del "$prefix" via 10.98.98.2 dev br-lan || :
        route_root && return 1
    else
        [ -f "$state/dnsmasq.pid" ] && kill "$(cat "$state/dnsmasq.pid")" 2>/dev/null || :
        rule_dhcp && iptables -D INPUT -i "$br" -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT || :
        rule_back && iptables -D FORWARD -i wmbhsta0 -o "$br" -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT || :
        rule_out && iptables -D FORWARD -i "$br" -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT || :
        has_ns && ip netns del "$ns" || :
        has_br && ip link del "$br" || :
        rule_out && return 1
        rule_back && return 1
        rule_dhcp && return 1
        has_ns && return 1
        has_br && return 1
    fi
    rm -f "$state/active" "$state/applied" "$state/cleaning"
    event cleaned
}
case "$action" in
arm)
    preflight || { echo preflight_failed >&2; exit 1; }
    mkdir -m 0700 "$state"
    cat /proc/sys/kernel/random/boot_id > "$state/boot"
    hash /etc/config/network > "$state/network.sha"
    hash /etc/config/dhcp > "$state/dhcp.sha"
    hash /usr/sbin/wmeshd > "$state/daemon.sha"
    awk '{print int($1)}' /proc/uptime > "$state/armed.uptime"
    : > "$state/active"
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$self" watch "$role" "$id" > "$state/watch.log" 2>&1 || { cleanup; exit 1; }
    n=0
    until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 5 ] || { cleanup; exit 1; }; sleep 1
    done
    echo "armed=$role:$id"
    ;;
apply)
    [ -f "$state/active" ] && [ ! -f "$state/applied" ] && base_ok || exit 1
    done_apply=0
    trap '[ "$done_apply" = 1 ] || cleanup' EXIT HUP INT TERM
    if [ "$role" = root ]; then
        [ -z "$(ip -4 route show "$prefix")" ] || exit 1
        ip -4 route add "$prefix" via 10.98.98.2 dev br-lan
    else
        ! has_ns && ! has_br || exit 1
        ip link add "$br" type bridge
        ip addr add "$gw/24" dev "$br"
        ip link set "$br" up
        ip netns add "$ns"
        ip link add "$host" type veth peer name "$client"
        ip link set "$client" address "$mac"
        ip link set "$client" netns "$ns"
        ip link set "$host" master "$br"
        ip link set "$host" up
        ip netns exec "$ns" ip link set lo up
        ip netns exec "$ns" ip link set "$client" up
        iptables -I INPUT 1 -i "$br" -p udp -s 0.0.0.0/32 -d 255.255.255.255/32 --sport 68 --dport 67 -j ACCEPT
        iptables -I FORWARD 1 -i "$br" -o wmbhsta0 -s "$lease/32" -d 10.98.98.1/32 -j ACCEPT
        iptables -I FORWARD 1 -i wmbhsta0 -o "$br" -s 10.98.98.1/32 -d "$lease/32" -j ACCEPT
        /usr/sbin/dnsmasq --conf-file=/dev/null --port=0 --interface="$br" --bind-interfaces \
            --dhcp-range="$lease,$lease,255.255.255.0,1h" --dhcp-host="$mac,$lease" \
            --dhcp-option=3,"$gw" --dhcp-option=6,"$gw" \
            --pid-file="$state/dnsmasq.pid" --dhcp-leasefile="$state/leases" --log-dhcp
    fi
    : > "$state/applied"
    verify || exit 1
    done_apply=1
    trap - EXIT HUP INT TERM
    echo "applied=$role:$id"
    ;;
lease)
    [ "$role" = relay ] && verify || exit 1
    cat > "$state/lease.sh" <<'EOS'
#!/bin/sh
case "$1" in
bound|renew)
  printf 'ip=%s router=%s serverid=%s interface=%s\n' "$ip" "$router" "$serverid" "$interface" > "$WMESH_DHCP_LEASE_RESULT"
  ip addr add "$ip/24" dev "$interface"
  ip route add default via "$router" dev "$interface"
  ;;
esac
EOS
    chmod 0700 "$state/lease.sh"
    WMESH_DHCP_LEASE_RESULT="$state/lease.result" ip netns exec "$ns" /sbin/udhcpc -i "$client" -s "$state/lease.sh" -q -n -t 4 -T 2 -p "$state/client.pid"
    ip netns exec "$ns" ip -4 addr show dev "$client"
    ip netns exec "$ns" ip -4 route show default
    cat "$state/lease.result"
    ;;
verify) verify && echo "verified=$role:$id" ;;
cleanup) cleanup && echo "cleaned=$role:$id" ;;
deadline)
    [ "$role" = root ] && verify || exit 1
    armed=$(cat "$state/armed.uptime")
    now=$(awk '{print int($1)}' /proc/uptime)
    remaining=$((armed+120-now))
    [ "$remaining" -gt 0 ] || exit 1
    echo "root_guard_remaining_s=$remaining trial=$id"
    ;;
watch)
    [ -f "$state/active" ] || exit 0
    : > "$state/watch.ready"
    armed=$(cat "$state/armed.uptime")
    while [ "$(awk '{print int($1)}' /proc/uptime)" -lt "$((armed+120))" ] && [ -f "$state/active" ]; do
        if ! base_ok; then event invariant_failed; break; fi
        if [ -f "$state/applied" ] && [ ! -f "$state/cleaning" ] && ! verify; then event apply_drift; break; fi
        sleep 1
    done
    [ -f "$state/active" ] && event watchdog_cleanup || :
    n=0
    while [ -f "$state/active" ] && [ "$n" -lt 30 ]; do
        cleanup && exit 0
        n=$((n+1)); sleep 1
    done
    ;;
*) exit 2;;
esac
