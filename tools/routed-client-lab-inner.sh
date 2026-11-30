#!/bin/sh
# Runs only inside a disposable privileged container. Never targets a router.
set -eu
apk add --no-cache iproute2 iputils-ping iptables >/dev/null
mkdir -p /run/netns
for n in root relay client; do ip netns add "$n"; done
ip link add rbh type veth peer name ebh
ip link set rbh netns root
ip link set ebh netns relay
ip link add ecl type veth peer name cl
ip link set ecl netns relay
ip link set cl netns client
ip -n root link add rootlan type dummy
ip -n root addr add 192.168.200.1/24 dev rootlan
ip -n root addr add 10.98.98.1/30 dev rbh
ip -n relay addr add 10.98.98.2/30 dev ebh
ip -n relay addr add 192.168.200.2/24 dev ecl
ip -n client addr add 192.168.200.252/24 dev cl
for n in root relay client; do ip -n "$n" link set lo up; done
ip -n root link set rootlan up
ip -n root link set rbh up
ip -n relay link set ebh up
ip -n relay link set ecl up
ip -n client link set cl up
ip -n client route add default via 192.168.200.2 dev cl
ip netns exec root sysctl -qw net.ipv4.ip_forward=1
ip netns exec relay sysctl -qw net.ipv4.ip_forward=1
ip netns exec relay iptables -P FORWARD DROP
ip netns exec relay iptables -A FORWARD -i ecl -o ebh -s 192.168.200.252/32 -d 10.98.98.1/32 -j REJECT

expect_reply() {
    label=$1
    shift
    "$@" >/tmp/route-ping.log 2>&1 || { echo "FAIL $label"; cat /tmp/route-ping.log; exit 1; }
    echo "PASS $label"
}
expect_no_reply() {
    label=$1
    shift
    if "$@" >/tmp/route-ping.log 2>&1; then
        echo "FAIL unexpected reply $label"; cat /tmp/route-ping.log; exit 1
    fi
    echo "PASS expected loss $label"
}

expect_reply local_relay ip netns exec client ping -I 192.168.200.252 -c 2 -W 1 192.168.200.2
expect_no_reply blocked_by_relay_forward_policy ip netns exec client ping -I 192.168.200.252 -c 2 -W 1 10.98.98.1
ip netns exec relay iptables -nvL FORWARD | grep 'REJECT' | grep -q '192.168.200.252'
ip netns exec relay iptables -F FORWARD
ip netns exec relay iptables -A FORWARD -i ecl -o ebh -s 192.168.200.252/32 -d 10.98.98.1/32 -j ACCEPT
ip netns exec relay iptables -A FORWARD -i ebh -o ecl -s 10.98.98.1/32 -d 192.168.200.252/32 -j ACCEPT
echo 'shared-subnet root return route before host exception:'
ip -n root route get 192.168.200.252 from 10.98.98.1
ip -n root route get 192.168.200.252 from 10.98.98.1 | grep -q 'dev rootlan'
expect_no_reply blocked_by_root_onlink_return ip netns exec client ping -I 192.168.200.252 -c 2 -W 1 10.98.98.1

# A per-client host route can rescue one stable owner but must be withdrawn
# on every roam; it is not a general or autonomous fallback.
ip -n root route add 192.168.200.252/32 via 10.98.98.2 dev rbh
ip -n root route get 192.168.200.252 from 10.98.98.1 | grep -q 'via 10.98.98.2 dev rbh'
expect_reply shared_subnet_exact_host_route ip netns exec client ping -I 192.168.200.252 -c 2 -W 1 10.98.98.1
ip -n root route del 192.168.200.252/32 via 10.98.98.2 dev rbh
expect_no_reply host_route_withdrawn ip netns exec client ping -I 192.168.200.252 -c 2 -W 1 10.98.98.1

# Distinct per-node LANs avoid per-client route churn. This is routed L3,
# not a transparent bridged mesh, and a roam would require address continuity
# machinery or a new DHCP lease.
ip -n relay addr del 192.168.200.2/24 dev ecl
ip -n relay addr add 192.168.201.1/24 dev ecl
ip -n client addr del 192.168.200.252/24 dev cl
ip -n client addr add 192.168.201.2/24 dev cl
ip -n client route replace default via 192.168.201.1 dev cl
ip netns exec relay iptables -F FORWARD
ip netns exec relay iptables -A FORWARD -i ecl -o ebh -s 192.168.201.0/24 -d 10.98.98.1/32 -j ACCEPT
ip netns exec relay iptables -A FORWARD -i ebh -o ecl -s 10.98.98.1/32 -d 192.168.201.0/24 -j ACCEPT
ip -n root route add 192.168.201.0/24 via 10.98.98.2 dev rbh
ip -n root route get 192.168.201.2 from 10.98.98.1 | grep -q 'via 10.98.98.2 dev rbh'
expect_reply distinct_subnet_client_to_root ip netns exec client ping -I 192.168.201.2 -c 3 -W 1 10.98.98.1
expect_reply distinct_subnet_root_to_client ip netns exec root ping -I 10.98.98.1 -c 3 -W 1 192.168.201.2
ip -n root route del 192.168.201.0/24 via 10.98.98.2 dev rbh
expect_no_reply distinct_subnet_route_withdrawn ip netns exec client ping -I 192.168.201.2 -c 2 -W 1 10.98.98.1
echo 'PASS rollback removed root return route'
