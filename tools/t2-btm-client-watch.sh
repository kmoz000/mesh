#!/bin/sh
# Read-only BSSID/state timeline for a short, isolated AP-initiated BTM trial.
set -eu
out=${1:?output file}
count=${2:-120}
case "$count" in ''|*[!0-9]*) exit 2;; esac
[ "$count" -le 300 ]
printf 'uptime_s,bssid,state\n' > "$out"
i=0
while [ "$i" -lt "$count" ]; do
 if [ -n "${WMESH_BTM_CTRL:-}" ]; then
  status=$(wpa_cli -p "$WMESH_BTM_CTRL" -i csta24 status 2>/dev/null || true)
 else
  status=$(wpa_cli -i csta24 status 2>/dev/null || true)
 fi
 bssid=$(printf '%s\n' "$status" | sed -n 's/^bssid=//p' | head -1)
 state=$(printf '%s\n' "$status" | sed -n 's/^wpa_state=//p' | head -1)
 printf '%s,%s,%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$bssid" "$state" >> "$out"
 usleep 100000
 i=$((i+1))
done
