#!/bin/sh /etc/rc.common
START=14
STOP=10
start() {
    active=/etc/cameshd-rollout.active
    [ -f "$active" ] || return 0
    read -r role token < "$active" || return 1
    if CAMESHD_GUARD_BOOT=1 sh /root/t2-cameshd-rollout-guard.sh boot "$role" "$token"; then return 0; fi
    # Preserve the old executable. Prevent a partially staged new daemon from starting.
    [ ! -e /usr/sbin/cameshd ] || chmod 0644 /usr/sbin/cameshd
    echo 'cameshd boot rollback failed; new executable disabled' >&2
    return 1
}
