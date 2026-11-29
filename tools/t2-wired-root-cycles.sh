#!/bin/sh
# Run ten root-only logical Ethernet faults. The base carrier stays up.
set -eu
root=/tmp/camesh-wired-root90
cd "$root"
mark(){
    printf '%s %s %s %s %s %s %s %s %s\n' "$1" "$2" "$(cut -d' ' -f1 /proc/uptime)" "$(wc -l < eth0.4091.syn)" "$(wc -l < cag90.syn)" "$(cat /sys/class/net/eth0/carrier)" "$(cat /sys/class/net/eth0.4091/carrier)" "$(cat /sys/class/net/cag90/statistics/rx_packets)" "$(cat /sys/class/net/cag90/statistics/tx_packets)"
}
[ -e state/active ] && [ ! -e state/restored ] || exit 2
[ "$(cat state/deadline)" -gt "$(( $(cut -d. -f1 /proc/uptime) + 65 ))" ]
[ -s eth0.4091.syn ] && [ -s cag90.syn ] || exit 2
i=1
while [ "$i" -le 10 ]; do
    sh "$root/guard" fault
    mark "$i" down
    sleep 2
    mark "$i" down_end
    sh "$root/guard" return
    mark "$i" up
    sleep 3
    mark "$i" up_end
    i=$((i+1))
done
