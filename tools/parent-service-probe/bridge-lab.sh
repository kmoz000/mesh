#!/bin/sh
# Run the production parent forwarding verifier and service sampler in an isolated bridge.
set -eu
cd "$(dirname "$0")/../.."
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
arch=$(go env GOARCH)
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$lab/measure" ./cmd/wmesh-measure-endpoint
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$lab/backhaul.test" ./internal/backhaul
docker run --rm -i --privileged --platform "linux/$arch" -e CAMESHD_PARENT_BRIDGE_LAB=1 \
	-v "$lab:/test:ro" alpine:3.20 sh -eu <<'LAB'
apk add --no-cache iproute2 >/dev/null
ip netns add peer
ip link add brtest type bridge
for pair in 'airtest ap' 'wiretest wirepeer'; do
	set -- $pair
	ip link add "$1" type veth peer name "$2"
	ip link set "$2" netns peer
	ip link set "$1" master brtest
	ip link set "$1" up
	ip -n peer link set "$2" up
done
ip link set brtest up
ip addr add 192.0.2.2/24 dev brtest
ip -n peer link set lo up
ip netns exec peer sysctl -qw net.ipv4.conf.all.arp_ignore=1
ip -n peer addr add 192.0.2.1/24 dev ap
ip netns exec peer /test/measure -listen 192.0.2.1:8191 -bytes 1048576 &
/test/backhaul.test -test.run '^TestParentBridgePortWithKernel$' -test.v
LAB
