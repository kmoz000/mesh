#!/bin/sh
set -eu
apk add --no-cache iproute2 iputils-ping >/dev/null
mkdir -p /run/netns
ip netns add root
ip netns add agent
ip link add rm0 type veth peer name mld0
ip link set rm0 netns root
ip link set mld0 netns agent
ip link add rs0 type veth peer name sta0
ip link set rs0 netns root
ip link set sta0 netns agent
ip -n root link add br-root type bridge
ip -n root link set rm0 master br-root
ip -n root link set rs0 master br-root
ip -n root link set rm0 up
ip -n root link set rs0 up
ip -n root link set br-root up
ip -n root addr add 10.98.98.1/30 dev br-root
ip -n agent link set mld0 up
ip -n agent link set sta0 up
ip -n agent addr add 10.98.98.2/30 dev mld0
ip -n agent route add default via 10.98.98.1 dev mld0 metric 100

echo 'CASE initial MLO interface forwards routed traffic'
ip netns exec agent ping -c 2 -W 1 10.98.98.1
ip -n root link set rm0 down
echo 'CASE MLO carrier lost; route moves to already available single station'
ip netns exec agent /routefailover-lab -target sta0
ip -n agent -4 addr show dev mld0
ip -n agent -4 addr show dev sta0
ip -n agent -4 route show default
if ip -n agent -4 addr show dev mld0 | grep -q 'inet 10.98.98.2/'; then
    echo 'FAIL: MLO retained the moved address' >&2; exit 1
fi
ip -n agent -4 addr show dev sta0 | grep -q 'inet 10.98.98.2/30'
ip -n agent -4 route show default | grep -q 'dev sta0'
ip netns exec agent ping -c 2 -W 1 10.98.98.1

echo 'CASE MLO carrier returns; route and address move back'
ip -n root link set rm0 up
ip netns exec agent /routefailover-lab -target mld0
ip -n agent -4 addr show dev mld0
ip -n agent -4 addr show dev sta0
ip -n agent -4 route show default
ip -n agent -4 addr show dev mld0 | grep -q 'inet 10.98.98.2/30'
if ip -n agent -4 addr show dev sta0 | grep -q 'inet 10.98.98.2/'; then
    echo 'FAIL: single station retained the moved address' >&2; exit 1
fi
ip -n agent -4 route show default | grep -q 'dev mld0'
ip netns exec agent ping -c 2 -W 1 10.98.98.1
echo 'PASS routed backhaul address and default route were exclusive at both transitions'

echo 'CASE spare Ethernet default is preferred while backhaul address moves'
ip netns add internet
ip link add ie0 type veth peer name ea0
ip link set ie0 netns internet
ip link set ea0 netns agent
ip -n agent link set ea0 name eth0
ip -n internet addr add 192.168.24.1/24 dev ie0
ip -n internet link set ie0 up
ip -n agent addr add 192.168.24.252/24 dev eth0
ip -n agent link set eth0 up
ip -n agent route add default via 192.168.24.1 dev eth0 metric 0
ip -n agent route del default via 10.98.98.1 dev mld0 metric 100
ip netns exec agent /routefailover-lab -target mld0
ip -n root link set rm0 down
ip netns exec agent /routefailover-lab -target sta0
ip -n agent -4 addr show dev sta0 | grep -q 'inet 10.98.98.2/30'
if ip -n agent -4 addr show dev mld0 | grep -q 'inet 10.98.98.2/'; then
    echo 'FAIL: spare-uplink handoff left a duplicate backhaul address' >&2; exit 1
fi
test "$(ip -n agent -4 route show default | grep -c '^default')" = 1
ip -n agent -4 route show default | grep -q 'via 192.168.24.1 dev eth0'
ip netns exec agent ping -c 2 -W 1 192.168.24.1
ip netns exec agent ping -c 2 -W 1 10.98.98.1

echo 'CASE Ethernet default disappears; backhaul default is installed'
ip -n agent route del default via 192.168.24.1 dev eth0 metric 0
ip netns exec agent /routefailover-lab -target sta0
ip -n agent -4 route show default | grep -q 'via 10.98.98.1 dev sta0 metric 100'
ip netns exec agent ping -c 2 -W 1 10.98.98.1

echo 'CASE Ethernet returns while managed backhaul default moves to MLO'
ip -n agent route add default via 192.168.24.1 dev eth0 metric 0
ip -n root link set rm0 up
ip netns exec agent /routefailover-lab -target mld0
ip -n agent -4 route show default
ip -n agent -4 route show default | grep -q 'via 192.168.24.1 dev eth0'
ip -n agent -4 route show default | grep -q 'via 10.98.98.1 dev mld0 metric 100'
ip netns exec agent ping -c 2 -W 1 192.168.24.1
ip netns exec agent ping -c 2 -W 1 10.98.98.1
echo 'PASS spare Ethernet default stayed preferred; address and backhaul route followed the selected radio'

echo 'CASE changed single-link interface refuses stale address owner'
ip -n agent route del default via 10.98.98.1 dev mld0 metric 100
ip -n agent addr del 10.98.98.2/30 dev mld0
ip -n agent addr add 10.98.98.2/32 dev sta0
ip link add rs1 type veth peer name sta1
ip link set sta1 netns agent
ip -n agent link set sta1 up
if ip netns exec agent /routefailover-lab -single sta1 -target sta1; then
    echo 'FAIL: changed configuration accepted address still owned by sta0' >&2; exit 1
fi
ip -n agent -4 addr show dev sta0 | grep -q 'inet 10.98.98.2/32'
if ip -n agent -4 addr show dev sta1 | grep -q 'inet 10.98.98.2/'; then
    echo 'FAIL: changed configuration created duplicate address on sta1' >&2; exit 1
fi
echo 'PASS stale fallback retained its address; new fallback received no duplicate'

sh /host-lab.sh /routefailover-lab
