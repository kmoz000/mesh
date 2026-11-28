#!/bin/sh
# Read-only capability check for keeping the wifi2 fallback while using
# wifi1+wifi3 as MLO links. Run independently on root and relay.
set -eu

sys=${WMESH_SYS_ROOT:-/sys}
case "$sys" in /*) ;; *) echo 'error=invalid_sys_root' >&2; exit 2;; esac

parent() {
    file=$sys/class/net/$1/mldphy_name
    [ -r "$file" ] || return 1
    value=$(cat "$file") || return 1
    case "$value" in ''|*[!A-Za-z0-9_-]*) return 1;; esac
    [ -d "$sys/class/ieee80211/$value" ] || return 1
    printf '%s' "$value"
}

echo 'kind=t2_crossband_mlo_read_only_preflight'
blocked=0
for radio in wifi1 wifi2 wifi3; do
    if value=$(parent "$radio"); then
        echo "$radio.mld_parent=$value"
    else
        echo "$radio.mld_parent=unavailable"
        blocked=1
    fi
done

if [ "$blocked" -eq 0 ]; then
    one=$(parent wifi1)
    three=$(parent wifi3)
    if [ "$one" = "$three" ]; then
        echo 'crossband_parent=shared'
    else
        echo 'crossband_parent=different'
        blocked=1
    fi
fi

if [ "$blocked" -ne 0 ]; then
    echo 'result=blocked'
    exit 1
fi
echo 'result=capability_candidate_only'
