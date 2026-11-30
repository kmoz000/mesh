#!/bin/sh
# Read-only 2 s per-peer snapshots during a guarded, admitted csta6 role.
set -eu
umask 077
s=/tmp/ca-client6-vif
n=csta6
ap=02:03:7f:12:dd:df
expected=${1:?expected csta6 ifindex}
duration=${2:-80}
case "$expected:$duration" in *[!0-9:]*|'':*) exit 2;; esac
[ "$duration" -le 100 ] || exit 2
up() { awk '{print int($1)}' /proc/uptime; }
due=$(( $(up) + duration ))
sample=0
while [ "$(up)" -lt "$due" ] && [ -f "$s/active" ] &&
      [ "$(cat /sys/class/net/$n/ifindex 2>/dev/null)" = "$expected" ]; do
    printf 'sample=%s uptime=' "$sample"
    cat /proc/uptime
    iw dev "$n" station get "$ap" 2>&1 | grep -Ei 'Station |rx bytes|tx bytes|tx retries|tx failed|signal:|signal avg:|tx bitrate:|rx bitrate:|expected throughput:' || :
    sample=$((sample+1))
    sleep 2
done
printf 'samples=%s stop_uptime=%s\n' "$sample" "$(up)"
