#!/bin/sh
# T2 relay-only LAN uniqueness trial. It never changes eth0, wmbhsta0, radio,
# bridge membership, or wmeshd. A detached timer and early boot hook restore
# both UCI files and the original br-lan address unless explicitly committed.
set -eu
umask 077

action=${1:-}
id=${2:-}
case "$id" in ''|*[!A-Za-z0-9_-]*) echo 'invalid trial id' >&2; exit 2;; esac
[ "${#id}" -le 32 ] || exit 2
root=${WMESH_LAN_TEST_ROOT:-}
case "$root" in ''|/*) ;; *) exit 2;; esac
state="$root/root/wmesh-lan-$id"
active="$root/etc/wmesh-relay-lan.active"
hook="$root/etc/init.d/wmesh-relay-lan-rollback"
bootlink="$root/etc/rc.d/S14wmesh-relay-lan-rollback"
network="$root/etc/config/network"
dhcp="$root/etc/config/dhcp"
proc="$root/proc"
sys="$root/sys"
daemon="$root/usr/sbin/wmeshd"
service="$root/etc/init.d"
expected_daemon=921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647
[ -z "$root" ] || expected_daemon=${WMESH_LAN_TEST_DAEMON_SHA:-$expected_daemon}
relay_ip=10.98.98.2
root_ip=10.98.98.1
root_mgmt=10.255.255.38
old_lan=192.168.200.1/24
new_lan=192.168.200.2/24
fail() { echo "lan_guard_error=$*" >&2; exit 1; }
boot_id() { cat "$proc/sys/kernel/random/boot_id"; }
uptime() { awk '{print int($1)}' "$proc/uptime"; }
hash() { sha256sum "$1" | awk '{print $1}'; }
has_lan() { ip -o -4 addr show dev br-lan | grep -Fq "inet $1 "; }
safe_path() {
    [ "$(cat "$sys/class/net/eth0/carrier")" = 1 ] &&
    ip route show default | grep -Fq 'dev eth0' &&
    ip route get "$root_mgmt" | grep -Fq 'dev wantastic0' &&
    ip -o -4 addr show dev wmbhsta0 | grep -Fq "inet $relay_ip/30 " &&
    ip route get "$root_ip" from "$relay_ip" | grep -Fq 'dev wmbhsta0' &&
    wpa_cli -i wmbhsta0 status | grep -qx 'wpa_state=COMPLETED' &&
    wpa_cli -i wmbhsta0 status | grep -qx 'bssid=02:03:7f:12:dd:df' &&
    ping -I "$relay_ip" -c 1 -W 1 "$root_ip" >/dev/null 2>&1 &&
    ping -I wantastic0 -c 1 -W 1 "$root_mgmt" >/dev/null 2>&1
}
base_config() {
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.1 ] &&
    [ "$(uci -q get dhcp.lan.start)" = 2 ] &&
    [ "$(uci -q get dhcp.lan.limit)" = 250 ] &&
    [ "$(uci -q get dhcp.lan.ignore)" = 0 ] &&
    [ "$(uci -q get dhcp.lan.dhcpv6)" = server ] &&
    [ "$(uci -q get dhcp.lan.ra)" = server ]
}
trial_config() {
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ] || return 1
    profile=$(cat "$state/profile")
    if [ "$profile" = address-only ]; then
        [ "$(hash "$dhcp")" = "$(cat "$state/dhcp.sha256")" ] &&
        [ "$(uci -q get dhcp.lan.start)" = 2 ] &&
        [ "$(uci -q get dhcp.lan.limit)" = 250 ] &&
        [ "$(uci -q get dhcp.lan.ignore)" = 0 ] &&
        [ "$(uci -q get dhcp.lan.dhcpv6)" = server ] &&
        [ "$(uci -q get dhcp.lan.ra)" = server ]
    elif [ "$profile" = local-dhcp ]; then
        [ "$(uci -q get dhcp.lan.start)" = 3 ] &&
        [ "$(uci -q get dhcp.lan.limit)" = 249 ] &&
        [ "$(uci -q get dhcp.lan.ignore)" = 0 ] &&
        [ "$(uci -q get dhcp.lan.dhcpv6)" = server ] &&
        [ "$(uci -q get dhcp.lan.ra)" = server ] &&
        { [ -n "$root" ] || grep -Fq 'dhcp-range=set:lan,192.168.200.3,192.168.200.251,255.255.255.0' /var/etc/dnsmasq.conf.cfg01411c; }
    else
        [ "$(uci -q get dhcp.lan.ignore)" = 1 ] &&
        [ "$(uci -q get dhcp.lan.dhcpv6)" = disabled ] &&
        [ "$(uci -q get dhcp.lan.ra)" = disabled ]
    fi
}
preflight() {
    [ -n "$root" ] || [ "$(id -u)" = 0 ] || fail root_required
    [ ! -e "$state" ] && [ ! -e "$active" ] && [ ! -e "$bootlink" ] || fail existing_trial
    [ ! -e "$root/etc/wmeshd-wired-client-v2.active" ] || fail other_wired_trial
    [ "$(hash "$daemon")" = "$expected_daemon" ] || fail installed_binary_changed
    [ -f "$network" ] && [ -f "$dhcp" ] || fail missing_config
    base_config || fail unexpected_config
    has_lan "$old_lan" && ! has_lan "$new_lan" || fail unexpected_lan_address
    [ "$(ip -o -4 addr show dev br-lan | grep -c ' inet ' || :)" = 1 ] || fail extra_lan_address
    [ "$(cat "$sys/class/net/eth5/carrier")" = 0 ] || fail client_port_in_use
    ip -o link show dev eth1 | grep -Fq 'state DOWN' || fail wired_uplink_in_use
    [ ! -s "$root/tmp/dhcp.leases" ] || fail relay_has_dhcp_lease
    stations=$(hostapd_cli -p /var/run/hostapd-wifi3 -i ath3 all_sta) || fail client_inventory_unavailable
    [ -z "$stations" ] || fail relay_has_wifi_client
    [ -x "$service/dnsmasq" ] && [ -x "$service/odhcpd" ] || fail dhcp_service_missing
    safe_path || fail path_unhealthy
}
trial_live() {
    trial_config || { echo 'trial_check=uci' >> "$state/events"; return 1; }
    has_lan "$new_lan" && ! has_lan "$old_lan" || { echo 'trial_check=lan_address' >> "$state/events"; return 1; }
    [ "$(ip -o -4 addr show dev br-lan | grep -c ' inet ' || :)" = 1 ] || { echo 'trial_check=extra_address' >> "$state/events"; return 1; }
    [ "$(boot_id)" = "$(cat "$state/boot")" ] || { echo 'trial_check=boot' >> "$state/events"; return 1; }
    [ "$(cat "$sys/class/net/eth0/ifindex")" = "$(cat "$state/eth0.ifindex")" ] || { echo 'trial_check=eth0_identity' >> "$state/events"; return 1; }
    [ "$(cat "$sys/class/net/wmbhsta0/ifindex")" = "$(cat "$state/sta.ifindex")" ] || { echo 'trial_check=sta_identity' >> "$state/events"; return 1; }
    [ "$(hash "$daemon")" = "$expected_daemon" ] || { echo 'trial_check=daemon_hash' >> "$state/events"; return 1; }
    safe_path || { echo 'trial_check=path' >> "$state/events"; return 1; }
}
snapshot_runtime() {
    {
        date -u
        ip -o -4 addr show dev br-lan
        ip route show default
        ip route get "$root_mgmt"
        ip route get "$root_ip" from "$relay_ip"
        wpa_cli -i wmbhsta0 status
        uci -q get network.lan.ipaddr
        uci -q get dhcp.lan.ignore
        uci -q get dhcp.lan.start
        uci -q get dhcp.lan.limit
        uci -q get dhcp.lan.dhcpv6
        uci -q get dhcp.lan.ra
        grep -F 'dhcp-range=set:lan,' /var/etc/dnsmasq.conf.cfg01411c || :
    } > "$state/post_apply_readback" 2>&1
}
restore() {
    [ -f "$state/network" ] && [ -f "$state/dhcp" ] || fail missing_snapshot
    [ "$(hash "$state/network")" = "$(cat "$state/network.sha256")" ] || fail bad_network_snapshot
    [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha256")" ] || fail bad_dhcp_snapshot
    [ ! -f "$state/committed" ] || fail already_committed
    [ -f "$state/restored" ] && exit 0
    mkdir "$state/restore.lock" 2>/dev/null || fail restore_busy
    trap 'rmdir "$state/restore.lock" 2>/dev/null || :' EXIT
    if has_lan "$new_lan"; then ip -4 addr del "$new_lan" dev br-lan || fail restore_del_new; fi
    if ! has_lan "$old_lan"; then ip -4 addr add "$old_lan" dev br-lan || fail restore_add_old; fi
    cp -p "$state/network" "$network"
    cp -p "$state/dhcp" "$dhcp"
    "$service/dnsmasq" restart || fail restore_dnsmasq
    if [ "$(cat "$state/profile")" = full ]; then
        "$service/odhcpd" restart || fail restore_odhcpd
    fi
    base_config && has_lan "$old_lan" && ! has_lan "$new_lan" &&
    [ "$(hash "$network")" = "$(cat "$state/network.sha256")" ] &&
    [ "$(hash "$dhcp")" = "$(cat "$state/dhcp.sha256")" ] || fail restore_verify
    safe_path || echo 'post_restore_path_unhealthy' >> "$state/events"
    : > "$state/restored"
    rm -f "$active" "$state/active" "$bootlink" "$hook"
    echo "restored=$id lan=$old_lan"
}

case "$action" in
preflight) preflight; echo "preflight=ok relay_lan=$old_lan router_underlay=eth0 host_management=unverified" ;;
start)
    [ "${WMESH_LAN_APPLY:-}" = YES ] || fail apply_gate
    case "$0" in /*) ;; *) fail absolute_script_required;; esac
    seconds=${3:-}
    case "$seconds" in ''|*[!0-9]*) fail invalid_seconds;; esac
    [ "$seconds" -ge 30 ] && [ "$seconds" -le 180 ] || fail duration_bounds
    profile=${WMESH_LAN_PROFILE:-full}
    case "$profile" in full|address-only|local-dhcp) ;; *) fail invalid_profile;; esac
    preflight
    mkdir -m 0700 "$state"
    cp -p "$network" "$state/network"
    cp -p "$dhcp" "$state/dhcp"
    hash "$state/network" > "$state/network.sha256"
    hash "$state/dhcp" > "$state/dhcp.sha256"
    boot_id > "$state/boot"
    cat "$sys/class/net/eth0/ifindex" > "$state/eth0.ifindex"
    cat "$sys/class/net/wmbhsta0/ifindex" > "$state/sta.ifindex"
    printf '%s\n' "$seconds" > "$state/seconds"
    printf '%s\n' "$profile" > "$state/profile"
    printf '%s\n' "$id" > "$active"
    printf '#!/bin/sh\nexec /bin/sh %s boot %s\n' "$0" "$id" > "$hook"
    chmod 0700 "$hook"
    ln -s ../init.d/wmesh-relay-lan-rollback "$bootlink"
    completed=0
    trap '[ "$completed" = 1 ] || /bin/sh "$0" restore "$id" >/dev/null 2>&1 || :' EXIT HUP INT TERM
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$0" watch "$id" > "$state/watch.log" 2>&1 || fail watcher_start
    n=0
    until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 8 ] || fail watcher_not_ready
        sleep 1
    done
    uci set network.lan.ipaddr=192.168.200.2
    uci commit network
    if [ "$profile" = full ]; then
        uci set dhcp.lan.ignore=1
        uci set dhcp.lan.dhcpv6=disabled
        uci set dhcp.lan.ra=disabled
        uci commit dhcp
    elif [ "$profile" = local-dhcp ]; then
        uci set dhcp.lan.start=3
        uci set dhcp.lan.limit=249
        uci commit dhcp
    fi
    ip -4 addr del "$old_lan" dev br-lan
    ip -4 addr add "$new_lan" dev br-lan
    "$service/dnsmasq" restart
    if [ "$profile" = full ]; then "$service/odhcpd" restart; fi
    snapshot_runtime
    trial_live || fail trial_verify
    : > "$state/active"
    completed=1
    trap - EXIT HUP INT TERM
    echo "trial=$id lan=$new_lan seconds=$seconds watchdog_pid=$(cat "$state/watch.pid")"
    ;;
watch)
    [ -f "$state/network" ] && [ -f "$state/dhcp" ] || fail missing_snapshot
    : > "$state/watch.ready"
    started=$(uptime)
    seconds=$(cat "$state/seconds")
    while [ "$(uptime)" -lt "$((started+seconds))" ]; do
        [ -f "$state/restored" ] && exit 0
        [ -f "$state/boot_restored" ] && exit 0
        [ -f "$state/committed" ] && exit 0
        if [ -f "$state/active" ]; then
            if ! trial_live; then
                echo 'watch_abort=path_or_config_drift' >> "$state/events"
                until /bin/sh "$0" restore "$id"; do sleep 1; done
                exit 0
            fi
        elif [ "$(uptime)" -ge "$((started+25))" ]; then
            echo 'watch_abort=apply_timeout' >> "$state/events"
            until /bin/sh "$0" restore "$id"; do sleep 1; done
            exit 0
        fi
        sleep 1
    done
    echo 'watch_abort=deadline' >> "$state/events"
    until /bin/sh "$0" restore "$id"; do sleep 1; done
    ;;
boot)
    [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || fail inactive_boot
    [ -f "$state/network" ] && [ -f "$state/dhcp" ] || fail missing_snapshot
    [ "$(hash "$state/network")" = "$(cat "$state/network.sha256")" ] || fail bad_network_snapshot
    [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha256")" ] || fail bad_dhcp_snapshot
    [ ! -f "$state/committed" ] || exit 0
    cp -p "$state/network" "$network"
    cp -p "$state/dhcp" "$dhcp"
    : > "$state/boot_restored"
    rm -f "$active" "$state/active" "$bootlink" "$hook"
    echo "boot_restored=$id"
    ;;
restore) restore ;;
commit)
    [ "${WMESH_LAN_COMMIT:-}" = YES ] || fail commit_gate
    [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || fail inactive_trial
    trial_live || fail trial_not_healthy
    : > "$state/committed"
    rm -f "$active" "$state/active" "$bootlink" "$hook"
    echo "committed=$id lan=$new_lan"
    ;;
status)
    [ -f "$state/network" ] || fail missing_trial
    echo "trial=$id active=$([ -f "$state/active" ] && echo yes || echo no) restored=$([ -f "$state/restored" ] && echo yes || echo no) committed=$([ -f "$state/committed" ] && echo yes || echo no)"
    ip -o -4 addr show dev br-lan
    uci -q get network.lan.ipaddr
    uci -q get dhcp.lan.ignore
    uci -q get dhcp.lan.dhcpv6
    uci -q get dhcp.lan.ra
    ;;
*) fail 'usage: preflight|start|watch|boot|restore|commit|status ID [seconds]' ;;
esac
