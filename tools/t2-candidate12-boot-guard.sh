#!/bin/sh /etc/rc.common
# One-shot early boot rollback. Enabled only during a candidate12 trial.
START=15
STOP=10

start() {
	active=/etc/wmeshd-candidate12-rollback.active
	[ -f "$active" ] || return 0
	read -r role save_dir < "$active" || return 1
	case "$role" in root|relay) ;; *) return 1 ;; esac
	case "$save_dir" in /root/wmeshd-candidate12-*) ;; *) return 1 ;; esac
	if WMESH_BOOT_ROLLBACK=1 sh /root/t2-candidate12-rollback-guard.sh boot "$role" "$save_dir"; then
		return 0
	fi
	# A failed restore must not start the staged daemon later in this boot.
	[ ! -e /usr/sbin/wmeshd ] || chmod 0644 /usr/sbin/wmeshd
	echo 'wmeshd candidate12 boot rollback failed; staged daemon disabled' >&2
	return 1
}
