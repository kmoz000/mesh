#!/bin/sh
# Disposable OpenWrt ARM64 VM rehearsal for the candidate21 wired/client guard.
# Never run this on a physical router.
set -eu

lab=/root/wmeshd-wired-client-v2-vm
guard=/root/t2-wired-client-guard-v2.sh
backup=$lab/backup

save_path() {
    path=$1
    name=$(printf '%s' "$path" | tr / _)
    if [ -e "$path" ]; then cp -p "$path" "$backup/$name"; else : > "$backup/$name.absent"; fi
}
restore_path() {
    path=$1
    name=$(printf '%s' "$path" | tr / _)
    if [ -f "$backup/$name.absent" ]; then rm -f "$path"; else cp -p "$backup/$name" "$path"; fi
}
paths='/etc/config/wmesh /etc/config/network /etc/config/dhcp /etc/config/wireless /etc/init.d/network /etc/init.d/dnsmasq /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap /usr/sbin/wmeshd'
cleanup() {
    for path in $paths; do restore_path "$path"; done
    rm -f /root/t2-wired-client-guard-v2.sh /root/t2-wired-client-boot-v2.sh /etc/wmeshd-wired-client-v2.active /etc/init.d/wmeshd-wired-client-v2-rollback
    rm -f /etc/rc.d/S14wmeshd-wired-client-v2-rollback
    rm -rf /root/wmeshd-wired-client-v2-rootrehearse /root/wmeshd-wired-client-v2-rootbridge /root/wmeshd-wired-client-v2-rootlan /root/wmeshd-wired-client-v2-rootforeign /root/wmeshd-wired-client-v2-rootmissing /root/wmeshd-wired-client-v2-relayrehearse /root/wmeshd-wired-client-v2-relaybridge /root/wmeshd-wired-client-v2-relayloop /root/wmeshd-wired-client-v2-relaydup /root/wmeshd-wired-client-v2-relayboot /root/wmeshd-wired-client-v2-relayunowned /root/wmeshd-wired-client-v2-roottimer
    rm -f /tmp/t2-relay-5g-sta-multiap-guarded-test.sh
    rm -f /tmp/wmeshd-wired-client-service-calls
    rm -rf "$lab"
}

inside() {
    mount -t sysfs sysfs /sys
    ip link add eth0 type veth peer name eth0p
    ip link set eth0p up
    ip link set eth0 up
    ip addr add 192.168.24.250/24 dev eth0
    ip route add default dev eth0
    ip link add eth1 type veth peer name eth1p
    ip link set eth1p up
    ip link add wmbhsta0 type veth peer name stabase
    ip link set stabase up
    ip link set wmbhsta0 up
    ip addr add 10.98.98.2/30 dev wmbhsta0
    brctl addbr br-lan
    ip link add ap0 type veth peer name appeer
    ip link set ap0 master br-lan
    ip link set appeer up
    ip link set ap0 up
    ip link set br-lan up
    ip addr add 192.168.200.1/24 dev br-lan
    ip addr add 10.98.98.1/30 dev br-lan
    export SSH_CONNECTION='192.168.24.252 54321 192.168.24.250 22'

    rootrehearse=/root/wmeshd-wired-client-v2-rootrehearse
    rehearsal_output=$(sh "$guard" rehearse root "$rootrehearse")
    printf '%s\n' "$rehearsal_output" | grep -qx rehearsal_passed=yes
    printf '%s\n' "$rehearsal_output" | grep -qx rollback_mode=noop
    [ ! -e /etc/wmeshd-wired-client-v2.active ]
    [ -f "$rootrehearse/rolled-back" ]
    [ ! -e /etc/init.d/wmeshd-wired-client-v2-rollback ]
    [ ! -e /etc/rc.d/S14wmeshd-wired-client-v2-rollback ]
    [ ! -e "$rootrehearse/watch.pid" ]
    [ ! -s /tmp/wmeshd-wired-client-service-calls ]
    echo 'PASS root no-client rehearsal disarmed timer+boot hook without network/service calls'

    rootbridge=/root/wmeshd-wired-client-v2-rootbridge
    sh "$guard" start root "$rootbridge" 60 | grep -q guard_armed=yes
    ip link set eth1 master br-lan
    ip link set eth1 up
    uci set wmesh.global.root_fallback_ap_multi_ap=1
    uci commit wmesh
    sh "$guard" rollback root "$rootbridge" | grep -qx rollback_role=root
    [ -z "$(readlink /sys/class/net/eth1/master 2>/dev/null || :)" ]
    [ ! -e /etc/wmeshd-wired-client-v2.active ]
    ! grep -q '^network ' /tmp/wmeshd-wired-client-service-calls
    grep -qx 'wmeshd-root-ap restart' /tmp/wmeshd-wired-client-service-calls
    echo 'PASS root bridge/UCI mutation rolled back with no network reload'

    : > /tmp/wmeshd-wired-client-service-calls
    rootlan=/root/wmeshd-wired-client-v2-rootlan
    sh "$guard" start root "$rootlan" 60 | grep -q guard_armed=yes
    ip -4 addr del 192.168.200.1/24 dev br-lan
    ip -4 addr add 192.168.200.2/24 dev br-lan
    uci set network.lan.ipaddr=192.168.200.2
    uci commit network
    if sh "$guard" rollback root "$rootlan"; then
        echo 'FAIL netifd state was declared reconciled without reboot' >&2
        exit 1
    else
        [ "$?" = 2 ]
    fi
    [ -f "$rootlan/needs-netifd-reconcile" ] && [ -f "$rootlan/quarantined" ]
    [ -f /etc/wmeshd-wired-client-v2.active ]
    ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.1/24 '
    ip -o -4 addr show dev br-lan | grep -Fq 'inet 10.98.98.1/30 '
    ! ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.2/24 '
    [ "$(sha256sum /etc/config/network | awk '{print $1}')" = "$(cat "$rootlan/network.sha256")" ]
    ! grep -q '^network ' /tmp/wmeshd-wired-client-service-calls
    ! grep -q '^wmeshd-root-ap ' /tmp/wmeshd-wired-client-service-calls
    printf '%s\n' simulated_previous_boot > "$rootlan/boot-id"
    WMESH_WIRED_BOOT=1 sh "$guard" rollback root "$rootlan" | grep -qx rollback_role=root
    [ ! -f /etc/wmeshd-wired-client-v2.active ]
    echo 'PASS root LAN restored without global reload; netifd uncertainty quarantined until boot'

    rootforeign=/root/wmeshd-wired-client-v2-rootforeign
    sh "$guard" start root "$rootforeign" 60 | grep -q guard_armed=yes
    ip addr add 192.168.200.77/24 dev br-lan
    if sh "$guard" rollback root "$rootforeign"; then
        echo 'FAIL foreign LAN address silently flushed' >&2
        exit 1
    else
        [ "$?" = 2 ]
    fi
    [ -f "$rootforeign/quarantined" ] && [ -f /etc/wmeshd-wired-client-v2.active ]
    ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.77/24 '
    ip addr del 192.168.200.77/24 dev br-lan
    sh "$guard" rollback root "$rootforeign" | grep -qx rollback_role=root
    echo 'PASS unknown LAN address quarantined without deletion'

    rootmissing=/root/wmeshd-wired-client-v2-rootmissing
    sh "$guard" start root "$rootmissing" 60 | grep -q guard_armed=yes
    ip addr del 10.98.98.1/30 dev br-lan
    if sh "$guard" rollback root "$rootmissing" >/dev/null 2>&1; then
        echo 'FAIL missing root backhaul address was silently accepted' >&2
        exit 1
    else
        [ "$?" = 2 ]
    fi
    [ -f "$rootmissing/quarantined" ] && [ -f /etc/wmeshd-wired-client-v2.active ]
    ip addr add 10.98.98.1/30 dev br-lan
    sh "$guard" rollback root "$rootmissing" | grep -qx rollback_role=root
    echo 'PASS missing root backhaul address quarantined until restored'

    ip addr del 10.98.98.1/30 dev br-lan

    uci set wmesh.global.role=relay
    uci commit wmesh
    export SSH_CONNECTION='192.168.24.250 54322 192.168.24.252 22'
    # The VM bridge route's linkdown flag settles after the prior detach.
    sleep 2
    : > /tmp/wmeshd-wired-client-service-calls
    relayrehearse=/root/wmeshd-wired-client-v2-relayrehearse
    rehearsal_output=$(sh "$guard" rehearse relay "$relayrehearse")
    printf '%s\n' "$rehearsal_output" | grep -qx rehearsal_passed=yes
    printf '%s\n' "$rehearsal_output" | grep -qx rollback_mode=noop
    [ ! -e /etc/wmeshd-wired-client-v2.active ]
    [ -f "$relayrehearse/rolled-back" ]
    [ ! -e /etc/init.d/wmeshd-wired-client-v2-rollback ]
    [ ! -e /etc/rc.d/S14wmeshd-wired-client-v2-rollback ]
    [ ! -e "$relayrehearse/watch.pid" ]
    [ ! -s /tmp/wmeshd-wired-client-service-calls ]
    echo 'PASS relay no-client rehearsal disarmed timer+boot hook without network/service calls'

    relaybridge=/root/wmeshd-wired-client-v2-relaybridge
    sh "$guard" start relay "$relaybridge" 60 | grep -q guard_armed=yes
    ip link add wmbhsta1 type veth peer name stapeer
    helper=/tmp/t2-relay-5g-sta-multiap-guarded-test.sh
    cat > "$helper" <<'HELPER'
#!/bin/sh
case "$1" in
status) echo active=vmsta ;;
stop) [ "$2" = vmsta ] && ip link del wmbhsta1 ;;
*) exit 2 ;;
esac
HELPER
    chmod 0700 "$helper"
    sh "$guard" register-station relay "$relaybridge" "$helper" vmsta | grep -qx station_registered=yes
    ip link set wmbhsta1 master br-lan
    ip link set wmbhsta1 up
    uci set wmesh.global.uplink_failover=1
    uci commit wmesh
    sh "$guard" rollback relay "$relaybridge" | grep -qx rollback_role=relay
    [ ! -e /sys/class/net/wmbhsta1 ]
    [ -z "$(readlink /sys/class/net/eth1/master 2>/dev/null || :)" ]
    [ ! -e /etc/wmeshd-wired-client-v2.active ]
    echo 'PASS relay rollback removed owned wmbhsta1 and detached both uplinks'

    relayloop=/root/wmeshd-wired-client-v2-relayloop
    sh "$guard" start relay "$relayloop" 60 | grep -q guard_armed=yes
    ip link add wmbhsta1 type veth peer name looppeer
    sh "$guard" register-station relay "$relayloop" "$helper" vmsta | grep -qx station_registered=yes
    ip link set eth1 master br-lan
    ip link set wmbhsta1 master br-lan
    n=0
    while [ ! -f "$relayloop/rolled-back" ]; do
        n=$((n + 1))
        [ "$n" -lt 10 ] || { echo 'FAIL dual-uplink rollback deadline' >&2; exit 1; }
        sleep 1
    done
    [ ! -e /sys/class/net/wmbhsta1 ]
    [ -z "$(readlink /sys/class/net/eth1/master 2>/dev/null || :)" ]
    echo 'PASS simultaneous relay uplinks triggered immediate local rollback'

    relaydup=/root/wmeshd-wired-client-v2-relaydup
    sh "$guard" start relay "$relaydup" 60 | grep -q guard_armed=yes
    ip addr add 10.98.98.2/30 dev eth1
    n=0
    while [ ! -f "$relaydup/rolled-back" ]; do
        n=$((n + 1))
        [ "$n" -lt 10 ] || { echo 'FAIL duplicate-address rollback deadline' >&2; exit 1; }
        sleep 1
    done
    [ "$(ip -o -4 addr show | grep -Fc 'inet 10.98.98.2/30 ' || :)" = 1 ]
    [ -z "$(ip -o -4 addr show dev eth1 | grep '10\.98\.98\.2' || :)" ]
    echo 'PASS duplicate backhaul address triggered immediate local rollback'

    relayboot=/root/wmeshd-wired-client-v2-relayboot
    sh "$guard" start relay "$relayboot" 60 | grep -q guard_armed=yes
    ip link set eth1 master br-lan
    uci set wmesh.global.uplink_failover=1
    uci commit wmesh
    printf '%s\n' simulated_previous_boot > "$relayboot/boot-id"
    WMESH_WIRED_BOOT=1 sh "$guard" rollback relay "$relayboot" | grep -qx rollback_role=relay
    [ ! -e /etc/wmeshd-wired-client-v2.active ]
    [ "$(readlink /sys/class/net/eth1/master 2>/dev/null | sed 's@.*/@@')" = br-lan ]
    ip link set eth1 nomaster
    [ "$(sha256sum /etc/config/wmesh | awk '{print $1}')" = "$(cat "$relayboot/wmesh.sha256")" ]
    echo 'PASS simulated early-boot restore recovered config and disarmed hook'

    relayunowned=/root/wmeshd-wired-client-v2-relayunowned
    sh "$guard" start relay "$relayunowned" 60 | grep -q guard_armed=yes
    ip link add wmbhsta1 type veth peer name unownedp
    ip link set wmbhsta1 master br-lan
    if sh "$guard" rollback relay "$relayunowned" >/dev/null 2>&1; then
        echo 'FAIL unregistered station was silently removed' >&2
        exit 1
    else
        rc=$?
    fi
    [ "$rc" = 2 ] && [ -f "$relayunowned/quarantined" ] &&
        [ -f /etc/wmeshd-wired-client-v2.active ]
    [ -z "$(readlink /sys/class/net/wmbhsta1/master 2>/dev/null || :)" ]
    ip link del wmbhsta1
    sh "$guard" rollback relay "$relayunowned" | grep -qx rollback_role=relay
    echo 'PASS unknown station quarantined and detached; manual removal allowed recovery'

    export SSH_CONNECTION='192.168.24.252 54321 192.168.24.250 22'
    uci set wmesh.global.role=root
    uci commit wmesh
    ip addr add 10.98.98.1/30 dev br-lan
    if [ "${WMESH_VM_SKIP_TIMER:-0}" != 1 ]; then
        timer=/root/wmeshd-wired-client-v2-roottimer
        sh "$guard" start root "$timer" 60 | grep -q guard_armed=yes
        ip link set eth1 master br-lan
        uci set wmesh.global.root_fallback_ap_multi_ap=1
        uci commit wmesh
        n=0
        while [ ! -f "$timer/rolled-back" ]; do
            n=$((n + 1))
            [ "$n" -lt 75 ] || { echo 'FAIL timer rollback deadline' >&2; exit 1; }
            sleep 1
        done
        [ ! -e /etc/wmeshd-wired-client-v2.active ]
        [ -z "$(readlink /sys/class/net/eth1/master 2>/dev/null || :)" ]
        [ "$(sha256sum /etc/config/wmesh | awk '{print $1}')" = "$(cat "$timer/wmesh.sha256")" ]
        echo 'PASS abandoned trial restored by detached router-local timer'
    fi
}

case "${1:-}" in
run)
    [ -f /etc/openwrt_release ] && [ "$(uname -m)" = aarch64 ] || exit 2
    [ -d "$lab" ] && [ ! -e "$backup" ] || exit 2
    mkdir -m 0700 -p "$backup" /usr/libexec
    for path in $paths; do save_path "$path"; done
    trap cleanup EXIT HUP INT TERM
    cp "$lab/guard.sh" "$guard"
    cp "$lab/boot.sh" /root/t2-wired-client-boot-v2.sh
    cp "$lab/candidate21" /usr/sbin/wmeshd
    chmod 0755 "$guard" /root/t2-wired-client-boot-v2.sh /usr/sbin/wmeshd
    printf "config wmesh 'global'\n\toption role 'root'\n" > /etc/config/wmesh
    for service in /etc/init.d/network /etc/init.d/dnsmasq /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap; do
        printf '#!/bin/sh\nprintf "%%s %%s\\n" "${0##*/}" "${1:-}" >> /tmp/wmeshd-wired-client-service-calls\nexit 0\n' > "$service"
        chmod 0755 "$service"
    done
    printf '#!/bin/sh\nexit 0\n' > /usr/libexec/wmeshd-root-ap
    chmod 0755 /usr/libexec/wmeshd-root-ap
    unshare -n -m sh "$0" inside
    ;;
inside) inside ;;
*) echo 'usage: vm-inner run|inside' >&2; exit 2 ;;
esac
