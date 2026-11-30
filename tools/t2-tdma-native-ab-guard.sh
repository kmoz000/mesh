#!/bin/sh
# Root-only QSDK TDMA A/B guard. The only scheduler write is the driver cfg
# six-integer tuple; UCI/wireless files and radio width are never changed.
# Stage at an absolute router path. Do not run start without an independent
# host-reachable management path and continuous source-bound 100 ms probes.
set -efu

action=${1:-}
id=${2:-}
debug_root=${WMESH_TDMA_DEBUG_ROOT:-/sys/kernel/debug/tdma_radio}
state_root=${WMESH_TDMA_STATE_ROOT:-/tmp}
wireless_file=${WMESH_TDMA_WIRELESS_FILE:-/etc/config/wireless}
mgmt_target=${WMESH_TDMA_MGMT_TARGET:-10.255.255.1}

fail() { echo "tdma guard: $*" >&2; exit 1; }
valid_name() { case "$1" in ''|*[!A-Za-z0-9_.-]*) return 1;; esac; }
valid_id() { valid_name "$1" && case "$1" in *.*) return 1;; *) return 0;; esac; }
state_dir() { valid_id "$id" || fail 'invalid trial ID'; printf '%s/wmesh-tdma-%s' "$state_root" "$id"; }
hash_wireless() { sha256sum "$wireless_file" | awk '{print $1}'; }

cfg_tuple() {
    awk -F: '
      /^tdma switch\[/ {a=$2+0; seen++}
      /^group policy\[/ {b=$2+0; seen++}
      /^limit speed\[/ {c=$2+0; seen++}
      /^time slot\[/ {d=$2+0; seen++}
      /^guard\[/ {e=$2+0; seen++}
      /^time slot cnt\[/ {f=$2+0; seen++}
      END {if(seen!=6) exit 1; printf "%d %d %d %d %d %d\n",a,b,c,d,e,f}
    ' "$1"
}

uci_tuple() {
    value=$(uci -q get "wireless.$1.tdma") || return 1
    set -- $value
    [ "$#" -eq 6 ] || return 1
    for field in "$@"; do case "$field" in ''|*[!0-9]*) return 1;; esac; done
    [ "$1" -le 1 ] && [ "$2" -le 1 ] &&
    [ "$3" -ge 1 ] && [ "$3" -le 10240 ] &&
    [ "$4" -ge 1 ] && [ "$4" -le 64 ] &&
    [ "$5" -le 10 ] && [ "$6" -ge 1 ] && [ "$6" -le 1000 ] || return 1
    printf '%s %s %s %s %s %s\n' "$1" "$2" "$3" "$4" "$5" "$6"
}

if_width() {
    iw dev "$1" info 2>/dev/null | sed -n 's/.*width: \([0-9][0-9]*\) MHz.*/\1/p'
}
if_wiphy() {
    iw dev "$1" info 2>/dev/null | awk '$1=="wiphy"{print $2}'
}
one_peer() {
    stats="$debug_root/$1/stats"
    count=$(grep -c '^STA\[' "$stats" 2>/dev/null || :)
    [ "$count" = 1 ] || return 1
    sed -n 's/^STA\[\([^]]*\)\].*/\1/p' "$stats"
}
associated() {
    iw dev "$1" station get "$2" 2>/dev/null | grep -Eq 'associated:[[:space:]]*yes'
}
eth0_route() {
    ip route get "$mgmt_target" 2>/dev/null | grep -q ' dev eth0 '
}
write_cfg() {
    printf '%s\n' "$2" | tee "$debug_root/$1/cfg" >/dev/null
}

preflight() {
    radio=$1 iface=$2
    valid_name "$radio" && valid_name "$iface" || fail 'invalid radio or interface'
    case "$radio" in wifi[0-9]*) ;; *) fail 'radio must be wifiN';; esac
    case "${radio#wifi}" in ''|*[!0-9]*) fail 'radio must be wifiN';; esac
    [ -r "$debug_root/$radio/cfg" ] && [ -w "$debug_root/$radio/cfg" ] &&
    [ -r "$debug_root/$radio/stats" ] || fail 'QSDK TDMA debugfs unavailable'
    [ -f "$wireless_file" ] || fail 'wireless configuration missing'
    [ -z "$(uci -q changes wireless)" ] || fail 'pending wireless changes'
    [ "$(uci -q get wmesh.global.role)" = root ] || fail 'root role required'
    baseline=$(uci_tuple "$radio") || fail 'invalid QSDK TDMA UCI tuple'
    set -- $baseline
    [ "$1" = 1 ] || fail 'TDMA must be enabled for A/B baseline'
    [ "$(cfg_tuple "$debug_root/$radio/cfg")" = "$baseline" ] || fail 'UCI and driver TDMA readback differ'
    iw dev "$iface" info 2>/dev/null | grep -q 'type AP' || fail 'backhaul interface is not AP'
    phy=$(if_wiphy "$iface")
    [ -n "$phy" ] && [ "$phy" = "$(if_wiphy "$radio")" ] || fail 'backhaul interface and radio differ'
    width=$(if_width "$iface")
    [ -n "$width" ] || fail 'active backhaul width unavailable'
    peer=$(one_peer "$radio") || fail 'expected exactly one QSDK TDMA peer'
    associated "$iface" "$peer" || fail 'backhaul peer not associated'
    eth0_route || fail 'management target is not routed through eth0'
    echo "radio=$radio iface=$iface peer=$peer width_mhz=$width tdma=$baseline wireless_sha=$(hash_wireless)"
}

restore() {
    dir=$(state_dir)
    [ -f "$dir/ready" ] || fail 'missing guard snapshot'
    if [ -f "$dir/restored" ]; then return 0; fi
    tries=0
    until mkdir "$dir/restore.lock" 2>/dev/null; do
        [ -f "$dir/restored" ] && return 0
        tries=$((tries+1)); [ "$tries" -le 5 ] || fail 'restore lock busy'
        sleep 1
    done
    trap 'rmdir "$dir/restore.lock" 2>/dev/null || :' EXIT
    radio=$(cat "$dir/radio")
    original=$(cat "$dir/original")
    current=$(cfg_tuple "$debug_root/$radio/cfg") || current=invalid
    if [ "$current" != "$original" ]; then write_cfg "$radio" "$original" || fail 'native cfg restore write failed'; fi
    [ "$(cfg_tuple "$debug_root/$radio/cfg")" = "$original" ] || fail 'native cfg restore readback mismatch'
    [ "$(uci_tuple "$radio")" = "$original" ] || fail 'UCI changed outside trial'
    [ "$(hash_wireless)" = "$(cat "$dir/wireless.sha256")" ] || fail 'wireless file changed outside trial'
    : > "$dir/restored"
    echo "restored=$id tdma=$original"
}

case "$action" in
preflight)
    [ "$#" -eq 4 ] || fail 'usage: preflight ID wifiN backhaul-AP-interface'
    preflight "$3" "$4"
    ;;
start)
    [ "$#" -eq 5 ] || fail 'usage: start ID wifiN backhaul-AP-interface seconds'
    [ "${WMESH_TDMA_APPLY:-0}" = 1 ] && [ "${WMESH_TDMA_INDEPENDENT_OK:-0}" = 1 ] &&
    [ "${WMESH_TDMA_PROBES_READY:-0}" = 1 ] || fail 'explicit apply, independent path and probe gates required'
    case "$0" in /*) ;; *) fail 'stage guard at an absolute path';; esac
    radio=$3 iface=$4 seconds=$5
    case "$seconds" in ''|*[!0-9]*) fail 'invalid guard duration';; esac
    [ "$seconds" -ge 120 ] && [ "$seconds" -le 300 ] || fail 'guard duration must be 120..300 s'
    preflight "$radio" "$iface"
    dir=$(state_dir)
    [ ! -e "$dir" ] || fail 'trial ID already exists'
    mkdir -m 0700 "$dir"
    baseline=$(uci_tuple "$radio")
    set -- $baseline
    off="0 $2 $3 $4 $5 $6"
    printf '%s\n' "$radio" > "$dir/radio"
    printf '%s\n' "$iface" > "$dir/iface"
    printf '%s\n' "$(one_peer "$radio")" > "$dir/peer"
    printf '%s\n' "$(if_width "$iface")" > "$dir/width"
    printf '%s\n' "$baseline" > "$dir/original"
    printf '%s\n' "$off" > "$dir/off"
    hash_wireless > "$dir/wireless.sha256"
    printf '%s\n' "$seconds" > "$dir/seconds"
    : > "$dir/ready"
    completed=0
    trap '[ "$completed" = 1 ] || sh "$0" restore "$id" >/dev/null 2>&1 || :' EXIT HUP INT TERM
    start-stop-daemon -S -b -m -p "$dir/watch.pid" -x /bin/sh -- "$0" watch "$id" || fail 'detached watchdog launch failed'
    watch_pid=$(cat "$dir/watch.pid")
    tries=0
    until [ "$(cat "$dir/watch.ready" 2>/dev/null || :)" = "$watch_pid" ] && kill -0 "$watch_pid" 2>/dev/null; do
        tries=$((tries+1)); [ "$tries" -le 10 ] || fail 'detached watchdog did not arm'
        sleep 1
    done
    write_cfg "$radio" "$off" || fail 'native cfg off write failed'
    [ "$(cfg_tuple "$debug_root/$radio/cfg")" = "$off" ] || fail 'native cfg off readback mismatch'
    associated "$iface" "$(cat "$dir/peer")" || fail 'association lost after TDMA switch'
    [ "$(if_width "$iface")" = "$(cat "$dir/width")" ] || fail 'backhaul width changed after TDMA switch'
    : > "$dir/off.active"
    completed=1
    trap - EXIT HUP INT TERM
    echo "off_trial=$id radio=$radio watchdog_pid=$watch_pid deadline_s=$seconds"
    ;;
watch)
    [ "$#" -eq 2 ] || fail 'usage: watch ID'
    dir=$(state_dir)
    [ -f "$dir/ready" ] || fail 'missing guard snapshot'
    seconds=$(cat "$dir/seconds")
    printf '%s\n' "$$" > "$dir/watch.ready"
    i=0
    while [ "$i" -lt "$seconds" ]; do
        [ -f "$dir/restored" ] && exit 0
        if [ -f "$dir/off.active" ]; then
            radio=$(cat "$dir/radio"); iface=$(cat "$dir/iface"); peer=$(cat "$dir/peer")
            if [ "$(cfg_tuple "$debug_root/$radio/cfg" 2>/dev/null || :)" != "$(cat "$dir/off")" ] ||
               [ "$(if_width "$iface")" != "$(cat "$dir/width")" ] ||
               ! associated "$iface" "$peer" || ! eth0_route ||
               [ "$(uci_tuple "$radio" 2>/dev/null || :)" != "$(cat "$dir/original")" ] ||
               [ "$(hash_wireless)" != "$(cat "$dir/wireless.sha256")" ]; then
                sh "$0" restore "$id" && exit 0
            fi
        elif [ "$i" -ge 5 ]; then
            sh "$0" restore "$id" && exit 0
        fi
        sleep 1
        i=$((i+1))
    done
    until sh "$0" restore "$id"; do sleep 2; done
    ;;
restore)
    [ "$#" -eq 2 ] || fail 'usage: restore ID'
    restore
    ;;
*) fail 'usage: guard preflight|start|watch|restore ID [radio iface seconds]';;
esac
