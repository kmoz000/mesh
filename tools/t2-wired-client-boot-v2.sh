#!/bin/sh /etc/rc.common
# Restore a temporary wired/client trial before the network or mesh daemon starts.
START=14
STOP=10

start() {
	active=/etc/wmeshd-wired-client-v2.active
	[ -f "$active" ] || return 0
	read -r role save_dir < "$active" || return 1
	case "$role" in root|relay) ;; *) return 1 ;; esac
	case "$save_dir" in /root/wmeshd-wired-client-v2-*) ;; *) return 1 ;; esac
	if WMESH_WIRED_BOOT=1 sh /root/t2-wired-client-guard-v2.sh rollback "$role" "$save_dir"; then
		return 0
	fi
	# Do not start the experimental mesh configuration after a failed restore.
	[ ! -e /usr/sbin/wmeshd ] || chmod 0644 /usr/sbin/wmeshd
	echo 'wmeshd wired-client boot rollback failed; daemon disabled' >&2
	return 1
}
