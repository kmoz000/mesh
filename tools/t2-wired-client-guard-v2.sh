#!/bin/sh
# Router-local rollback guard for a candidate21 wired/client trial.
# It never activates bridging, changes UCI, or takes eth0 down. Install this
# exact script at /root/t2-wired-client-guard-v2.sh before running start.
set -eu
set +x
umask 077

action=${1:-}
role=${2:-}
save_dir=${3:-}
guard=/root/t2-wired-client-guard-v2.sh
boot_source=/root/t2-wired-client-boot-v2.sh
boot_target=/etc/init.d/wmeshd-wired-client-v2-rollback
active=/etc/wmeshd-wired-client-v2.active
files='wmesh:/etc/config/wmesh network:/etc/config/network dhcp:/etc/config/dhcp wireless:/etc/config/wireless daemon:/usr/sbin/wmeshd daemon-service:/etc/init.d/wmeshd ap-service:/etc/init.d/wmeshd-root-ap ap-helper:/usr/libexec/wmeshd-root-ap'
candidate21=699a033b2d48ae82d8534aa7fa271318a1b410e9e7643211c624935eaa86c73c

die() { echo "wired_client_guard_error=$1" >&2; exit 1; }
hash_file() { sha256sum "$1" | awk '{print $1}'; }
master() { readlink "/sys/class/net/$1/master" 2>/dev/null | sed 's@.*/@@'; }
ifindex() { cat "/sys/class/net/$1/ifindex" 2>/dev/null; }
eth0_ok() {
    [ "$(cat /sys/class/net/eth0/carrier 2>/dev/null)" = 1 ] &&
        ip route show default | grep -q 'dev eth0'
}
relay_address_count() {
    ip -o -4 addr show | grep -Fc 'inet 10.98.98.2/30 ' || :
}
ssh_ok() {
    case "$role" in
    root) printf '%s\n' "${SSH_CONNECTION:-}" | grep -Eq '^192\.168\.24\.252 [0-9]+ 192\.168\.24\.250 22$' ;;
    relay) printf '%s\n' "${SSH_CONNECTION:-}" | grep -Eq '^192\.168\.24\.250 [0-9]+ 192\.168\.24\.252 22$' ;;
    esac
}
check_args() {
    case "$role" in root|relay) ;; *) die invalid_role;; esac
    case "$save_dir" in /root/wmeshd-wired-client-v2-*) ;; *) die invalid_save_dir;; esac
    id=${save_dir#/root/wmeshd-wired-client-v2-}
    case "$id" in ''|*[!A-Za-z0-9_-]*) die invalid_trial_id;; esac
}
save_one() {
    name=$1 dest=$2
    if [ -e "$dest" ]; then
        cp -p "$dest" "$save_dir/$name"
        hash_file "$save_dir/$name" > "$save_dir/$name.sha256"
    else
        : > "$save_dir/$name.absent"
    fi
}
verify_one() {
    name=$1
    [ ! -f "$save_dir/$name.absent" ] || return 0
    [ -f "$save_dir/$name" ] && [ -f "$save_dir/$name.sha256" ] &&
        [ "$(hash_file "$save_dir/$name")" = "$(cat "$save_dir/$name.sha256")" ]
}
restore_one() {
    name=$1 dest=$2
    if [ -f "$save_dir/$name.absent" ]; then
        rm -f "$dest"
    else
        tmp="$dest.wmeshd-wired-rollback.$$"
        cp -p "$save_dir/$name" "$tmp"
        mv -f "$tmp" "$dest"
    fi
}
current_one_matches() {
    name=$1 dest=$2
    if [ -f "$save_dir/$name.absent" ]; then
        [ ! -e "$dest" ]
    else
        [ -f "$dest" ] &&
            [ "$(hash_file "$dest")" = "$(cat "$save_dir/$name.sha256")" ]
    fi
}
each_file() {
    for entry in $files; do
        name=${entry%%:*}
        dest=${entry#*:}
        "$@" "$name" "$dest" || return 1
    done
}
snapshot_ok() {
    [ -f "$save_dir/snapshot.ready" ] &&
        [ "$(cat "$save_dir/role")" = "$role" ] &&
        [ -f "$save_dir/addresses.before" ] &&
        [ -f "$save_dir/addresses.normalized" ] &&
        [ -f "$save_dir/routes.before" ] &&
        [ -f "$save_dir/br-lan.cidrs" ] &&
        each_file verify_one
}
file_changed() { ! current_one_matches "$1" "$2"; }
lan_cidrs() {
    ip -o -4 addr show dev br-lan | awk '$3 == "inet" {print $4}' | sort
}
normalized_addrs() {
    ip -o -4 addr show | awk '$3 == "inet" {print $2, $4}' | sort
}
restore_lan_address() {
    # Only the test LAN address belongs to this trial. The root's 10.98.98.1/30
    # backhaul address must stay on br-lan throughout rollback.
    [ "$(lan_cidrs)" = "$(cat "$save_dir/br-lan.cidrs")" ] && return 0
    current_cidrs=$(lan_cidrs)
    case "$role" in
    root) printf '%s\n' "$current_cidrs" | grep -qx '10.98.98.1/30' || return 2 ;;
    esac
    for cidr in $current_cidrs; do
        case "$cidr" in
        10.98.98.1/30) [ "$role" = root ] || return 2 ;;
        192.168.200.1/24|192.168.200.2/24) ;;
        *) return 2 ;;
        esac
    done
    if printf '%s\n' "$current_cidrs" | grep -qx '192.168.200.2/24'; then
        ip -4 addr del 192.168.200.2/24 dev br-lan || return 1
    fi
    if ! ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.1/24 '; then
        ip -4 addr add 192.168.200.1/24 dev br-lan || return 1
    fi
    [ "$(lan_cidrs)" = "$(cat "$save_dir/br-lan.cidrs")" ] || return 1
}
live_state_ok() {
    baseline_ok &&
        normalized_addrs | cmp -s "$save_dir/addresses.normalized" &&
        ip route show | cmp -s "$save_dir/routes.before"
}
disarm() {
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$role $save_dir" ] || return 1
    rm -f "$active"
    "$boot_target" disable 2>/dev/null || :
    rm -f "$boot_target"
    if [ "${WMESH_WIRED_BOOT:-0}" != 1 ] && [ -f "$save_dir/watch.pid" ]; then
        pid=$(cat "$save_dir/watch.pid")
        case "$pid" in ''|*[!0-9]*) ;; *) [ "$pid" = "$$" ] || kill "$pid" 2>/dev/null || :;; esac
    fi
    rm -f "$save_dir/watch.ready" "$save_dir/watch.pid"
}
baseline_ok() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$save_dir/boot-id")" ] &&
        eth0_ok &&
        each_file current_one_matches &&
        [ "$(ifindex eth0)" = "$(cat "$save_dir/eth0.ifindex")" ] &&
        [ "$(ifindex eth1)" = "$(cat "$save_dir/eth1.ifindex")" ] &&
        [ "$(master eth1)" = "$(cat "$save_dir/eth1.master")" ] &&
        ip -o link show eth1 | grep -q 'state DOWN' &&
        [ ! -e /sys/class/net/wmbhsta1 ] &&
        { [ "$role" != relay ] || {
            [ "$(relay_address_count)" = 1 ] &&
                ip -o -4 addr show dev wmbhsta0 | grep -Fq 'inet 10.98.98.2/30 '
        }; } &&
        [ -z "$(ip -o -4 addr show | grep '10\.99\.99\.' || :)" ]
}
baseline_unchanged() {
    [ ! -f "$save_dir/needs-netifd-reconcile" ] && baseline_ok &&
        ip -o -4 addr show | cmp -s "$save_dir/addresses.before" &&
        ip route show | cmp -s "$save_dir/routes.before"
}
restore_station() {
    [ "$role" = relay ] || return 0
    [ -e /sys/class/net/wmbhsta1 ] || return 0
    ip link set wmbhsta1 nomaster 2>/dev/null || :
    # The dedicated station's own guard performs identity-checked deletion.
    # Refuse to erase an interface whose guard was not registered first.
    [ -f "$save_dir/station.guard" ] || return 2
    read -r helper trial < "$save_dir/station.guard" || return 1
    case "$helper" in /tmp/t2-relay-5g-sta-multiap-guarded*.sh) ;; *) return 2;; esac
    [ -f "$helper" ] && [ ! -L "$helper" ] || return 2
    [ "$(hash_file "$helper")" = "$(cat "$save_dir/station.guard.sha256")" ] || return 2
    [ "$(ifindex wmbhsta1)" = "$(cat "$save_dir/station.ifindex")" ] || return 2
    sh "$helper" stop "$trial" || return 1
    [ ! -e /sys/class/net/wmbhsta1 ]
}
rollback_once() {
    snapshot_ok || die snapshot_invalid
    [ ! -f "$save_dir/committed" ] || return 0
    if [ -f "$save_dir/rolled-back" ]; then disarm; return $?; fi
    [ -f "$active" ] && [ "$(cat "$active")" = "$role $save_dir" ] ||
        die active_trial_mismatch
    mkdir "$save_dir/finalize.lock" 2>/dev/null || return 1
    trap 'rmdir "$save_dir/finalize.lock" 2>/dev/null || :' EXIT HUP INT TERM
    if [ "${WMESH_WIRED_BOOT:-0}" = 1 ]; then
        # S14 runs before network and the daemon. A same-boot invocation can
        # still have live trial state and must take the runtime restore path.
        [ "$(cat /proc/sys/kernel/random/boot_id)" != "$(cat "$save_dir/boot-id")" ] || return 2
        each_file restore_one || return 1
        each_file current_one_matches || return 1
        rm -f "$save_dir/needs-netifd-reconcile" "$save_dir/quarantined"
        : > "$save_dir/rolled-back"
        disarm || return 1
        sync
        echo 'rollback_mode=boot'
        echo "rollback_role=$role"
        return 0
    fi
    # An unchanged trial needs only disarming. Reloading QSDK networking here
    # disrupts healthy radios even though there is nothing to restore.
    if baseline_unchanged; then
        : > "$save_dir/rolled-back"
        disarm || return 1
        sync
        echo 'rollback_mode=noop'
        echo "rollback_role=$role"
        return 0
    fi
    # Refuse unknown pre-existing L2/L3 state before changing live networking.
    [ "$(ifindex eth0)" = "$(cat "$save_dir/eth0.ifindex")" ] &&
        [ "$(ifindex eth1)" = "$(cat "$save_dir/eth1.ifindex")" ] &&
        eth0_ok && [ "$(master eth1)" = '' -o "$(master eth1)" = br-lan ] || return 2
    [ "$(cat "$save_dir/eth1.master")" = '' ] || return 2
    daemon_changed=0 ap_changed=0 dhcp_changed=0 lan_changed=0
    # Restoring UCI and live addresses cannot prove netifd discarded a trial
    # configuration it has already loaded. Keep the guard armed until boot.
    file_changed network /etc/config/network && : > "$save_dir/needs-netifd-reconcile"
    for service_input in wmesh:/etc/config/wmesh daemon:/usr/sbin/wmeshd daemon-service:/etc/init.d/wmeshd; do
        name=${service_input%%:*}; dest=${service_input#*:}
        file_changed "$name" "$dest" && daemon_changed=1
    done
    for ap_input in wmesh:/etc/config/wmesh wireless:/etc/config/wireless ap-service:/etc/init.d/wmeshd-root-ap ap-helper:/usr/libexec/wmeshd-root-ap; do
        name=${ap_input%%:*}; dest=${ap_input#*:}
        file_changed "$name" "$dest" && ap_changed=1
    done
    file_changed dhcp /etc/config/dhcp && dhcp_changed=1
    [ "$(lan_cidrs)" = "$(cat "$save_dir/br-lan.cidrs")" ] || lan_changed=1
    if [ -f "$save_dir/dnsmasq.running" ]; then
        pidof dnsmasq >/dev/null 2>&1 || dhcp_changed=1
    else
        pidof dnsmasq >/dev/null 2>&1 && dhcp_changed=1
    fi
    if [ -f "$save_dir/daemon.running" ]; then
        pidof wmeshd >/dev/null 2>&1 || daemon_changed=1
    else
        pidof wmeshd >/dev/null 2>&1 && daemon_changed=1
    fi
    # Detach BOTH possible relay uplinks before restoring L3 state.
    # Never touch eth0; it is the independent management path.
    ip link set eth1 nomaster 2>/dev/null || :
    [ "$role" != relay ] || {
        ip link set wmbhsta1 nomaster 2>/dev/null || :
        ip link set wmbhsta0 nomaster 2>/dev/null || :
        for trial_iface in eth1 wmbhsta1; do
            [ -e "/sys/class/net/$trial_iface" ] || continue
            if ip -o -4 addr show dev "$trial_iface" | grep -Fq 'inet 10.98.98.2/30 '; then
                ip addr del 10.98.98.2/30 dev "$trial_iface" || return 1
            fi
        done
    }
    if [ "$role" = relay ] && [ "$daemon_changed" = 1 ]; then
        /etc/init.d/wmeshd stop || return 1
    fi
    station_rc=0
    if [ "${WMESH_WIRED_BOOT:-0}" != 1 ]; then
        restore_station || station_rc=$?
    fi
    each_file restore_one || return 1
    if restore_lan_address; then :; else
        rc=$?
        [ "$rc" != 2 ] || : > "$save_dir/quarantined"
        return "$rc"
    fi
    ip -4 addr flush dev eth1 || return 1
    ip link set eth1 down || return 1
    if [ "$dhcp_changed" = 1 ] || [ "$lan_changed" = 1 ]; then
        if [ -f "$save_dir/dnsmasq.running" ]; then
            /etc/init.d/dnsmasq restart || return 1
        else
            /etc/init.d/dnsmasq stop || return 1
        fi
    fi
    if [ "$role" = root ] && [ "$ap_changed" = 1 ]; then
        /etc/init.d/wmeshd-root-ap restart || return 1
    fi
    if [ "$daemon_changed" = 1 ]; then
        if [ -f "$save_dir/daemon.running" ]; then
            /etc/init.d/wmeshd restart || return 1
        else
            /etc/init.d/wmeshd stop || return 1
        fi
    fi
    if [ "$station_rc" != 0 ]; then
        echo 'dedicated station still needs identity-checked removal' >&2
        [ "$station_rc" != 2 ] || : > "$save_dir/quarantined"
        return "$station_rc"
    fi
    live_state_ok || return 1
    if [ -f "$save_dir/needs-netifd-reconcile" ]; then
        : > "$save_dir/quarantined"
        echo 'live LAN restored; netifd reconciliation requires guarded reboot' >&2
        return 2
    fi
    : > "$save_dir/rolled-back"
    disarm || return 1
    sync
    echo 'rollback_mode=full'
    echo "rollback_role=$role"
}

check_args
case "$action" in
status)
    echo "active=$(cat "$active" 2>/dev/null || :)"
    echo "snapshot=$([ -f "$save_dir/snapshot.ready" ] && echo yes || echo no)"
    echo "rolled_back=$([ -f "$save_dir/rolled-back" ] && echo yes || echo no)"
    ;;
start)
    [ "$(id -u)" = 0 ] || die root_required
    [ "$0" = "$guard" ] && [ -f "$boot_source" ] || die deployed_scripts_required
    [ "$(uci -q get wmesh.global.role)" = "$role" ] || die role_mismatch
    ssh_ok && eth0_ok || die ethernet_management_required
    [ ! -e "$save_dir" ] && [ ! -L "$save_dir" ] &&
        [ ! -e "$active" ] && [ ! -e "$boot_target" ] || die previous_trial_unresolved
    [ ! -e /sys/class/net/wmbhsta1 ] || die dedicated_station_already_exists
    [ -e /sys/class/net/eth1 ] && [ "$(master eth1)" = '' ] || die eth1_not_isolated
    ip -o link show eth1 | grep -q 'state DOWN' || die eth1_not_down
    for required in /etc/config/wmesh /etc/config/network /etc/config/dhcp /etc/config/wireless /usr/sbin/wmeshd /etc/init.d/wmeshd; do
        [ -f "$required" ] || die required_baseline_missing
    done
    [ "$(hash_file /usr/sbin/wmeshd)" = "$candidate21" ] || die candidate21_required
    if [ "$role" = relay ]; then
        [ -e /sys/class/net/wmbhsta0 ] && [ -z "$(master wmbhsta0)" ] || die baseline_station_not_isolated
        [ "$(relay_address_count)" = 1 ] &&
            ip -o -4 addr show dev wmbhsta0 | grep -Fq 'inet 10.98.98.2/30 ' ||
            die baseline_backhaul_address_invalid
    fi
    for config in wmesh network dhcp wireless; do
        [ -z "$(uci changes "$config" 2>/dev/null)" ] || die pending_uci_changes
    done
    [ -z "$(ip -o -4 addr show | grep '10\.99\.99\.' || :)" ] || die isolated_trial_active
    delay=${4:-300}
    case "$delay" in ''|*[!0-9]*) die invalid_delay;; esac
    [ "$delay" -ge 60 ] && [ "$delay" -le 900 ] || die invalid_delay
    mkdir -m 0700 "$save_dir"
    printf '%s\n' "$role" > "$save_dir/role"
    cat /proc/sys/kernel/random/boot_id > "$save_dir/boot-id"
    ifindex eth0 > "$save_dir/eth0.ifindex"
    ifindex eth1 > "$save_dir/eth1.ifindex"
    master eth1 > "$save_dir/eth1.master"
    ip -o -4 addr show > "$save_dir/addresses.before"
    normalized_addrs > "$save_dir/addresses.normalized"
    ip route show > "$save_dir/routes.before"
    [ -e /sys/class/net/br-lan ] || die lan_bridge_missing
    current_lan_cidrs=$(lan_cidrs)
    case "$role:$current_lan_cidrs" in
    root:"10.98.98.1/30
192.168.200.1/24"|relay:192.168.200.1/24) ;;
    *) die unsupported_lan_baseline;;
    esac
    printf '%s\n' "$current_lan_cidrs" > "$save_dir/br-lan.cidrs"
    pidof dnsmasq >/dev/null 2>&1 && : > "$save_dir/dnsmasq.running" || :
    pidof wmeshd >/dev/null 2>&1 && : > "$save_dir/daemon.running" || :
    each_file save_one
    each_file verify_one || die snapshot_failed
    : > "$save_dir/snapshot.ready"
    cp "$boot_source" "$boot_target.new.$$"
    chmod 0755 "$boot_target.new.$$"
    mv -f "$boot_target.new.$$" "$boot_target"
    "$boot_target" enable || die boot_enable_failed
    printf '%s %s\n' "$role" "$save_dir" > "$active.new.$$"
    mv -f "$active.new.$$" "$active"
    sync
    if command -v setsid >/dev/null 2>&1; then detach=setsid
    elif command -v nohup >/dev/null 2>&1; then detach=nohup
    else die detach_missing; fi
    $detach sh "$guard" watch "$role" "$save_dir" "$delay" > "$save_dir/watch.log" 2>&1 </dev/null &
    n=0
    while [ "$n" -lt 5 ]; do
        [ -f "$save_dir/watch.ready" ] && [ -f "$save_dir/watch.pid" ] && break
        sleep 1
        n=$((n + 1))
    done
    [ -f "$save_dir/watch.ready" ] && [ -f "$save_dir/watch.pid" ] || die watchdog_not_ready
    pid=$(cat "$save_dir/watch.pid")
    case "$pid" in ''|*[!0-9]*) die watchdog_pid_invalid;; esac
    kill -0 "$pid" 2>/dev/null || die watchdog_not_running
    echo "guard_armed=yes role=$role trial=$save_dir watchdog_seconds=$delay"
    ;;
register-station)
    [ "$role" = relay ] && snapshot_ok && [ -f "$active" ] || die relay_active_guard_required
    [ -e /sys/class/net/wmbhsta1 ] && [ -z "$(master wmbhsta1)" ] || die station_missing_or_bridged
    [ "$(relay_address_count)" = 1 ] &&
        ip -o -4 addr show dev wmbhsta0 | grep -Fq 'inet 10.98.98.2/30 ' ||
        die duplicate_or_migrated_backhaul_address
    helper=${4:-}; trial=${5:-}
    case "$helper" in /tmp/t2-relay-5g-sta-multiap-guarded*.sh) ;; *) die invalid_station_helper;; esac
    case "$trial" in ''|*[!A-Za-z0-9_-]*) die invalid_station_trial;; esac
    [ -f "$helper" ] && [ ! -L "$helper" ] || die missing_station_helper
    [ ! -e "$save_dir/station.guard" ] || die station_already_registered
    sh "$helper" status | grep -qx "active=$trial" || die station_guard_not_active
    printf '%s %s\n' "$helper" "$trial" > "$save_dir/station.guard"
    hash_file "$helper" > "$save_dir/station.guard.sha256"
    ifindex wmbhsta1 > "$save_dir/station.ifindex"
    echo station_registered=yes
    ;;
watch)
    delay=${4:?watchdog delay required}
    snapshot_ok || die snapshot_invalid
    [ -f "$active" ] && [ "$(cat "$active")" = "$role $save_dir" ] ||
        die active_trial_mismatch
    printf '%s\n' "$$" > "$save_dir/watch.pid"
    : > "$save_dir/watch.ready"
    sync
    elapsed=0
    while [ "$elapsed" -lt "$delay" ] && [ -f "$active" ]; do
        if [ "$role" = relay ] &&
            [ "$(master eth1)" = br-lan ] &&
            [ "$(master wmbhsta1)" = br-lan ]; then
            echo 'dual_uplink_bridge_detected=yes' >&2
            sh "$guard" rollback "$role" "$save_dir"
            exit $?
        fi
        if [ "$role" = relay ] && [ "$(relay_address_count)" -gt 1 ]; then
            echo 'duplicate_backhaul_address_detected=yes' >&2
            sh "$guard" rollback "$role" "$save_dir"
            exit $?
        fi
        sleep 1
        elapsed=$((elapsed + 1))
    done
    while [ -f "$active" ]; do
        if sh "$guard" rollback "$role" "$save_dir"; then exit 0; else rc=$?; fi
        [ "$rc" != 2 ] || exit 2
        sleep 2
    done
    ;;
rollback)
    rollback_once
    ;;
rehearse)
    [ ! -e "$save_dir" ] || die trial_already_exists
    sh "$guard" start "$role" "$save_dir" 60
    sh "$guard" rollback "$role" "$save_dir"
    [ -f "$save_dir/rolled-back" ] && [ ! -e "$active" ] && baseline_ok || die rehearsal_failed
    echo rehearsal_passed=yes
    ;;
*) die usage_start_register-station_rollback_rehearse_status;;
esac
