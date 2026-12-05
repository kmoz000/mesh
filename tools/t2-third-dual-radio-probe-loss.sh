#!/bin/sh
# OFFLINE CANDIDATE. .51 two gateway-probe DROPs only; no route/radio/bridge writes.
# Live arm/inject is NO-GO pending disposable procd and independent review.
set -eu
set +x
umask 077

action=${1:-status}
stage=/tmp/wmesh-third-dual-radio-probe-loss
state=/tmp/run/wmesh-third-dual-radio-probe-loss
service=wmesh-third-dual-radio-probe-watch
init=$stage/$service
boot=$(cat /proc/sys/kernel/random/boot_id)
tag6=wmesh-third-dual-radio-6g-v1
tag5=wmesh-third-dual-radio-5g-v1
primary_init=/etc/init.d/wmesh-wifi-primary
primary_helper=/usr/libexec/wmesh-wifi-primary
primary_init_sha=d322cef7cdd4c292f06b23d692b461390f92ec828991c0950f44e7ebaa3e0ff3
primary_helper_sha=a04340e2841a5b0f532f883a2d66a58eccdbfb89e38a0271b6672dd8dc1b5d3a
route_owner=/tmp/run/wmesh-third-5g-route
assoc_owner=/tmp/run/wmesh-third-5g-assoc-persistent
guard_owner=/tmp/run/wmesh-third-5g-uplink-guard
rule6="-o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment $tag6 -j DROP"
rule5="-o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request -m comment --comment $tag5 -j DROP"
fail() { echo "dual_probe_error=$1" >&2; exit 1; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
uptime_s() { u=$(awk '{split($1,a,"."); print a[1]}' /proc/uptime) || fail uptime_read; num "$u" || fail uptime_invalid; echo "$u"; }
proc_start() { awk '{print $22}' "/proc/$1/stat" 2>/dev/null || :; }
live_pid() {
    num "$1" && num "$2" && [ "$(proc_start "$1")" = "$2" ] &&
    case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null || :)" in Z|X|'') return 1;; *) :;; esac &&
    kill -0 "$1" 2>/dev/null
}
owned() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
    [ -f "$state/boot" ] && [ ! -L "$state/boot" ] &&
    [ "$(cat "$state/boot")" = "$boot" ] || fail state_identity
}
snapshot() { iptables -w 2 -S OUTPUT 8>&-; }
rule_state() {
    which=$1
    case "$which" in 6) tag=$tag6; rule=$rule6;; 5) tag=$tag5; rule=$rule5;; *) return 2;; esac
    out=$(snapshot) || return 2
    hits=$(printf '%s\n' "$out" | grep -F -- "$tag" || :)
    [ -n "$hits" ] || { echo absent; return 0; }
    [ "$(printf '%s\n' "$hits" | wc -l | tr -d ' ')" = 1 ] || return 3
    # xtables may canonicalize -p icmp/--icmp-type spelling in -S output.
    # Uniqueness of the tag plus an exact -C distinguishes our rule.
    iptables -w 2 -C OUTPUT $rule >/dev/null 2>&1 8>&- || return 3
    echo present
}
both_absent() { [ "$(rule_state 6)" = absent ] && [ "$(rule_state 5)" = absent ]; }
overlap_absent() {
    out=$(snapshot) || return 1
    # Reject a preexisting exact or broader peer DROP/REJECT; attribution
    # would be ambiguous even if the two unique tags are absent.
    ! printf '%s\n' "$out" | grep -Eq -- '^-A OUTPUT .*-(o|s|d) (wmbhsta[01]|10\.(98|99)\.99\.[12](/32)?) .* -j (DROP|REJECT)'
}
both_ordered() {
    [ "$(rule_state 6)" = present ] && [ "$(rule_state 5)" = present ] || return 1
    out=$(snapshot) || return 1
    first=$(printf '%s\n' "$out" | sed -n '/^-A OUTPUT /{p;q;}')
    # Positions are checked from the full listing, not merely tag existence.
    printf '%s\n' "$first" | grep -Fq -- "$tag6" || return 1
    second=$(printf '%s\n' "$out" | grep '^-A OUTPUT ' | sed -n '2p')
    printf '%s\n' "$second" | grep -Fq -- "$tag5"
}
receipt_pid() {
    [ -f "$1" ] && [ ! -L "$1" ] || return 1
    read -r cp cs < "$1" || return 1
    num "$cp" && num "$cs"
}
drain() {
    kind=$1
    [ -f "$state/$kind.intent" ] || return 0
    receipt_pid "$state/$kind.pid" || return 1
    if live_pid "$cp" "$cs"; then
        kill -TERM "$cp" 2>/dev/null || :
        sleep 1 8>&-
        if live_pid "$cp" "$cs"; then kill -KILL "$cp" 2>/dev/null || :; fi
        sleep 1 8>&-
    fi
    ! live_pid "$cp" "$cs"
}
children_quiet() {
    for kind in insert6 insert5 delete6 delete5; do
        [ -f "$state/$kind.intent" ] || continue
        receipt_pid "$state/$kind.pid" || return 1
        live_pid "$cp" "$cs" && return 1
    done
    return 0
}
spawn() {
    kind=$1; shift
    : > "$state/$kind.intent"
    # Receipt is written by the child before exec. Close FD8: a late child
    # cannot retain the transaction lock if its parent is killed.
    sh -c 'p=$$; s=$(awk "{print \$22}" "/proc/$p/stat") || exit 1; printf "%s %s\n" "$p" "$s" > "$1" || exit 1; shift; exec iptables -w 2 "$@"' _ "$state/$kind.pid" "$@" 8>&- &
    child=$!
    i=0
    while live_pid "$child" "$(proc_start "$child")" && [ "$i" -lt 3 ]; do sleep 1 8>&-; i=$((i+1)); done
    if live_pid "$child" "$(proc_start "$child")"; then drain "$kind" || :; return 1; fi
    wait "$child" || return 1
    receipt_pid "$state/$kind.pid" && [ "$cp" = "$child" ]
}
watch_registered() {
    listing=$(ubus call service list '{"name":"wmesh-third-dual-radio-probe-watch"}') || return 1
    running=$(jsonfilter -s "$listing" -e '@["wmesh-third-dual-radio-probe-watch"].instances.instance1.running') || return 1
    cmd0=$(jsonfilter -s "$listing" -e '@["wmesh-third-dual-radio-probe-watch"].instances.instance1.command[0]') || return 1
    cmd1=$(jsonfilter -s "$listing" -e '@["wmesh-third-dual-radio-probe-watch"].instances.instance1.command[1]') || return 1
    cmd2=$(jsonfilter -s "$listing" -e '@["wmesh-third-dual-radio-probe-watch"].instances.instance1.command[2]') || return 1
    pid=$(jsonfilter -s "$listing" -e '@["wmesh-third-dual-radio-probe-watch"].instances.instance1.pid') || return 1
    read -r rb rp rs < "$state/watch.ready" || return 1
    [ "$running" = true ] && [ "$cmd0" = /bin/sh ] &&
    [ "$cmd1" = "$stage/trial.sh" ] && [ "$cmd2" = watch ] &&
    [ "$rb" = "$boot" ] && [ "$pid" = "$rp" ] && live_pid "$rp" "$rs"
}
lock_tx() { exec 8> "$state/tx.lock"; flock -n 8; }
file_hash_is() {
    [ -f "$1" ] && [ ! -L "$1" ] && [ "$(stat -c '%u:%a' "$1")" = 0:755 ] || return 1
    sum=$(sha256sum "$1") || return 1
    [ "${sum%% *}" = "$2" ]
}
route_owners_ok() {
    file_hash_is "$primary_init" "$primary_init_sha" &&
    file_hash_is "$primary_helper" "$primary_helper_sha" || return 1
    info=$(ubus call service list '{"name":"wmesh-wifi-primary"}') || return 1
    running=$(jsonfilter -s "$info" -e '@["wmesh-wifi-primary"].instances.instance1.running') || return 1
    cmd=$(jsonfilter -s "$info" -e '@["wmesh-wifi-primary"].instances.instance1.command[0]') || return 1
    primary_pid=$(jsonfilter -s "$info" -e '@["wmesh-wifi-primary"].instances.instance1.pid') || return 1
    [ "$running" = true ] && [ "$cmd" = "$primary_helper" ] &&
    num "$primary_pid" && live_pid "$primary_pid" "$(proc_start "$primary_pid")" || return 1
    for marker in "$route_owner/owned.addr" "$route_owner/owned.route" \
                  "$assoc_owner/active" "$guard_owner/owned"; do
        [ -f "$marker" ] && [ ! -L "$marker" ] || return 1
    done
    [ "$(cat "$route_owner/ifindex")" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] &&
    [ "$(cat "$assoc_owner/owner")" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] || return 1
    [ "$(wpa_cli -i wmbhsta1 status 2>/dev/null | sed -n 's/^wpa_state=//p')" = COMPLETED ] || return 1
    [ "$(wpa_cli -i wmbhsta1 status 2>/dev/null | sed -n 's/^bssid=//p' | tr 'A-F' 'a-f')" = 06:03:7f:12:37:37 ] || return 1
    sh /usr/libexec/wmesh-third-5g-uplink-guard verify >/dev/null 2>&1 || return 1
    defaults=$(ip -4 route show default) || return 1
    defaults=$(printf '%s\n' "$defaults" | sed 's/[[:space:]]*$//')
    [ "$(printf '%s\n' "$defaults" | wc -l | tr -d ' ')" = 3 ] || return 1
    printf '%s\n' "$defaults" | grep -Fxq 'default via 10.98.99.1 dev wmbhsta0 metric 100' || return 1
    printf '%s\n' "$defaults" | grep -Fxq 'default via 10.99.99.1 dev wmbhsta1 metric 300' || return 1
    printf '%s\n' "$defaults" | grep -Fxq 'default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500' || return 1
    selected=$(ip -4 route get 172.239.44.171) || return 1
    printf '%s\n' "$selected" | grep -Fq 'via 10.98.99.1 dev wmbhsta0 src 10.98.99.2'
}
cleanup_step() {
    owned
    lock_tx || return 1
    drain insert6 || return 1
    drain insert5 || return 1
    drain delete6 || return 1
    drain delete5 || return 1
    for which in 6 5; do
        current=$(rule_state "$which") || return 1
        [ "$current" = present ] || continue
        case "$which" in 6) kind=delete6; rule=$rule6;; 5) kind=delete5; rule=$rule5;; esac
        rm -f "$state/$kind.intent" "$state/$kind.pid"
        spawn "$kind" -D OUTPUT $rule || return 1
        [ "$(rule_state "$which")" = absent ] || return 1
    done
    both_absent || return 1
    current=$(snapshot) || return 1
    [ "$current" = "$(cat "$state/output.before")" ] || return 1
    : > "$state/stopped"
    rm -f "$state/active"
}
watch_loop() {
    owned
    printf '%s %s %s\n' "$boot" "$$" "$(proc_start $$)" > "$state/watch.ready"
    arm_deadline=$(cat "$state/arm.deadline") || fail arm_deadline
    num "$arm_deadline" || fail arm_deadline
    while [ ! -f "$state/insert6.intent" ] && [ ! -f "$state/stop.request" ]; do
        if [ "$(uptime_s)" -ge "$arm_deadline" ]; then : > "$state/stop.request"; break; fi
        sleep 1
    done
    if [ -f "$state/insert6.intent" ]; then
        deadline=$(cat "$state/deadline") || fail deadline_missing
        num "$deadline" || fail deadline_invalid
        while [ "$(uptime_s)" -lt "$deadline" ] && [ ! -f "$state/stop.request" ]; do sleep 1; done
    fi
    while ! cleanup_step; do : > "$state/quarantined"; sleep 1; done
    rm -f "$state/quarantined"
    while :; do sleep 5; done
}
preflight() {
    [ ! -e "$state" ] && [ ! -L "$state" ] || fail prior_state
    both_absent && overlap_absent || fail existing_or_overlapping_rule
    [ ! -e /sys/class/net/wmbhsta0/master ] &&
    [ ! -e /sys/class/net/wmbhsta1/master ] &&
    [ ! -e /sys/class/net/eth5/master ] || fail bridge_master
    # Policy routing is a live admission gate, not inferred from main-table
    # defaults. Any extra rule or mark requires a separate audit.
    policy_ok || fail route_policy_or_marks_unknown
    route_owners_ok || fail route_owners_unknown
    for dev in wmbhsta0 wmbhsta1 eth5; do [ -r "/sys/class/net/$dev/ifindex" ] || fail interface_missing; done
}
policy_ok() {
    rules4=$(ip -4 rule show) || return 1
    rules6=$(ip -6 rule show) || return 1
    # A default-only policy is expected on this relay. No fwmark, UID,
    # alternate table or policy source rule may silently redirect the TUN.
    printf '%s\n' "$rules4" | grep -Eq '^0:[[:space:]]+from all lookup local$' || return 1
    printf '%s\n' "$rules4" | grep -Eq '^32766:[[:space:]]+from all lookup main$' || return 1
    printf '%s\n' "$rules4" | grep -Eq '^32767:[[:space:]]+from all lookup default$' || return 1
    [ "$(printf '%s\n' "$rules4" | wc -l | tr -d ' ')" = 3 ] || return 1
    printf '%s\n' "$rules6" | grep -Eq '^0:[[:space:]]+from all lookup local$' || return 1
    printf '%s\n' "$rules6" | grep -Eq '^32766:[[:space:]]+from all lookup main$' || return 1
    printf '%s\n' "$rules6" | grep -Eq '^32767:[[:space:]]+from all lookup default$' || return 1
    [ "$(printf '%s\n' "$rules6" | wc -l | tr -d ' ')" = 3 ] || return 1
    ip -4 route show table all >/dev/null || return 1
    ip -6 route show table all >/dev/null || return 1
    marks=$(iptables -w 2 -t mangle -S) || return 1
    ! printf '%s\n' "$marks" | grep -Eq -- '-j (MARK|CONNMARK)|--set(-x)?mark'
}
case "$action" in
preflight) preflight; echo dual_probe=preflight_ok;;
arm)
    [ "$0" = "$stage/trial.sh" ] || fail path_changed
    [ -d "$stage" ] && [ ! -L "$stage" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || fail stage_untrusted
    [ -f "$0" ] && [ ! -L "$0" ] && [ "$(stat -c '%u:%a' "$0")" = 0:755 ] || fail script_untrusted
    [ -f "$init" ] && [ ! -L "$init" ] && [ "$(stat -c '%u:%a' "$init")" = 0:755 ] || fail init_untrusted
    preflight
    mkdir -m 0700 "$state" || fail state_create
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s %s\n' "$primary_pid" "$(proc_start "$primary_pid")" > "$state/primary.owner"
    cat /sys/class/net/wmbhsta1/ifindex > "$state/standby.ifindex"
    snapshot > "$state/output.before" || fail baseline_read
    printf '%s\n' "$(( $(uptime_s) + 30 ))" > "$state/arm.deadline"
    "$init" start || fail procd_start
    i=0; while [ "$i" -lt 5 ]; do watch_registered && break; sleep 1; i=$((i+1)); done
    [ "$i" -lt 5 ] || fail watcher_not_ready
    echo dual_probe=armed;;
inject)
    owned
    lock_tx || fail transaction_busy
    [ ! -f "$state/insert6.intent" ] && [ ! -f "$state/stop.request" ] || fail already_started
    [ "$(uptime_s)" -lt "$(cat "$state/arm.deadline")" ] || fail arm_expired
    watch_registered && route_owners_ok && policy_ok && both_absent && overlap_absent || fail watcher_owner_policy_or_chain_changed
    read -r prior_pid prior_start < "$state/primary.owner" || fail primary_receipt
    [ "$primary_pid" = "$prior_pid" ] && live_pid "$prior_pid" "$prior_start" || fail primary_replaced
    [ "$(cat "$state/standby.ifindex")" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] || fail standby_replaced
    current=$(snapshot) || fail chain_read
    [ "$current" = "$(cat "$state/output.before")" ] || fail chain_changed
    printf '%s\n' "$(( $(uptime_s) + 15 ))" > "$state/deadline"
    spawn insert6 -I OUTPUT 1 $rule6 || fail insert6_unresolved
    [ "$(rule_state 6)" = present ] || fail insert6_missing
    spawn insert5 -I OUTPUT 2 $rule5 || fail insert5_unresolved
    # Release transaction lock before post-insert reads. If a kernel read
    # stalls, the independent watcher can still take the lock and remove
    # both rules at the monotonic deadline.
    exec 8>&-
    both_ordered || fail order_or_chain_changed
    : > "$state/active"
    echo dual_probe=injected;;
watch) watch_loop;;
stop) owned; : > "$state/stop.request"; echo dual_probe=stop_requested;;
verify)
    owned
    [ -f "$state/stopped" ] && [ ! -f "$state/active" ] && [ ! -f "$state/quarantined" ] &&
    watch_registered && children_quiet && both_absent || fail cleanup_unverified
    current=$(snapshot) || fail chain_read
    [ "$current" = "$(cat "$state/output.before")" ] || fail chain_not_restored
    echo dual_probe=rules_absent;;
status) owned; echo "watch_owned=$(watch_registered && echo yes || echo no)"; echo "rule6=$(rule_state 6 || echo unknown)"; echo "rule5=$(rule_state 5 || echo unknown)"; echo "stopped=$([ -f "$state/stopped" ] && echo yes || echo no)"; echo "quarantined=$([ -f "$state/quarantined" ] && echo yes || echo no)";;
*) fail usage_preflight_arm_inject_watch_stop_verify_status;;
esac
