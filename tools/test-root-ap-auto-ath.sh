#!/bin/sh
# Exercise the production supervisor's ownership gate against a replaced VAP.
# The temporary filesystem and test process are isolated from the real network.
set -eu
base=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
WMESH_ROOT_AP_SOURCE_ONLY=1
. "$base/install/files/usr/libexec/wmeshd-root-ap"
auto_ath=1
holder=$$
phy=phy2
ifname=ath4
net_root=$fixture/net
run_dir=$fixture/wmeshd-root-ap-ath4
owner=$run_dir/owner
mkdir -p "$net_root/ath4" "$net_root/br-lan/bridge" "$run_dir"
ln -s ../../ieee80211/phy2 "$net_root/ath4/phy80211"
printf 'phy2:ath4\n' > "$owner"
printf '57\n' > "$run_dir/ifindex"
printf '02:ab:cd:ef:01:23\n' > "$run_dir/mac"
cp "$run_dir/ifindex" "$net_root/ath4/ifindex"
cp "$run_dir/mac" "$net_root/ath4/address"
# A network-owned bridge keeps all addressing under its existing manager.
ip() { echo "$*" >> "$fixture/address-called"; }
manage_address=0
ensure_bridge_address
[ ! -e "$fixture/address-called" ]
manage_address=1
ensure_bridge_address
grep -Fxq 'addr add 10.98.98.1/30 dev br-lan' "$fixture/address-called"
if [ "$(id -u)" -ne 0 ]; then
	! owns_ap || exit 1 # unprivileged ownership files cannot authorize the AP
	exit 0
fi
owns_ap || exit 1
ip() { echo called >> "$fixture/ip-called"; }
printf '58\n' > "$net_root/ath4/ifindex"
! reconcile_owned_bridge || exit 1
[ ! -e "$fixture/ip-called" ] || exit 1
cp "$run_dir/ifindex" "$net_root/ath4/ifindex"
chmod 0644 "$run_dir/ifindex"
! owns_ap || exit 1
chmod 0600 "$run_dir/ifindex"
printf '02:ab:cd:ef:01:24\n' > "$net_root/ath4/address"
! owns_ap || exit 1
# Driver setter and independent getter must agree on the selected interface.
# A replacement must be refused before any command is issued on it.
cp "$run_dir/mac" "$net_root/ath4/address"
cat > "$fixture/vendor" <<'WRAPPER'
if [ "$2" = get_map ]; then
	printf '%s %s:%s\n' "$1" "$2" "${TEST_DRIVER_VALUE:-1}"
else
	printf '%s %s %s\n' "$1" "$2" "$3" >> "$TEST_DRIVER_LOG"
fi
WRAPPER
TEST_DRIVER_LOG=$fixture/writes
export TEST_DRIVER_LOG
qsdk_setting "$fixture/vendor" map 1
[ "$(cat "$TEST_DRIVER_LOG")" = 'ath4 map 1' ]
TEST_DRIVER_VALUE=0
export TEST_DRIVER_VALUE
! qsdk_setting "$fixture/vendor" map 1 || exit 1
printf '59\n' > "$net_root/ath4/ifindex"
! qsdk_setting "$fixture/vendor" map 1 || exit 1
[ "$(wc -l < "$TEST_DRIVER_LOG")" -eq 2 ]
