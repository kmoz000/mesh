#!/bin/sh /etc/rc.common
START=13
STOP=10
start() {
    active=/etc/cameshd-procd-dummy.active
    [ -f "$active" ] || return 0
    read -r token < "$active" || return 1
    sh /root/t2-procd-dummy-guard.sh boot "$token"
}
