#!/bin/sh
# Disposable SAE roaming pair or native four-address AP on a private test bridge.
set -eu
umask 077
stage=$(pwd -P)
case "$stage" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$stage")" = 0:700 ]
awk '$2=="/tmp" && $3=="tmpfs" {ok=1} END {exit !ok}' /proc/mounts
[ "$(stat -c %d "$stage")" = "$(stat -c %d /tmp)" ]
[ ! -L "$stage" ]
cleanup_bridge() {
    [ -f bridge ] || return 0
    read -r br mac < bridge
    [ -e "/sys/class/net/$br" ] || return 0
    [ "$(cat "/sys/class/net/$br/address")" = "$mac" ] &&
    [ -d "/sys/class/net/$br/bridge" ] || return 1
    if [ -s bridge-index ]; then
        [ "$(cat "/sys/class/net/$br/ifindex")" = "$(cat bridge-index)" ] || return 1
    fi
    # Require the socket-owned APs and any hostapd-created WDS ports to be gone.
    [ -z "$(ls -A "/sys/class/net/$br/brif")" ] || return 1
    ip link del dev "$br" type bridge
}
if [ "${1:-}" = watchdog ]; then
    stage_id=$(stat -c '%d:%i' "$stage")
    sleep "${2:-125}"
    [ ! -d "$stage" ] && exit 0
    [ "$(stat -c '%d:%i' "$stage")" = "$stage_id" ] || exit 0
    cleanup_bridge || exit 1
    rm -rf "$stage"
    exit
fi
case "${1:-}" in ""|ft|ft-ds|native4|btm|ft-btm) ;; *) exit 2;; esac
mode=${1:-sae}
preflight=bss-preflight-2g
seconds=125
prefix=198.18.88.1/30
roam=bss-roam-2g
if [ "$mode" = btm ] || [ "$mode" = ft-btm ]; then
    roam=bss-btm-2g
    seconds=210
fi
if [ "$mode" = native4 ]; then
    preflight=bss-preflight-5g
    seconds=300
    prefix=198.18.88.1/29
fi
./trial "$preflight"
./trial bss-endpoint-free
netstat -lnt | grep -q ':5201 '
nonce=$(cut -c1-8 /proc/sys/kernel/random/uuid)
[ "${#nonce}" = 8 ]
br=crb$nonce
mac=$(echo "$nonce" | sed 's/^\(..\)\(..\)\(..\)\(..\)$/02:af:\1:\2:\3:\4/')
[ ! -e "/sys/class/net/$br" ]
if ip -o link show | grep -Fq "$mac"; then exit 1; fi
echo "$br $mac" > bridge
nohup sh ./roam.sh watchdog "$seconds" </dev/null >/dev/null 2>&1 &
ip link add name "$br" address "$mac" type bridge
cat "/sys/class/net/$br/ifindex" > bridge-index
trap 'cleanup_bridge' EXIT
ip link set dev "$br" up
ip -4 addr add "$prefix" dev "$br"
ready() {
    i=0
    while ! grep -q "^${3:-ENDPOINT} " "$1"; do
        kill -0 "$2" 2>/dev/null || { cat "$1"; return 1; }
        i=$((i+1))
        [ "$i" -lt 15 ] || return 1
        sleep 1
    done
    grep "^${3:-ENDPOINT} " "$1"
}
if [ "$mode" = native4 ]; then
    ./trial bss-native4-5g "$stage/test-only.sae" "$br" > native.log 2>&1 &
    owner=$!
    ready native.log "$owner" NATIVE4
    echo "NATIVE_BRIDGE bridge=$br mac=$mac deadline_s=$seconds"
    wait "$owner"
    cat native.log
    cleanup_bridge
    trap - EXIT
    ./trial "$preflight"
    ./trial bss-endpoint-free
    echo "restored=stock,backhaul,bridge,prefix"
    exit
fi
if [ "$mode" = ft ] || [ "$mode" = ft-ds ] || [ "$mode" = ft-btm ]; then
    ft=bss-ft-2g
    if [ "$mode" = ft-btm ]; then
        ft=bss-ft-btm-2g
        echo FT-SAE > btm-akm
    fi
    suffix=""
    if [ "$mode" = ft-ds ]; then suffix=-ds; fi
    ./trial "$ft" "$stage/test-only.sae" "$br" "a$suffix" > a.log 2>&1 &
    a=$!
    ready a.log "$a" FT_VIF_READY
    ./trial "$ft" "$stage/test-only.sae" "$br" "b$suffix" > b.log 2>&1 &
    b=$!
    ready a.log "$a"
else
    ./trial "$roam" "$stage/test-only.sae" "$br" > a.log 2>&1 &
    a=$!
    ready a.log "$a"
    ./trial "$roam" "$stage/test-only.sae" "$br" > b.log 2>&1 &
    b=$!
fi
ready b.log "$b"
ports=$(ls "/sys/class/net/$br/brif")
for f in a.log b.log; do
    iface=$(sed -n 's/^ENDPOINT iface=\([^ ]*\).*/\1/p' "$f")
    echo "$ports" | grep -Fxq "$iface"
done
[ "$(echo "$ports" | wc -l)" -eq 2 ]
echo "ROAM_READY bridge=$br mac=$mac"
status=0
wait "$a" || status=1
wait "$b" || status=1
cat a.log b.log
cleanup_bridge
trap - EXIT
./trial bss-preflight-2g
./trial bss-endpoint-free
echo "restored=stock,backhaul,bridge,prefix"
exit "$status"
