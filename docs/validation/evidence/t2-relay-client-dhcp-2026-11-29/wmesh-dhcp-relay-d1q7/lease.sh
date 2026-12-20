#!/bin/sh
case "$1" in
bound|renew)
  printf 'ip=%s router=%s serverid=%s interface=%s\n' "$ip" "$router" "$serverid" "$interface" > "$WMESH_DHCP_LEASE_RESULT"
  ip addr add "$ip/24" dev "$interface"
  ip route add default via "$router" dev "$interface"
  ;;
esac
