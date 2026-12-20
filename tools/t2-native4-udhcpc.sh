#!/bin/sh
# Run by test-only udhcpc inside caclient88; preserve address across renewals.
set -eu
set +x
umask 077
state=/tmp/ca-native4
case "$1" in
bound|renew)
 [ "${interface:-}" = cac88 ]
 [ "${ip:-}" = 198.18.88.3 ]
 [ "${subnet:-}" = 255.255.255.248 ]
 [ "${serverid:-}" = 198.18.88.4 ]
 if ! ip -4 addr show dev cac88 | grep -q 'inet 198.18.88.3/29'; then
  ip addr add 198.18.88.3/29 dev cac88
 fi
 printf '%s event=%s address=%s server=%s lease=%s mac=%s\n' \
  "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" "$ip" "$serverid" \
  "${lease:-unknown}" "$(cat /sys/class/net/cac88/address)" >>"$state/dhcp-events.log"
 ;;
deconfig)
 printf '%s event=deconfig\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >>"$state/dhcp-events.log"
 ;;
*) exit 2 ;;
esac
