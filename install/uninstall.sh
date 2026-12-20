#!/bin/sh
# cameshd uninstaller — ADDITIVE removal. Stops the daemon, removes the runtime
# backhaul STA vdev (also cleared by any reboot), disables and removes the
# service. It does NOT touch /etc/config/wireless.
WPRE=$(sha256sum /etc/config/wireless 2>/dev/null | awk '{print $1}')
STA_IF=$(uci -q get wmesh.global.backhaul_sta_if 2>/dev/null); [ -n "$STA_IF" ] || STA_IF=wmbhsta0

/etc/init.d/wmeshd stop 2>/dev/null || true
/etc/init.d/wmeshd-root-ap stop 2>/dev/null || true
if [ -x /usr/sbin/cameshd ]; then
	/usr/sbin/cameshd backhaul down -if "$STA_IF" 2>/dev/null || true
elif [ -x /usr/sbin/wmeshd ]; then
	/usr/sbin/wmeshd backhaul down -if "$STA_IF" 2>/dev/null || true
fi
/etc/init.d/wmeshd disable 2>/dev/null || true
/etc/init.d/wmeshd-root-ap disable 2>/dev/null || true
rm -f /etc/init.d/wmeshd /usr/sbin/cameshd
rm -f /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap

echo "removed cameshd + service. Kept legacy /usr/sbin/wmeshd, /etc/config/wmesh and /etc/wmeshd/."
echo "the backhaul STA vdev is runtime-only; a reboot also clears it."
WPOST=$(sha256sum /etc/config/wireless 2>/dev/null | awk '{print $1}')
[ "$WPRE" = "$WPOST" ] && echo "OK: AP/wireless config unchanged." || echo "!! wireless changed unexpectedly" >&2
