#!/bin/sh
# Verify the OpenWrt procd wrapper forwards the opt-in width to the supervisor.
set -eu

base=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
width_env=
procd_open_instance() { :; }
procd_close_instance() { :; }
procd_set_param() {
	[ "$1" = env ] || return 0
	shift
	for arg do
		case "$arg" in
			WMESH_ROOT_AP_WIDTH_MHZ=*) width_env=${arg#*=};;
			WMESH_ROOT_AP_MANAGE_ADDRESS=*) address_env=${arg#*=};;
		esac
	done
}
. "$base/install/files/etc/init.d/wmeshd-root-ap"

start_ap_instance root_ap wifi2 wmbh0 br-lan wmesh-bh 6g 129 159 /tmp/sae 0 0 320
[ "$address_env" = 1 ] && [ "$width_env" = 320 ] || { echo "320 MHz width was not forwarded" >&2; exit 1; }

width_env=
start_ap_instance root_fallback_ap wifi1 wmbh1 br-lan wmesh-bh 5g 149 155 /tmp/sae 0 0 80 /usr/sbin/cameshd 0
[ "$address_env" = 0 ] && [ "$width_env" = 80 ] || { echo "80 MHz fallback width was not forwarded" >&2; exit 1; }
