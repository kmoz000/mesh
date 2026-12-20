#!/bin/sh
# cameshd installer — ADDITIVE ONLY.
#
# Installs the daemon, a procd service and a default (disabled) config. It NEVER
# edits /etc/config/wireless, never runs `wifi`, never reboots. The existing
# (PMTP) AP config is left byte-for-byte unchanged — proven by a sha256 of
# /etc/config/wireless taken before and after. Safe to re-run (upgrade).
set -e
SRC="$(cd "$(dirname "$0")" && pwd)"
BIN_SRC="$SRC/bin/cameshd-aarch64"
BIN_DST=/usr/sbin/cameshd

echo "== cameshd installer (additive) =="
[ -f "$BIN_SRC" ] || { echo "missing $BIN_SRC"; exit 1; }

WPRE=$(sha256sum /etc/config/wireless 2>/dev/null | awk '{print $1}')
echo "wireless sha256 (before): ${WPRE:-<none>}"

# Stage each executable on its destination filesystem. Overwriting a running
# binary with cp fails with ETXTBSY; rename leaves the running inode intact.
# Commit the daemon last so a staging or service-file failure keeps the old
# daemon executable in place.
BIN_NEW="$BIN_DST.new.$$"
INIT_NEW="/etc/init.d/wmeshd.new.$$"
AP_INIT_NEW="/etc/init.d/wmeshd-root-ap.new.$$"
AP_HELPER_NEW="/usr/libexec/wmeshd-root-ap.new.$$"
CFG_NEW="/etc/config/wmesh.new.$$"
changed=''
committed=0
cleanup() {
	restore_ok=1
	if [ "$committed" != 1 ]; then
		for dest in $changed; do
			if [ -f "$dest.bak.$$" ]; then
				mv -f "$dest.bak.$$" "$dest" || restore_ok=0
			else
				rm -f "$dest" || restore_ok=0
			fi
		done
	fi
	rm -f "$BIN_NEW" "$INIT_NEW" "$AP_INIT_NEW" "$AP_HELPER_NEW" "$CFG_NEW"
	for dest in "$BIN_DST" /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap /etc/config/wmesh; do
		[ "$restore_ok" != 1 ] || rm -f "$dest.bak.$$"
	done
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mkdir -p /usr/libexec /etc/wmeshd
chmod 0700 /etc/wmeshd
cp "$BIN_SRC" "$BIN_NEW"; chmod 0755 "$BIN_NEW"
cp "$SRC/files/etc/init.d/wmeshd" "$INIT_NEW"; chmod 0755 "$INIT_NEW"
cp "$SRC/files/etc/init.d/wmeshd-root-ap" "$AP_INIT_NEW"; chmod 0755 "$AP_INIT_NEW"
cp "$SRC/files/usr/libexec/wmeshd-root-ap" "$AP_HELPER_NEW"; chmod 0755 "$AP_HELPER_NEW"

if [ -e /etc/config/wmesh ]; then
	echo "config: /etc/config/wmesh exists — preserving operator settings"
	if [ "$(uci -q get wmesh.global.key_file 2>/dev/null || true)" = /etc/wmeshd/net.key ]; then
		echo 'WARNING: old relay key_file points to shared wireless net.key; set it to /etc/wmeshd/control.key' >&2
	fi
else
	cp "$SRC/files/etc/config/wmesh" "$CFG_NEW"
	chmod 0644 "$CFG_NEW"
fi

WPOST=$(sha256sum /etc/config/wireless 2>/dev/null | awk '{print $1}')
echo "wireless sha256 (after):  ${WPOST:-<none>}"
if [ "$WPRE" != "$WPOST" ]; then
	echo "!! ERROR: /etc/config/wireless changed — this must never happen." >&2
	exit 2
fi
echo "OK: AP/wireless config unchanged (installer is additive)."

for dest in "$BIN_DST" /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap /etc/config/wmesh; do
	[ ! -f "$dest" ] || cp -p "$dest" "$dest.bak.$$"
done
# Put the new executable in place before switching the existing service.
# The previous /usr/sbin/wmeshd binary is never replaced or removed.
changed="$BIN_DST $changed"; mv -f "$BIN_NEW" "$BIN_DST"
changed="/etc/init.d/wmeshd $changed"; mv -f "$INIT_NEW" /etc/init.d/wmeshd
changed="/etc/init.d/wmeshd-root-ap $changed"; mv -f "$AP_INIT_NEW" /etc/init.d/wmeshd-root-ap
changed="/usr/libexec/wmeshd-root-ap $changed"; mv -f "$AP_HELPER_NEW" /usr/libexec/wmeshd-root-ap
if [ -f "$CFG_NEW" ]; then
	changed="/etc/config/wmesh $changed"; mv -f "$CFG_NEW" /etc/config/wmesh
	echo "config: installed default /etc/config/wmesh (enabled=0)"
fi
/etc/init.d/wmeshd enable 2>/dev/null || true
/etc/init.d/wmeshd-root-ap enable 2>/dev/null || true
committed=1
cleanup
trap - EXIT HUP INT TERM

cat <<'NEXT'

Next steps:
  1) Put the shared 32-byte wireless key (64 hex chars) at /etc/wmeshd/net.key:
       printf '%s' '<64-hex>' > /etc/wmeshd/net.key && chmod 600 /etc/wmeshd/net.key
     On each relay, put a different 32-byte control key at /etc/wmeshd/control.key
     and add that relay's node ID and key to the root's /etc/wmeshd/agents.txt.
  2) Configure the role:
       # leaf (relay):
       uci set wmesh.global.net='<16-hex>'
       uci set wmesh.global.controller_id='<32-hex>'
       uci set wmesh.global.backhaul_ssid='wmesh-bh'   # to form the wireless backhaul
       uci set wmesh.global.backhaul_radio='wifi2'     # the 6 GHz radio
       # root (controller): uci set wmesh.global.role='root'
  3) Enable + start:
       uci set wmesh.global.enabled='1' && uci commit wmesh
       /etc/init.d/wmeshd start
  4) Verify (on the root): cat /tmp/wmesh-state.txt

The root AP 'wmesh-bh' is stood up once per network (see README, "Root AP").
Fresh configs use parent_mode=capable. Once enrolled relays are directly
associated with the root, run this from the source checkout on your admin host:
       python3 tools/commission-parent-bindings.py --install ROOT_ALIAS RELAY_ALIAS
Use your verified SSH aliases. The root checks its own AP and agent keystore,
then loads the commissioned mapping on its next service start. You may also
provide an explicit private boot-scoped or administrative mapping. A capable
relay needs a root forwarding address, single-link backhaul key and radio.
It can discover its own source address after association.
Existing configs remain unchanged on upgrade. Set parent_mode=off to disable,
or parent_mode=observe to report v3 topology without switching.
Documentation: https://aiwifimesh.wantastic.app/
NEXT
