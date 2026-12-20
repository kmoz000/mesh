#!/bin/sh
# Exercise Linux address/route ownership in private namespaces; no radio required.
set -eu
runner=${1:?usage: routefailover-service-host-lab.sh /absolute/path/to/routefailover-lab}
case "$runner" in /*) ;; *) exit 2 ;; esac
test -x "$runner"
client="ca-rh-sta-$$"
peer="ca-rh-root-$$"
created_client=0
created_peer=0
cleanup() {
    if [ "$created_peer" = 1 ]; then ip netns del "$peer"; fi
    if [ "$created_client" = 1 ]; then ip netns del "$client"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
ip netns add "$client"
created_client=1
ip netns add "$peer"
created_peer=1
c() { ip netns exec "$client" "$@"; }
p() { ip netns exec "$peer" "$@"; }
for nic in mld0 sta0 mgmt0; do
    p ip link add "p-$nic" type veth peer name "$nic"
    p ip link set "$nic" netns "$client"
    p ip link set "p-$nic" up
    c ip link set "$nic" up
done
p ip link set lo up
p ip link add br0 type bridge
p ip link set p-mld0 master br0
p ip link set p-sta0 master br0
p ip link set br0 up
p ip addr add 10.98.98.1/30 dev br0
p ip addr add 198.18.88.1/32 dev lo
p ip addr add 192.0.2.1/30 dev p-mgmt0
c ip addr add 192.0.2.2/30 dev mgmt0
c ip route add default via 192.0.2.1 dev mgmt0
# Preprovision both independent probe sources, as the normal agent needs for
# fallback and automatic return. Each has its own table and reachable next hop.
for binding in 'mld0 81 211' 'sta0 82 212'; do
    set -- $binding
    p ip addr add "198.18.$2.1/30" dev br0
    c ip addr add "198.18.$2.2/30" dev "$1"
    c ip rule add from "198.18.$2.2/32" priority "$3" table "$3"
    c ip route add "198.18.$2.0/30" dev "$1" table "$3"
    c ip route add 198.18.88.1/32 via "198.18.$2.1" dev "$1" table "$3"
done
baseline=$(c ip -4 route show default)
proof_mlo=$(c ip -4 route show table 211)
proof_single=$(c ip -4 route show table 212)
c ip addr add 10.98.98.2/30 dev mld0
c ip route add 198.18.88.1/32 via 10.98.98.1 dev mld0 metric 100
for nic in mld0 sta0 mld0; do
    if [ "$nic" = sta0 ]; then p ip link set p-mld0 down; else p ip link set p-mld0 up; fi
    c "$runner" -target "$nic" -service-host 198.18.88.1
    test "$(c ip -4 route show default)" = "$baseline"
    c ip -4 route get 198.18.88.1 from 10.98.98.2 | grep -q "dev $nic "
    c ping -q -I 10.98.98.2 -c 2 -W 1 198.18.88.1
    test "$(c ip -4 route show table 211 | sed 's/ linkdown//g')" = "$(echo "$proof_mlo" | sed 's/ linkdown//g')"
    test "$(c ip -4 route show table 212)" = "$proof_single"
    if [ "$nic" = mld0 ]; then c ping -q -I 198.18.81.2 -c 1 -W 1 198.18.88.1; fi
    c ping -q -I 198.18.82.2 -c 1 -W 1 198.18.88.1
    c ping -q -I 192.0.2.2 -c 1 -W 1 192.0.2.1
done
# An additional route via the moving address's own subnet must survive refusal.
c ip route add 198.18.99.1/32 via 10.98.98.1 dev mld0
if c "$runner" -target sta0 -service-host 198.18.88.1; then
    echo 'unexpectedly moved an address required by another route' >&2
    exit 1
fi
c ip -4 addr show dev mld0 | grep -q 'inet 10.98.98.2/30'
c ip -4 route show exact 198.18.99.1/32 | grep -q 'via 10.98.98.1 dev mld0'
c ip route del 198.18.99.1/32 via 10.98.98.1 dev mld0
# A lower-metric competing route for the very same destination cannot be adopted.
c ip route add 198.18.88.1/32 via 192.0.2.1 dev mgmt0 metric 10
if c "$runner" -target sta0 -service-host 198.18.88.1; then
    echo 'unexpectedly moved an ambiguously owned service path' >&2
    exit 1
fi
c ip -4 addr show dev mld0 | grep -q 'inet 10.98.98.2/30'
test "$(c ip -4 route show default)" = "$baseline"
test "$(c ip -4 route show exact 198.18.88.1/32 | wc -l)" -eq 2
echo 'PASS service /32 migrated in both directions, management default preserved, competing route rejected'
