#!/bin/sh
# Run only in a private, owned t2-roam-ap.sh btm stage.
set -eu
here=$(pwd -P)
case "$here" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$here")" = 0:700 ]
read -r br mac < bridge
[ "$(cat /sys/class/net/$br/ifindex)" = "$(cat bridge-index)" ]
[ "$(cat /sys/class/net/$br/address)" = "$mac" ]
station=06:03:7f:12:83:83
akm=SAE
if [ -e btm-akm ]; then
    [ "$(cat btm-akm)" = FT-SAE ]
    akm=FT-SAE
fi
load_ap(){
    case "$1" in a|b) ;; *) return 1;; esac
    iface=$(sed -n 's/^ENDPOINT iface=\([^ ]*\).*/\1/p' "$1.log")
    addr=$(sed -n 's/^ENDPOINT .* bssid=\([^ ]*\) .*/\1/p' "$1.log")
    [ -n "$iface" ] && [ "$(cat /sys/class/net/$iface/address)" = "$addr" ]
    [ "$(basename "$(readlink /sys/class/net/$iface/master)")" = "$br" ]
    cfg=$(grep -lxF "interface=$iface" wmesh-bss-*/hostapd.conf)
    grep -qx 'bss_transition=1' "$cfg" && grep -qx 'rrm_neighbor_report=1' "$cfg"
    grep -qx 'ieee80211w=2' "$cfg" && grep -qx "wpa_key_mgmt=$akm" "$cfg"
    ctrl="$here/${cfg%/*}/ctrl"
    sock="$ctrl/$iface"
    [ -S "$sock" ]
}
cli(){ hostapd_cli -p "$ctrl" -i "$iface" "$@"; }
case "${1:-}" in
setup)
    for pair in 'a b' 'b a'; do
        set -- $pair
        load_ap "$2"
        target=$addr
        # Use the target's self report (BSSID info, opclass, channel, PHY, subelements).
        report=$(cli show_neighbor | awk -v t="$target" '$1==t {print $2" "$3}')
        read -r ssid nr <<EOF
$report
EOF
        [ "$ssid" = ssid=63616d6573682d747269616c2d6c6f63616c ]
        case "$nr" in nr=*) ;; *) exit 1;; esac
        # Prefer this single candidate; do not set a disassociation deadline.
        load_ap "$1"
        [ "$(cli set_neighbor "$target" "$ssid" "${nr}0301ff")" = OK ]
        cli show_neighbor | grep -Fx "$target $ssid ${nr}0301ff"
    done;;
inspect)
    for side in a b; do
        load_ap "$side"; echo "$side $iface $addr"
        cli sta "$station" | grep -E '^(flags|aid|ext_capab|extended_capabilities|connected_time)=' || :
    done;;
invite)
    source=$2
    case "$source" in a) dest=b;; b) dest=a;; *) exit 2;; esac
    load_ap "$dest"; target=$addr
    load_ap "$source"
    peer=$(cli sta "$station" | grep '^flags=')
    case "$peer" in *'[AUTHORIZED]'*'[MFP]'*) ;; *) exit 2;; esac
    stamp=$(cut -d' ' -f1 /proc/uptime)
    echo "uptime=$stamp source=$addr target=$target sta=$station $peer"
    ./cameshd client-roam -socket "$sock" -station "$station" -target "$target"
    ;;
*) exit 2;;
esac
