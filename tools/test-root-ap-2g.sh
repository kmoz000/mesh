#!/bin/sh
# Exercise the same radio and cochannel readbacks the native supervisor runs.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
WMESH_ROOT_AP_SOURCE_ONLY=1
. "$root/install/files/usr/libexec/wmeshd-root-ap"
net_root="$stage/net"
radio=wifi0 ifname=ath4 phy=phy0 band=2g channel=11 center=11 width=20
mkdir -p "$net_root/ath0"
ln -s /sys/class/ieee80211/phy0 "$net_root/ath0/phy80211"
printf '0x1003\n' >"$net_root/ath0/flags"
modes='* AP'; reg='(20.0 dBm)'; ht=HT20/HT40; sharing='channel 11 (2462 MHz), width: 20 MHz, center1: 2462 MHz'; bint=200
iw() {
	if [ "$1" = phy ]; then
		printf '%s\n' 'Supported interface modes:' "$modes" 'Band 1:' "$ht" 'Frequencies:' "* 2462 MHz [11] $reg"
	else
		printf '%s\n' 'Interface ath0' 'type AP' "$sharing"
	fi
}
hostapd_cli() { printf 'state=ENABLED\nfreq=2462\nbeacon_int=%s\n' "$bint"; }
numeric_ap_parameters
[ "$beacon" = 200 ] && [ "$freq" = 2462 ] && [ "$center_freq" = 2462 ]
for reg in '(disabled)' '(20.0 dBm) (no IR)' '(20.0 dBm) (no 20MHz)'; do ! numeric_ap_parameters || exit 1; done
reg='(20.0 dBm)'; modes='* managed'; ! numeric_ap_parameters || exit 1
modes='* AP'; ht='HT not available'; ! numeric_ap_parameters || exit 1
ht=HT20; sharing='channel 6 (2437 MHz), width: 20 MHz, center1: 2437 MHz'; ! numeric_ap_parameters || exit 1
sharing='channel 11 (2462 MHz), width: 40 MHz, center1: 2452 MHz'; ! numeric_ap_parameters || exit 1
printf '0x1002\n' >"$net_root/ath0/flags"; numeric_ap_parameters
[ "$beacon" = 100 ]
