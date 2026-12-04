#!/bin/sh
# Trial-only .39 isolation. All rules are exact, tagged and interface-wide.
set -eu
set +x
umask 077

action=${1:-status}
state=/tmp/run/wmesh-relay39-5g-management-guard
lock=/tmp/run/wmesh-relay39-5g-management-guard.lock
tag=wmesh-relay39-5g-management-v1
die() { echo "management_guard_error=$1" >&2; exit 1; }

rules() {
	for tool in iptables ip6tables; do
		printf '%s %s\n' "$tool" in
		printf '%s %s\n' "$tool" out
	done
	printf '%s %s\n' iptables ssh
	printf '%s %s\n' iptables ping
}

rule() {
	tool=$1; operation=$2; kind=$3
	case "$kind" in
		in) "$tool" -w 2 "$operation" FORWARD -i wmbhsta1 -m comment --comment "$tag-in" -j DROP ;;
		out) "$tool" -w 2 "$operation" FORWARD -o wmbhsta1 -m comment --comment "$tag-out" -j DROP ;;
		ssh) "$tool" -w 2 "$operation" INPUT -i wmbhsta1 -s 10.99.98.1/32 -d 10.99.98.2/32 -p tcp --dport 22001 -m conntrack --ctstate NEW -m comment --comment "$tag-ssh" -j ACCEPT ;;
		ping) "$tool" -w 2 "$operation" INPUT -i wmbhsta1 -s 10.99.98.1/32 -d 10.99.98.2/32 -p icmp --icmp-type echo-request -m comment --comment "$tag-ping" -j ACCEPT ;;
	esac
}

check_rule() {
	tool=$1; kind=$2
	if output=$(rule "$tool" -C "$kind" 2>&1); then return 0; else rc=$?; fi
	[ "$rc" -eq 1 ] || die firewall_query_failed
	case "$output" in *'xtables lock'*|*'Resource temporarily unavailable'*) die firewall_query_failed;; esac
	# A tagged but nonmatching rule is foreign state, not an absent rule.
	case "$kind" in in|out) chain=FORWARD;; *) chain=INPUT;; esac
	listing=$($tool -w 2 -S "$chain") || die firewall_listing_failed
	printf '%s\n' "$listing" | grep -Fq "$tag-$kind" && die tagged_rule_mismatch
	return 1
}
all_present() {
	while read -r tool kind; do check_rule "$tool" "$kind" || return 1; done <<EOF
$(rules)
EOF
}
effective_order() {
	for tool in iptables ip6tables; do
		forward=$($tool -w 2 -S FORWARD) || die forward_listing_failed
		first=$(printf '%s\n' "$forward" | grep '^-A FORWARD ' | head -n 2)
		[ "$(printf '%s\n' "$first" | grep -c -- "$tag-")" -eq 2 ] || die forward_rule_not_first
		printf '%s\n' "$first" | grep -Fq -- "$tag-in" || die ingress_drop_not_first
		printf '%s\n' "$first" | grep -Fq -- "$tag-out" || die egress_drop_not_first
	done
	input=$(iptables -w 2 -S INPUT) || die input_listing_failed
	first=$(printf '%s\n' "$input" | grep '^-A INPUT ' | head -n 2)
	printf '%s\n' "$first" | grep -Fq -- "$tag-ssh" || die ssh_accept_not_first
	printf '%s\n' "$first" | grep -Fq -- "$tag-ping" || die ping_accept_not_first
}
offload_clear() {
	defaults=$(uci -q show 'firewall.@defaults[0]') || die firewall_defaults_unreadable
	for opt in flow_offloading flow_offloading_hw; do
		v=$(printf '%s\n' "$defaults" | sed -n "s/^firewall\.@defaults\[0\]\.$opt=//p")
		v=$(printf '%s' "$v" | tr -d "'")
		case "$v" in ''|0) :;; *) die firewall_offload_enabled;; esac
	done
	if command -v nft >/dev/null 2>&1; then
		nft_rules=$(nft list ruleset) || die nft_audit_failed
		[ -z "$nft_rules" ] || die nft_rules_present
	fi
}
none_present() {
	while read -r tool kind; do
		if check_rule "$tool" "$kind"; then return 1; fi
	done <<EOF
$(rules)
EOF
}
verify_owner() {
	[ -d "$state" ] && [ ! -L "$state" ] &&
	[ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
	[ -f "$state/owned" ] && [ ! -L "$state/owned" ] || die owner_missing
}

case "$action" in
start|stop)
	[ "$(id -u)" = 0 ] || die root_required
	[ ! -L "$lock" ] || die lock_symlink
	command -v flock >/dev/null 2>&1 || die flock_missing
	flock -x "$lock" sh "$0" "_$action"
	;;
_start)
	[ "$(id -u)" = 0 ] || die root_required
	[ ! -e "$state" ] && [ ! -L "$state" ] || die prior_state
	for tool in iptables ip6tables; do command -v "$tool" >/dev/null 2>&1 || die tool_missing; done
	offload_clear
	# A foreign identically tagged rule is never adopted.
	none_present || die preexisting_rule
	mkdir -m 0700 "$state" || die state_create_failed
	: > "$state/owned"
	trap 'sh "$0" _stop || :' EXIT
	trap 'exit 1' HUP INT TERM
	while read -r tool kind; do rule "$tool" -I "$kind" || die rule_add_failed; done <<EOF
$(rules)
EOF
	all_present || die rule_readback_failed
	effective_order
	trap - EXIT HUP INT TERM
	echo management_guard_ready=yes
	;;
verify)
	verify_owner
	all_present || die firewall_reloaded_or_rule_missing
	effective_order
	offload_clear
	echo management_guard_verified=yes
	;;
_stop)
	verify_owner
	while read -r tool kind; do
		if check_rule "$tool" "$kind"; then
			rule "$tool" -D "$kind" || die rule_delete_failed
		fi
	done <<EOF
$(rules)
EOF
	none_present || die rule_remains
	rm "$state/owned"
	rmdir "$state" || die state_not_empty
	echo management_guard_removed=yes
	;;
status)
	echo "owned=$([ -f "$state/owned" ] && echo yes || echo no)"
	echo "rules=$([ -f "$state/owned" ] && all_present && echo complete || echo unknown)"
	;;
*) die usage_start_verify_stop_status ;;
esac
