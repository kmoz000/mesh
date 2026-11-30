#!/bin/sh
# Disposable OpenWrt guest. Pass the production guard and built ARM64 holder.
# CSA and hostapd stand-ins let us exercise the real bridge and watchdog logic.
set -eu
umask 077
src=$1
holder=$2
D=/tmp/camesh-dual-wds24-ap
N=test-wds24-guard
[ ! -e "$D" ] && ! ip netns list | grep -qx "$N"
mkdir -m 700 "$D"
ip netns add "$N"
ns(){ ip netns exec "$N" "$@"; }
trap 'touch "$D/stop"; for pid in $(ip netns pids "$N"); do kill "$pid" 2>/dev/null || :; done; ip netns del "$N"; rm -rf "$D"' EXIT
cp "$src" "$D/source"
cp "$holder" "$D/hold"
cat >"$D/guard" <<'MOCK'
#!/bin/sh
DUAL_WDS_TEST_SOURCE_ONLY=1
. /tmp/camesh-dual-wds24-ap/source
csa=$stage/fake-csa
csa_live(){ [ ! -f "$stage/fake-stock-client" ]; }
case "$1" in start) start;; watch|backup) echo "$$" >"$s/$1.pid"; watch "$1";; *) exit 1;; esac
MOCK
cat >"$D/wmeshd-root-ap" <<'MOCK'
#!/bin/sh
trap 'touch /tmp/camesh-dual-wds24-ap/helper-stopped; exit 0' TERM HUP INT
touch /tmp/camesh-dual-wds24-ap/helper-running
while :; do sleep 1; done
MOCK
: >"$D/cameshd"
chmod 700 "$D/hold" "$D/guard" "$D/cameshd" "$D/wmeshd-root-ap"
head -c 32 /dev/urandom | hexdump -ve '1/1 "%02x"' >"$D/sae"
mkdir "$D/fake-csa"
for reason in stock-client crashed-watch-deadline; do
	echo $(( $(awk '{print int($1)}' /proc/uptime)+39 )) >"$D/fake-csa/deadline"
	ns sh "$D/guard" start
	for i in $(seq 1 6); do [ ! -f "$D/helper-running" ] || break; sleep 1; done
	[ -f "$D/helper-running" ]
	ns ip -4 -o addr show dev br-c24w | awk '$4=="198.18.54.1/30"{a=1} $4=="198.18.55.1/30"{b=1} END{exit !(a&&b)}'
	case "$reason" in stock-client) touch "$D/fake-stock-client";; *) kill -9 "$(cat "$D/state/watch.pid")";; esac
	for i in $(seq 1 18); do [ ! -f "$D/restored" ] || break; sleep 1; done
	[ -f "$D/restored" ] && [ -f "$D/helper-stopped" ] && ! ns ip link show br-c24w 2>/dev/null || exit 1
	echo "$reason: helper stopped and both addressed bridge prefixes removed"
	for f in watch backup; do
		pid=$(cat "$D/state/$f.pid")
		for i in 1 2 3; do [ ! -e "/proc/$pid/cmdline" ] && break; sleep 1; done
	done
	rm -rf "$D/state"; rm -f "$D/restored" "$D/helper-running" "$D/helper-stopped" "$D/fake-stock-client"
done
