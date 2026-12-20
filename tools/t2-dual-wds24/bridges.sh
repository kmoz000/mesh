#!/bin/sh
# Sourced exclusively by the split association fixture, with private state $s.
bridge_lock(){
	for i in $(seq 20); do
		flock -n "$1" && return 0
		if command -v usleep >/dev/null 2>&1; then usleep 100000; else sleep 0.1; fi
	done
	return 1
}
join_empty(){
	for br in br-a24w br-b24w cawdsva cawdsvb; do [ ! -e "/sys/class/net/$br" ] || return 1; done
	addrs=$(ip -4 -o addr show) && routes=$(ip -4 route show table all) || return 1
	if printf '%s\n' "$addrs" "$routes" | grep -Eq '198\.18\.(54|55)\.'; then return 1; fi
}
owned_bridge()(
	br=$1
	[ "$(cat "$s/run/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
	[ -d "/sys/class/net/$br/bridge" ] && [ ! -e "/sys/class/net/$br/master" ] &&
	[ "$(cat /sys/class/net/"$br"/address)" = "$(cat "$s/run/$br.mac")" ] &&
	{ [ ! -f "$s/run/$br.index" ] || [ "$(cat /sys/class/net/"$br"/ifindex)" = "$(cat "$s/run/$br.index")" ]; }
)
make_bridges()(
	for br in br-a24w br-b24w; do
		[ ! -e "/sys/class/net/$br" ] && ip link add name "$br" address "$(cat "$s/run/$br.mac")" type bridge || return 1
		owned_bridge "$br" || return 1
		cat /sys/class/net/"$br"/ifindex >"$s/run/$br.index"
		ip link set "$br" up || return 1
	done
)
join_clean()(
	exec 8>"$s/run/bridge.lock"; bridge_lock 8 || return 1
	for br in br-a24w br-b24w; do
		[ -e "/sys/class/net/$br" ] || continue
		owned_bridge "$br" && [ -z "$(ls -A "/sys/class/net/$br/brif")" ] || return 1
		addrs=$(ip -4 -o addr show dev "$br") && [ -z "$addrs" ] || return 1
		addrs=$(ip -6 -o addr show dev "$br") && printf '%s\n' "$addrs" | awk 'NF && $4 !~ /^fe80:/ {e=1} END{exit e}' || return 1
		ip link del dev "$br" || return 1
	done
	join_empty
)
