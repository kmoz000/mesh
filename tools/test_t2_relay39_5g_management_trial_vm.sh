#!/bin/sh
# Disposable OpenWrt VM only. Exercises the real watcher/worker code with
# mock root alias operations; it must never run against a managed T2.
set -eu
actor_source=${1:-/tmp/t2-relay39-5g-management-trial.sh}
rescue_source=${2:-/tmp/t2-relay39-5g-management-boot-rescue.sh}
guard=${3:-/tmp/t2-relay39-5g-management-guard.sh}
rescue_init_source=${4:-/tmp/t2-relay39-5g-management-rescue.init}
actor=/usr/libexec/wmesh-relay39-5g-management-trial
rescue=/usr/libexec/wmesh-relay39-5g-management-boot-rescue
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release || exit 1
[ -f /tmp/management-trial-vm-authorized ] || { echo vm_authorization_missing >&2; exit 1; }
state=/tmp/run/wmesh-relay39-5g-management-trial
alias_state=/tmp/run/wmesh-relay39-5g-root-persistent
pending=/etc/wmeshd/relay39-5g-management.pending
root_owner=/usr/libexec/wmesh-relay39-5g-root-persistent
rescue_init=/etc/init.d/wmesh-relay39-management-rescue
fixture=/tmp/wmesh-management-trial-fixture
guard_state=/tmp/run/wmesh-relay39-5g-management-guard
[ ! -e "$state" ] && [ ! -e "$alias_state" ] && [ ! -e "$pending" ] &&
[ ! -e "$root_owner" ] && [ ! -e "$rescue_init" ] && [ ! -e "$actor" ] &&
[ ! -e "$rescue" ] && [ ! -e "$guard_state" ] &&
[ ! -e "$fixture" ] || { echo fixture_collision >&2; exit 1; }
[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || { echo vm_eth0_down >&2; exit 1; }
mkdir -p "$fixture/bin" /etc/wmeshd /usr/libexec
cleanup_fixture() {
	[ ! -e "$rescue_init" ] || { "$rescue_init" stop >/dev/null 2>&1 || :; "$rescue_init" disable >/dev/null 2>&1 || :; }
	[ ! -f "$state/watch.ready" ] || {
		read -r pid start boot < "$state/watch.ready" || :
		[ "$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null)" != "$start" ] || kill -TERM "$pid" 2>/dev/null || :
	}
	rm -f "$root_owner"
	rm -f "$rescue_init"
	rm -f "$actor" "$rescue"
	rm -rf "$fixture" "$state" "$alias_state" "$guard_state"
	rm -f "$pending"
}
trap cleanup_fixture EXIT HUP INT TERM
cat > "$fixture/bin/uci" <<'EOF'
#!/bin/sh
[ "$*" = '-q get wmesh.global.role' ] && { echo root; exit 0; }
[ "$*" = '-q show firewall.@defaults[0]' ] && { echo "firewall.@defaults[0].flow_offloading='0'"; exit 0; }
exit 2
EOF
cat > "$fixture/bin/iptables" <<'EOF'
#!/bin/sh
case "$*" in
*-C\ *) [ -f "$MGMT_TEST_DIR/rules-live" ];;
'-w 2 -S FORWARD')
  [ ! -f "$MGMT_TEST_DIR/rules-live" ] || {
    echo '-A FORWARD -i wmbhsta1 -m comment --comment wmesh-relay39-5g-management-v1-in -j DROP'
    echo '-A FORWARD -o wmbhsta1 -m comment --comment wmesh-relay39-5g-management-v1-out -j DROP'
  };;
'-w 2 -S INPUT')
  [ ! -f "$MGMT_TEST_DIR/rules-live" ] || {
    echo '-A INPUT -i wmbhsta1 -m comment --comment wmesh-relay39-5g-management-v1-ssh -j ACCEPT'
    echo '-A INPUT -i wmbhsta1 -m comment --comment wmesh-relay39-5g-management-v1-ping -j ACCEPT'
  };;
*) exit 2;; esac
EOF
cp "$fixture/bin/iptables" "$fixture/bin/ip6tables"
cat > "$fixture/bin/nft" <<'EOF'
#!/bin/sh
[ "$*" = 'list ruleset' ]
EOF
cat > "$fixture/bin/ip" <<'EOF'
#!/bin/sh
case "$*" in
'-4 route show table all'|'-4 route show default') echo 'default via 192.168.1.1 dev eth0';;
'-6 route show table all'|'-4 rule show'|'-6 rule show') :;;
'-o -4 addr show dev br-lan')
  [ ! -f /tmp/run/wmesh-relay39-5g-root-persistent/owned ] || echo '1: br-lan inet 10.99.98.1/30 scope global br-lan';;
'-4 route get 10.99.98.2') echo '10.99.98.2 dev br-lan src 10.99.98.1';;
*) exit 2;; esac
EOF
cat > "$root_owner" <<'EOF'
#!/bin/sh
case "$1" in
start)
  mkdir -p /tmp/run/wmesh-relay39-5g-root-persistent
  : > /tmp/run/wmesh-relay39-5g-root-persistent/owned
  case "$MGMT_TEST_MODE" in
  hang) : > "$MGMT_TEST_DIR/start-entered"; exec sleep 600;;
  stopped) : > "$MGMT_TEST_DIR/stopped-entered"; kill -STOP $$; : > "$MGMT_TEST_DIR/stopped-late";;
  late) ( exec 8>&-; trap '' TERM; sleep 8; : > "$MGMT_TEST_DIR/late-mutation" ) & exit 0;;
  esac;;
stop)
  if [ "$MGMT_TEST_MODE" = cleanup_hang ] && [ ! -f "$MGMT_TEST_DIR/release-stop" ]; then
    : > "$MGMT_TEST_DIR/stop-entered"; exec sleep 600
  fi
  if [ "$MGMT_TEST_MODE" = cleanup_late ]; then
    ( exec 8>&-; trap '' TERM; sleep 8; : > "$MGMT_TEST_DIR/cleanup-late-mutation" ) &
  fi
  rm -rf /tmp/run/wmesh-relay39-5g-root-persistent;;
*) exit 2;; esac
EOF
chmod 700 "$fixture/bin/uci" "$fixture/bin/ip" "$fixture/bin/iptables" "$fixture/bin/ip6tables" \
  "$fixture/bin/nft" "$root_owner"
export PATH="$fixture/bin:$PATH" MGMT_TEST_DIR="$fixture"
cp "$actor_source" "$actor"
cp "$rescue_source" "$rescue"
# procd does not inherit the SSH caller's PATH. Give only this disposable
# fixture's rescue instance the mock ip/uci paths; production init is copied
# unchanged apart from the test-specific environment line.
awk -v fixture_bin="$fixture/bin" '{ print; if ($0 ~ /procd_set_param command /) print "\tprocd_set_param env PATH=" fixture_bin ":/usr/sbin:/usr/bin:/sbin:/bin" }' \
  "$rescue_init_source" > "$rescue_init"
chmod 700 "$actor" "$rescue" "$rescue_init"
"$rescue_init" enable
"$rescue_init" start
i=0; while ! sh "$rescue" status >/dev/null 2>&1 && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
sh "$rescue" status >/dev/null || { echo guardian_not_ready >&2; exit 1; }

wait_clean() {
	i=0
	while [ -e "$pending" ] && [ "$i" -lt 50 ]; do sleep 1; i=$((i+1)); done
	[ ! -e "$pending" ] && [ ! -e "$alias_state" ] && [ ! -f "$state/start.owner" ] || {
		echo watcher_cleanup_unverified >&2; exit 1;
	}
	sleep 2
	rm -rf "$state"
}

# The SSH caller may disappear immediately after requesting startup. A hung
# child must be killed by the device-local watcher, then the alias removed.
MGMT_TEST_MODE=hang; export MGMT_TEST_MODE
sh "$actor" root arm hup_hang >/dev/null
now=$(cut -d. -f1 /proc/uptime)
echo "$((now + 45))" > "$state/deadline"
( sh "$actor" root start hup_hang >/dev/null; : > "$fixture/caller-requested"; exec sleep 600 ) & caller=$!
i=0; while [ ! -f "$fixture/caller-requested" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$fixture/caller-requested" ] || { echo start_request_not_sent >&2; exit 1; }
kill -HUP "$caller" 2>/dev/null || :
wait "$caller" 2>/dev/null || :
i=0; while [ ! -f "$fixture/start-entered" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$fixture/start-entered" ] || { echo hung_helper_not_started >&2; exit 1; }
wait_clean
echo management_ssh_hup_hung_helper_cleanup=passed

# A SIGSTOPed helper cannot handle TERM. The watcher must identify and KILL
# only this transaction's process before releasing cleanup ownership.
MGMT_TEST_MODE=stopped; export MGMT_TEST_MODE
sh "$actor" root arm stopped_helper >/dev/null
now=$(cut -d. -f1 /proc/uptime)
echo "$((now + 45))" > "$state/deadline"
sh "$actor" root start stopped_helper >/dev/null
i=0; while [ ! -f "$fixture/stopped-entered" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$fixture/stopped-entered" ] || { echo stopped_helper_not_started >&2; exit 1; }
wait_clean
[ ! -e "$fixture/stopped-late" ] || { echo stopped_helper_mutated_after_cleanup >&2; exit 1; }
echo management_sigstop_helper_cleanup=passed

# A helper that returns while an inherited-lock child remains must never
# publish success; the child must be drained before cleanup is acknowledged.
MGMT_TEST_MODE=late; export MGMT_TEST_MODE
sh "$actor" root arm late_child >/dev/null
now=$(cut -d. -f1 /proc/uptime)
echo "$((now + 45))" > "$state/deadline"
sh "$actor" root start late_child >/dev/null
wait_clean
sleep 9
[ ! -e "$fixture/late-mutation" ] || { echo late_child_mutated_after_cleanup >&2; exit 1; }
echo management_late_child_drained=passed

# The independent rescue service must recover an active same-boot receipt
# after the primary watcher is SIGKILLed, without waiting for reboot/SSH.
read -r old_guardian_pid old_guardian_start old_guardian_boot < /tmp/run/wmesh-relay39-5g-management-rescue.ready
kill -KILL "$old_guardian_pid"
i=0
while [ "$i" -lt 15 ]; do
  if sh "$rescue" status >/dev/null 2>&1; then
    read -r new_guardian_pid new_guardian_start new_guardian_boot < /tmp/run/wmesh-relay39-5g-management-rescue.ready
    [ "$new_guardian_pid" != "$old_guardian_pid" ] && break
  fi
  sleep 1; i=$((i+1))
done
[ "$i" -lt 15 ] || { echo procd_guardian_not_respawned >&2; exit 1; }
MGMT_TEST_MODE=normal; export MGMT_TEST_MODE
sh "$actor" root arm watcher_killed >/dev/null
sh "$rescue" watch_status >/dev/null
sh "$actor" root start watcher_killed >/dev/null
i=0; while [ ! -f "$state/started" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$state/started" ] || { echo watcher_kill_start_not_ready >&2; exit 1; }
read -r watch_pid watch_start watch_boot < "$state/watch.ready"
[ "$(awk '{print $22}' "/proc/$watch_pid/stat")" = "$watch_start" ] || { echo watcher_identity_changed >&2; exit 1; }
kill -KILL "$watch_pid"
wait_clean
echo management_sameboot_watcher_sigkill_rescued=passed

# A hung stop must not consume the persistent receipt. After the exact stop
# worker is killed, an idempotent retry can finish without a second owner.
MGMT_TEST_MODE=cleanup_hang; export MGMT_TEST_MODE
sh "$actor" root arm hung_stop >/dev/null
sh "$actor" root start hung_stop >/dev/null
i=0; while [ ! -f "$state/started" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$state/started" ] || { echo cleanup_hang_start_not_ready >&2; exit 1; }
sh "$actor" root stop hung_stop >/dev/null
i=0; while [ ! -f "$fixture/stop-entered" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$fixture/stop-entered" ] || { echo cleanup_hang_not_entered >&2; exit 1; }
sleep 30
[ -e "$pending" ] && [ -f "$state/quarantined" ] || { echo hung_cleanup_false_success >&2; exit 1; }
: > "$fixture/release-stop"
wait_clean
echo management_hung_cleanup_quarantine_retry=passed

# A stop helper may return while a delayed child closes FD8 and retains the
# transaction tag. The watcher must drain it before consuming pending.
MGMT_TEST_MODE=cleanup_late; export MGMT_TEST_MODE
sh "$actor" root arm late_stop >/dev/null
sh "$actor" root start late_stop >/dev/null
i=0; while [ ! -f "$state/started" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ -f "$state/started" ] || { echo cleanup_late_start_not_ready >&2; exit 1; }
sh "$actor" root stop late_stop >/dev/null
wait_clean
sleep 9
[ ! -e "$fixture/cleanup-late-mutation" ] || { echo cleanup_child_mutated_after_stop >&2; exit 1; }
echo management_late_cleanup_child_drained=passed

# Simulated reboot: the persistent receipt is from a different boot, while
# kernel trial state and autostart links are absent. The rescue must consume
# the receipt only after its route/firewall/primary checks pass.
read -r guardian_pid guardian_start guardian_boot < /tmp/run/wmesh-relay39-5g-management-rescue.ready
"$rescue_init" stop
i=0
while [ "$(awk '{print $22}' "/proc/$guardian_pid/stat" 2>/dev/null)" = "$guardian_start" ] && [ "$i" -lt 10 ]; do sleep 1; i=$((i+1)); done
[ "$i" -lt 10 ] || { echo guardian_stop_not_settled >&2; exit 1; }
printf 'previous-boot root reboot_sim\n' > "$pending"
chmod 600 "$pending"
sh "$rescue" check >/dev/null
[ ! -e "$pending" ] || { echo boot_receipt_not_consumed >&2; exit 1; }
echo management_boot_receipt_clear=passed

# A firewall reload removes an owned rule. Verification must fail even if
# the old guard marker remains; no radio or real firewall is touched.
mkdir -m 700 "$guard_state"
: > "$guard_state/owned"
: > "$fixture/rules-live"
sh "$guard" verify >/dev/null
rm "$fixture/rules-live"
if sh "$guard" verify >/dev/null 2>&1; then echo firewall_reload_accepted >&2; exit 1; fi
echo management_firewall_reload_detected=passed
