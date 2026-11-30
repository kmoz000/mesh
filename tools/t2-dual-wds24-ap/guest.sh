#!/bin/sh
# Disposable OpenWrt guest. Pass the production guard and built ARM64 holder.
# CSA and hostapd stand-ins let us exercise the real bridge and watchdog logic.
set -eu
umask 077
src=$1
holder=$2
leaf=0
case "${3:-single}" in
single) D=/tmp/camesh-dual-wds24-ap; bands=2g;;
split-leaf) D=/tmp/camesh-split-wds-ap; bands="2g 5g"; leaf=1;;
split) D=/tmp/camesh-split-wds-ap; bands="2g 5g";;
*) exit 2;;
esac
N=test-wds24-guard
[ ! -e "$D" ] && ! ip netns list | grep -qx "$N"
mkdir -m 700 "$D"
[ "$leaf" = 0 ] || printf '1\n' >"$D/front-service"
ip netns add "$N"
ns(){ ip netns exec "$N" "$@"; }
trap 'touch "$D/stop"; for pid in $(ip netns pids "$N"); do kill "$pid" 2>/dev/null || :; done; ip netns del "$N"; rm -rf "$D"' EXIT
cp "$src" "$D/source"
cp "$holder" "$D/hold"
cat >"$D/guard" <<'MOCK'
#!/bin/sh
DUAL_WDS_TEST_SOURCE_ONLY=1
. "${0%/*}/source"
csa=$stage/fake-csa
csa5=$stage/fake-csa5
csa_live(){ [ ! -f "$stage/fake-stock-client" ]; }
case "$1" in start) start;; watch|backup) echo "$$" >"$s/$1.pid"; watch "$1";; *) exit 1;; esac
MOCK
cat >"$D/wmeshd-root-ap" <<'MOCK'
#!/bin/sh
dir=${0%/*}; band=$WMESH_ROOT_AP_BAND
case "$band:$WMESH_ROOT_AP_RADIO:$WMESH_ROOT_AP_WIDTH_MHZ:$WMESH_ROOT_AP_CHANNEL:$WMESH_ROOT_AP_CENTER" in
2g:wifi0:20:2:2|5g:wifi1:80:149:155) :;; *) exit 1;; esac
[ "$WMESH_ROOT_AP_WDS:$WMESH_ROOT_AP_MULTI_AP:$WMESH_ROOT_AP_MANAGE_ADDRESS" = 1:1:0 ] || exit 1
vif=wmtest${band}
ip link add "$vif" type veth peer name "wmpeer${band}" && ip link set "$vif" master "$WMESH_ROOT_AP_BRIDGE" || exit 1
trap 'ip link del "$vif"; touch "$dir/helper-stopped-$band"; exit 0' TERM HUP INT
touch "$dir/helper-running-$band"
while :; do sleep 1; done
MOCK
: >"$D/cameshd"
chmod 700 "$D/hold" "$D/guard" "$D/cameshd" "$D/wmeshd-root-ap"
head -c 32 /dev/urandom | hexdump -ve '1/1 "%02x"' >"$D/sae"
mkdir "$D/fake-csa" "$D/fake-csa5"
for reason in stock-client crashed-watch-deadline; do
	seconds=39
	if [ "$leaf" = 1 ] && [ "$reason" = stock-client ]; then seconds=130; fi
	echo $(( $(awk '{print int($1)}' /proc/uptime)+seconds )) >"$D/fake-csa/deadline"
	cp "$D/fake-csa/deadline" "$D/fake-csa5/deadline"
	ns sh "$D/guard" start
	for band in $bands; do
		for i in $(seq 1 6); do [ ! -f "$D/helper-running-$band" ] || break; sleep 1; done
		[ -f "$D/helper-running-$band" ] && ns test -e "/sys/class/net/br-c24w/brif/wmtest${band}"
	done
	if [ "$bands" = "2g 5g" ]; then
		[ -z "$(ns ip -4 -o addr show dev br-c24w)" ]
		read -r pid netns idx mac <"$D/state/endpoint"
		[ "$(readlink /proc/"$pid"/ns/net)" = "$netns" ]
		ns nsenter -t "$pid" -n ip -4 -o addr show dev ca-c-end
	else
		ns ip -4 -o addr show dev br-c24w
	fi | awk -v leaf="$leaf" '$4=="198.18.54.1/30"{a=1} $4=="198.18.55.1/30"{b=1} $4=="198.18.56.1/30"{c=1} END{exit !(a&&b&&c==leaf)}'
	case "$reason" in stock-client) touch "$D/fake-stock-client";; *) kill -9 "$(cat "$D/state/watch.pid")";; esac
	for i in $(seq 1 18); do [ ! -f "$D/restored" ] || break; sleep 1; done
	[ -f "$D/restored" ] && ! ns ip link show br-c24w 2>/dev/null || exit 1
	for band in $bands; do [ -f "$D/helper-stopped-$band" ] && ! ns ip link show "wmtest${band}" 2>/dev/null || exit 1; done
	echo "$reason: helper stopped and both addressed bridge prefixes removed"
	for f in watch backup; do
		pid=$(cat "$D/state/$f.pid")
		for i in 1 2 3; do [ ! -e "/proc/$pid/cmdline" ] && break; sleep 1; done
	done
	rm -rf "$D/state"; rm -f "$D/restored" "$D"/helper-running-* "$D"/helper-stopped-* "$D/fake-stock-client"
done
