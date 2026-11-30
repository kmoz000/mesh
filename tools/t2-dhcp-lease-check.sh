#!/bin/sh
# Disposable DHCP client attached to br-lan; local watchdog cleans the veth/netns.
set -eu
umask 077
role=${1:-}
case "$role" in root) lan=192.168.200.1; lo=3; hi=126; mac=02:00:00:00:22:38;; relay) lan=192.168.200.2; lo=127; hi=251; mac=02:00:00:00:22:39;; *) exit 2;; esac
ns=wdhcp$role
host=wd${role}0
peer=wd${role}1
state=/tmp/wmesh-dhcp-lease-$role
[ ! -e "$state" ] && [ ! -e "/sys/class/net/$host" ] || exit 2
[ -z "$(ip netns list)" ] || exit 2
ip -o -4 addr show dev br-lan | grep -Fq "inet $lan/24 "
[ "$(uci -q get dhcp.lan.start)" = "$lo" ]
[ "$(uci -q get dhcp.lan.limit)" = "$((hi-lo+1))" ]
mkdir -m 0700 "$state"
cleanup() {
    ip link del "$host" 2>/dev/null || :
    ip netns del "$ns" 2>/dev/null || :
    rm -f "$state/active"
}
trap cleanup EXIT HUP INT TERM
: > "$state/active"
nohup sh -c 'sleep 40; [ ! -e "$1/active" ] || { ip link del "$2" 2>/dev/null; ip netns del "$3" 2>/dev/null; rm -f "$1/active"; }' sh "$state" "$host" "$ns" > "$state/watch.log" 2>&1 </dev/null &
cat > "$state/udhcpc.sh" <<EOF
#!/bin/sh
case "\$1" in bound|renew)
    printf 'event=%s ip=%s router=%s serverid=%s subnet=%s interface=%s\\n' "\$1" "\${ip:-}" "\${router:-}" "\${serverid:-}" "\${subnet:-}" "\${interface:-}" > "$state/lease"
    ;;
esac
EOF
chmod 0700 "$state/udhcpc.sh"
ip netns add "$ns"
ip link add "$host" type veth peer name "$peer"
ip link set "$peer" netns "$ns"
ip link set "$host" master br-lan
ip link set "$host" up
ip -n "$ns" link set lo up
ip -n "$ns" link set "$peer" address "$mac"
ip -n "$ns" link set "$peer" up
ip netns exec "$ns" udhcpc -i "$peer" -n -q -f -t 3 -T 2 -s "$state/udhcpc.sh" > "$state/udhcpc.log" 2>&1
[ -s "$state/lease" ] || exit 1
cat "$state/lease"
ip=$(sed -n 's/.* ip=\([^ ]*\).*/\1/p' "$state/lease")
router=$(sed -n 's/.* router=\([^ ]*\).*/\1/p' "$state/lease")
serverid=$(sed -n 's/.* serverid=\([^ ]*\).*/\1/p' "$state/lease")
octet=${ip##*.}
[ "$octet" -ge "$lo" ] && [ "$octet" -le "$hi" ] && [ "$router" = "$lan" ] && [ "$serverid" = "$lan" ] || exit 1
echo "lease_check=pass role=$role"
cleanup
trap - EXIT HUP INT TERM
[ ! -e "/sys/class/net/$host" ] && [ -z "$(ip netns list)" ] && [ ! -e "$state/active" ] || exit 1
echo "cleanup=pass role=$role"
