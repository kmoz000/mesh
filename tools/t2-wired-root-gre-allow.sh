#!/bin/sh
# Bounded protocol 47 allowance for the two verified backhaul endpoints.
set -eu
cd /tmp/camesh-wired-root90
rule() {
    iptables "$1" INPUT -i br-lan -s 10.98.98.2 -d 10.98.98.1 -p 47 -m comment --comment camesh-root90-outer-gre -j ACCEPT
}
restore(){
    exec 9>state/gre-lock
    flock -x 9
    if rule -C >/dev/null 2>&1; then rule -D; fi
    if rule -C >/dev/null 2>&1; then exit 1; fi
    : > state/gre-restored
}
case "$1" in
watch)
    echo "$$" > state/gre-ready
    while [ ! -e state/restored ] && [ ! -e state/gre-restored ] && [ "$(cut -d. -f1 /proc/uptime)" -lt "$(cat state/deadline)" ]; do sleep 1; done
    restore;;
start)
    [ -e state/active ] && [ ! -e state/restored ] && [ ! -e state/gre-ready ] || exit 2
    [ "$(cat /sys/class/net/cag90/ifindex)" = "$(cat state/cag90.index)" ]
    if rule -C >/dev/null 2>&1; then exit 2; fi
    nohup sh "$0" watch </dev/null >state/gre-watch.log 2>&1 &
    p=$!; i=0
    until [ -f state/gre-ready ] && [ "$(cat state/gre-ready)" = "$p" ] && kill -0 "$p"; do i=$((i+1)); [ "$i" -lt 4 ]; sleep 1; done
    [ "$(cut -d. -f1 /proc/uptime)" -lt "$(( $(cat state/deadline)-5 ))" ]
    rule -I
    rule -C
    echo "temporary_gre=active deadline=$(cat state/deadline)";;
restore) restore;;
*) exit 2;;
esac
