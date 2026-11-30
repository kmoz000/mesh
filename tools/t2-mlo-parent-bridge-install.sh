#!/bin/sh
# Router-local staging only. Install before any attach; remove after restore.
set -eu
set +x
umask 077
base=/etc/aiwifimesh
state=$base/mlo-parent-bridge-trial
manifest=$base/mlo-parent-bridge-install.sha256
guard=/usr/sbin/t2-mlo-parent-bridge-guard
runner=/usr/sbin/t2-mlo-bridge-runner
hook=/etc/init.d/mlo-parent-bridge-restore
enabled=/etc/rc.d/S05mlo-parent-bridge-restore

[ "$(id -u)" = 0 ] || exit 2
case "${1:-}" in
install)
    [ "$#" -eq 4 ] || exit 2
    for path in "$state" "$manifest" "$guard" "$runner" "$hook" "$enabled"; do
        [ ! -e "$path" ] && [ ! -L "$path" ] || exit 3
    done
    [ -f "$2" ] && [ -f "$3" ] && [ -f "$4" ] &&
    [ ! -L "$2" ] && [ ! -L "$3" ] && [ ! -L "$4" ] || exit 2
    [ ! -L "$base" ] || exit 3
    [ -d "$base" ] || mkdir -m 700 "$base"
    [ "$(stat -c %u "$base")" = 0 ] && [ "$(stat -c %a "$base")" = 700 ] || exit 2
    failed=1
    rollback_install() {
        [ "$failed" = 0 ] || {
            rm -f "$enabled" "$manifest" "$guard" "$runner" "$hook"
            rmdir "$base" 2>/dev/null || :
        }
    }
    trap rollback_install EXIT HUP INT TERM
    cp "$2" "$guard"; chmod 700 "$guard"; chown 0:0 "$guard"
    cp "$3" "$runner"; chmod 700 "$runner"; chown 0:0 "$runner"
    cp "$4" "$hook"; chmod 700 "$hook"; chown 0:0 "$hook"
    sha256sum "$guard" "$runner" "$hook" > "$manifest"
    chmod 600 "$manifest"; chown 0:0 "$manifest"
    ln -s ../init.d/mlo-parent-bridge-restore "$enabled"
    sha256sum -c "$manifest" >/dev/null
    failed=0
    trap - EXIT HUP INT TERM
    ;;
remove)
    [ "$#" -eq 1 ] || exit 2
    [ -f "$manifest" ] && [ ! -L "$manifest" ] &&
    [ "$(stat -c %u "$manifest")" = 0 ] && [ "$(stat -c %a "$manifest")" = 600 ] || exit 3
    [ "$(readlink "$enabled")" = ../init.d/mlo-parent-bridge-restore ] || exit 3
    for path in "$guard" "$runner" "$hook"; do
        [ -f "$path" ] && [ ! -L "$path" ] && [ "$(stat -c %u "$path")" = 0 ] || exit 3
    done
    sha256sum -c "$manifest" >/dev/null || exit 3
    if [ -d "$state" ]; then "$guard" stop || exit 4; fi
    [ ! -e "$state" ] || exit 4
    rm "$enabled" "$manifest" "$guard" "$runner" "$hook"
    rmdir "$base" 2>/dev/null || :
    ;;
*) exit 2;;
esac
