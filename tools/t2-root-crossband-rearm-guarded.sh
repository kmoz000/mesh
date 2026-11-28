#!/bin/sh
# One-shot root cross-band BSS rearm after QSDK reload cleared link VIFs.
# Keep the existing MLD parent; never delete MLD netdevs. The two trial
# link VIFs may remain inert after stop until the next normal Wi-Fi reload.
set -eu
set +x
umask 077

action=${1:-status}; id=${2:-}
dir=/tmp/run/wmeshd-root-crossband-rearm
active=$dir/active; ready=$dir/ready; lock=$dir/stop.lock
global=/var/run/hostapd/global
sae_file=/etc/wmeshd/backhaul.sae
boot=f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35
fail() { echo "crossband_error=$1" >&2; exit 1; }
mac() { cat "/sys/class/net/$1/address" 2>/dev/null; }
base() { basename "$(readlink "$1" 2>/dev/null)" 2>/dev/null; }
state() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^state=//p' | head -n 1; }
freq() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^freq=//p' | head -n 1; }
hash() { sha256sum "$1" 2>/dev/null | awk '{print $1}'; }
link() { iw dev "$1" info 2>/dev/null | grep -F "$2" >/dev/null; }
fallback() {
    [ "$(state wmbh0 wifi2)" = ENABLED ] && [ "$(freq wmbh0 wifi2)" = 6595 ] &&
    [ "$(mac wmbh0)" = 02:03:7f:12:dd:df ] &&
    [ "$(base /sys/class/net/wmbh0/master)" = br-lan ] &&
    ip -4 addr show dev br-lan | grep -q 'inet 10\.98\.98\.1/30 ' &&
    ping -c 1 -W 2 -I 10.98.98.1 10.98.98.2 >/dev/null 2>&1
}
stock() {
    [ "$(state ath1 wifi1)" = ENABLED ] && [ "$(freq ath1 wifi1)" = 5745 ] &&
    [ "$(state wmbh1 wifi1)" = ENABLED ] && [ "$(freq wmbh1 wifi1)" = 5745 ] &&
    [ "$(state ath3 wifi3)" = ENABLED ] && [ "$(freq ath3 wifi3)" = 5955 ] &&
    link wmbh1 'channel 149 (5745 MHz), width: 80 MHz' &&
    link ath3 'channel 1 (5955 MHz), width: 160 MHz' &&
    [ "$(hash /tmp/run/wmeshd-root-ap-wmbh1/hostapd.conf)" = 24ed26d2ba1ca57319ff45f08483b1825ff3cd44261d0fa2ffb60735fd977b15 ] &&
    [ "$(hash /tmp/run/wmeshd-root-ap/hostapd.conf)" = 9597e7f8864448d6751fed337a5b21e67b61b3a40378587dd383e1ff52942d10 ]
}
owned_parent() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
    [ "$(cat /sys/class/net/wmmld0/ifindex)" = 37 ] &&
    [ "$(mac wmmld0)" = 02:03:7f:12:dd:d0 ] &&
    [ "$(base /sys/class/net/wmmld0/phy80211)" = mld-phy0 ] &&
    [ -z "$(base /sys/class/net/wmmld0/master)" ] &&
    [ "$(cat /sys/class/net/wifi1/mldphy_name)" = mld-phy0 ] &&
    [ "$(cat /sys/class/net/wifi3/mldphy_name)" = mld-phy0 ] &&
    [ ! -e /sys/class/net/wmml1 ] && [ ! -e /sys/class/net/wmml2 ] &&
    [ ! -e /sys/class/net/wmml3 ] &&
    [ -z "$(state wmml1 wifi1)" ] && [ -z "$(state wmml3 wifi3)" ]
}
owned_trial_link() {
    name=$1 phy=$2
    [ ! -e "/sys/class/net/$name" ] && return 0
    [ -f "$dir/$name.mac" ] &&
    [ "$(mac "$name")" = "$(cat "$dir/$name.mac")" ] &&
    [ "$(base "/sys/class/net/$name/phy80211")" = "$phy" ] &&
    [ "$(base "/sys/class/net/$name/master")" = wmmld0 ] &&
    link "$name" 'mld_addr 02:03:7f:12:dd:d0' &&
    [ -z "$(ip -o -4 addr show dev "$name")" ]
}
remove() {
    wpa_cli -g "$global" raw REMOVE "$1" >/dev/null 2>&1 || :
    n=0
    while [ "$n" -lt 5 ]; do
        [ -z "$(state "$1" "$2")" ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
stop() {
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$id" ] || return 2
    mkdir "$lock" 2>/dev/null || return 1
    trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
    [ "$(cat /sys/class/net/wmmld0/ifindex)" = 37 ] &&
    [ "$(mac wmmld0)" = 02:03:7f:12:dd:d0 ] &&
    owned_trial_link wmml1 phy2 && owned_trial_link wmml3 phy4 || {
        : > "$dir/quarantined"; return 2;
    }
    # REMOVE is safe even if VIF creation failed before an owner was written.
    remove wmml3 wifi3 || return 1
    remove wmml1 wifi1 || return 1
    [ -e /sys/class/net/wmml1 ] && ip link set wmml1 down 2>/dev/null || :
    [ -e /sys/class/net/wmml3 ] && ip link set wmml3 down 2>/dev/null || :
    if [ -f "$dir/parent-bridge-attached" ]; then
        [ "$(base /sys/class/net/wmmld0/master)" = br-lan ] || {
            : > "$dir/quarantined"; return 2;
        }
        ip link set wmmld0 nomaster || return 1
    fi
    : > "$dir/stopped"; rm -f "$active"
    echo 'stop_result=bsses_removed_mld_netdevs_retained'
}
add() {
    reply=$(wpa_cli -g "$global" raw ADD "bss_config=$1:$dir/$1.conf" 2>/dev/null) || return 1
    [ "$reply" = OK ] || return 1
    n=0
    while [ "$n" -lt 15 ]; do
        [ "$(state "$1" "$2")" = ENABLED ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
case "$action" in
status) echo "active=$(cat "$active" 2>/dev/null || :)"; echo "wmml1=$(state wmml1 wifi1)"; echo "wmml3=$(state wmml3 wifi3)"; exit 0;;
stop) [ -n "$id" ] || id=$(cat "$active" 2>/dev/null || :); [ -n "$id" ] || fail no_active; stop; exit $?;;
watch)
    delay=${3:?}; [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || fail no_active
    echo "$$" > "$ready"; sleep "$delay"
    [ -f "$active" ] || exit 0
    while ! sh "$0" stop "$id"; do sleep 2; done
    exit 0;;
start)
    [ "$(id -u)" = 0 ] || fail root_required
    case "$id" in ''|*[!A-Za-z0-9_-]*) fail invalid_id;; esac
    [ "$(uci -q get wmesh.global.role)" = root ] || fail wrong_role
    set -- ${SSH_CONNECTION:-}
    [ "$#" -eq 4 ] && [ "$1" = 192.168.24.252 ] &&
        [ "$3" = 192.168.24.250 ] && [ "$4" = 22 ] || fail underlay_ssh_required
    [ ! -e "$dir" ] && [ ! -L "$dir" ] || fail stale_trial
    [ ! -e /sys/class/net/wmml1 ] && [ ! -e /sys/class/net/wmml2 ] &&
        [ ! -e /sys/class/net/wmml3 ] || fail trial_link_already_exists
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
        ip route show default | grep -q 'dev eth0' || fail eth0_missing
    [ -e "$global" ] && [ "$(stat -c '%u:%a' "$sae_file")" = 0:600 ] || fail prerequisites
    owned_parent && stock && fallback || fail baseline_changed
    [ -z "$(state wmml1 wifi1)" ] || fail existing_bss
    sae=$(tr -d '\r\n' < "$sae_file")
    case "$sae" in ''|*[!0-9a-fA-F]*) fail invalid_sae;; esac
    [ "${#sae}" = 64 ] || fail invalid_sae_length
    delay=${WATCHDOG_SECONDS:-120}
    case "$delay" in ''|*[!0-9]*) fail invalid_delay;; esac
    [ "$delay" -ge 30 ] && [ "$delay" -le 300 ] || fail invalid_delay
    if command -v setsid >/dev/null 2>&1; then detach=setsid
    elif command -v nohup >/dev/null 2>&1; then detach=nohup
    else fail detach_missing
    fi
    mkdir -m 0700 "$dir" || fail mkdir
    armed=0
    trap 'rc=$?; trap - EXIT; if [ "$rc" -ne 0 ]; then if [ "$armed" -eq 1 ]; then sh "$0" stop "$id" || :; else rm -rf "$dir"; fi; fi' EXIT
    printf '%s\n' "$boot" > "$dir/boot"
    ip -o link show dev wmmld0 > "$dir/mld.before"
    cp /tmp/run/wmeshd-root-ap-wmbh1/hostapd.conf "$dir/wmbh1.before"
    cp /tmp/run/wmeshd-root-ap/hostapd.conf "$dir/wmbh0.before"
    uci show wireless > "$dir/wireless.before"
    printf '%s\n' "$id" > "$active"
    armed=1
    $detach sh "$0" watch "$id" "$delay" > "$dir/watch.log" 2>&1 </dev/null &
    pid=$!; n=0
    while [ "$n" -lt 5 ]; do
        [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && break
        sleep 1; n=$((n+1))
    done
    [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && kill -0 "$pid" || fail watchdog_failed
    # The retained parent is empty after the prior QSDK reload. Add only the
    # disjoint 5 GHz and low-6 GHz links, then bridge the MLD for this window.
    iw phy phy2 interface add wmml1 type __ap mld_iface wmmld0 || fail link1_create
    mac wmml1 > "$dir/wmml1.mac"
    [ "$(base /sys/class/net/wmml1/phy80211)" = phy2 ] &&
        [ "$(base /sys/class/net/wmml1/master)" = wmmld0 ] &&
        link wmml1 'mld_addr 02:03:7f:12:dd:d0' || fail link1_owner
    iw phy phy4 interface add wmml3 type __ap mld_iface wmmld0 || fail link3_create
    mac wmml3 > "$dir/wmml3.mac"
    [ "$(base /sys/class/net/wmml3/phy80211)" = phy4 ] &&
        [ "$(base /sys/class/net/wmml3/master)" = wmmld0 ] &&
        link wmml3 'mld_addr 02:03:7f:12:dd:d0' || fail link3_owner
    ip link set wmmld0 master br-lan || fail parent_bridge
    : > "$dir/parent-bridge-attached"
    stock && fallback || fail post_create_service_changed
    mld_mac=$(mac wmmld0); link1_mac=$(mac wmml1); link3_mac=$(mac wmml3)
    for spec in 'wmml1 wifi1 149 128 1 155' 'wmml3 wifi3 1 134 2 15'; do
        set -- $spec; ifname=$1; radio=$2; channel=$3; op=$4; width=$5; center=$6
        cat > "$dir/$ifname.conf" <<EOF
driver=nl80211
interface=$ifname
ctrl_interface=/var/run/hostapd-$radio
wds_bridge=br-lan
ssid=wmesh-mlo
hw_mode=a
channel=$channel
op_class=$op
ieee80211n=1
ieee80211ac=1
ieee80211ax=1
ieee80211be=1
$( [ "$ifname" = wmml1 ] && printf '%s' 'ht_capab=[HT40+]' )
eht_oper_chwidth=$width
eht_oper_centr_freq_seg0_idx=$center
wmm_enabled=1
ignore_broadcast_ssid=0
wpa=2
wpa_key_mgmt=SAE
sae_password=$sae
sae_pwe=2
ieee80211w=2
wpa_pairwise=CCMP
mld_link_macs=$link1_mac $link3_mac
mld_link_ids=1 3
mld_mac_addr=$mld_mac
EOF
        chmod 0600 "$dir/$ifname.conf"
    done
    unset sae
    add wmml1 wifi1 || fail link1_bss
    stock && fallback || fail post_link1_service_changed
    add wmml3 wifi3 || fail link3_bss
    stock && fallback || fail post_link3_service_changed
    trap - EXIT
    echo 'result=both_bsses_enabled_association_unverified'
    echo "watchdog_pid=$pid trial_id=$id"
    ;;
*) fail invalid_action;;
esac
