#!/bin/sh
set -eu
ns=wmesh-dhcp-trial
hostif=wmtrialh
peerif=wmtrialp
out=/root/wmesh-lan-nov29f/dhcp-client.txt
cleanup() {
  ip link del "$hostif" 2>/dev/null || :
  ip netns del "$ns" 2>/dev/null || :
}
cleanup
(
  sleep 25
  cleanup
) >/dev/null 2>&1 &
watch=$!
trap 'cleanup; kill "$watch" 2>/dev/null || :' EXIT HUP INT TERM
ip netns add "$ns"
ip link add "$hostif" type veth peer name "$peerif"
ip link set "$peerif" netns "$ns"
ip link set "$hostif" master br-lan
ip link set "$hostif" up
ip netns exec "$ns" ip link set lo up
ip netns exec "$ns" ip link set "$peerif" up
cat > /tmp/wmesh-dhcp-trial-hook.sh <<'HOOK'
#!/bin/sh
if [ "$1" = bound ] || [ "$1" = renew ]; then
  {
    printf 'event=%s\n' "$1"
    printf 'ip=%s\n' "${ip:-}"
    printf 'router=%s\n' "${router:-}"
    printf 'serverid=%s\n' "${serverid:-}"
    printf 'subnet=%s\n' "${subnet:-}"
    printf 'dns=%s\n' "${dns:-}"
  } > /root/wmesh-lan-nov29f/dhcp-client.txt
fi
HOOK
chmod 0700 /tmp/wmesh-dhcp-trial-hook.sh
ip netns exec "$ns" udhcpc -n -q -i "$peerif" -s /tmp/wmesh-dhcp-trial-hook.sh -t 3 -T 2 -f
cat "$out"
rm -f /tmp/wmesh-dhcp-trial-hook.sh
