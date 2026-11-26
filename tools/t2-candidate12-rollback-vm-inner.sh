#!/bin/sh
# Test helper; use only inside the disposable OpenWrt ARM64 VM.
set -eu
action=${1:-}
lab=/tmp/wmeshd-candidate12-rollback-vm
save_dir=/root/wmeshd-candidate12-vmtest
case "$action" in
    setup)
        [ -f /etc/openwrt_release ] || exit 2
        [ -d "$lab" ] && [ ! -e "$save_dir" ] || exit 2
        for target in /usr/sbin/wmeshd /etc/config/wmesh /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap; do
            [ ! -e "$target" ] || { echo "BLOCKED existing $target" >&2; exit 2; }
        done
        mkdir -p "$lab" /usr/libexec
        printf '#!/bin/sh\nexit 0\n# old daemon\n' > /usr/sbin/wmeshd
        printf "config wmesh 'global'\n\toption role 'relay'\n\toption net '0011223344556677'\n# old config\n" > /etc/config/wmesh
        cat > /etc/init.d/wmeshd <<'SERVICE'
#!/bin/sh
if [ "$1" = restart ] && [ ! -f /tmp/wmeshd-candidate12-rollback-vm/restart.failed-once ]; then
    touch /tmp/wmeshd-candidate12-rollback-vm/restart.failed-once
    exit 1
fi
printf '%s\n' "$1" >> /tmp/wmeshd-candidate12-rollback-vm/service-actions
exit 0
SERVICE
        printf '#!/bin/sh\nexit 0\n# old AP service\n' > /etc/init.d/wmeshd-root-ap
        printf '#!/bin/sh\nexit 0\n# old helper\n' > /usr/libexec/wmeshd-root-ap
        chmod 0755 /usr/sbin/wmeshd /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap
        printf '#!/bin/sh\nexit 0\n# candidate\n' > "$lab/candidate"
        chmod 0755 "$lab/candidate"
        sha256sum /usr/sbin/wmeshd /etc/config/wmesh /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap > "$lab/old.sha256"
        cat > "$lab/mock-installer" <<'MOCK'
#!/bin/sh
printf '#!/bin/sh\nexit 0\n# new daemon\n' > /usr/sbin/wmeshd
printf "config wmesh 'global'\n\toption role 'relay'\n# new config\n" > /etc/config/wmesh
printf '#!/bin/sh\nexit 0\n# new service\n' > /etc/init.d/wmeshd
printf '#!/bin/sh\nexit 0\n# new AP service\n' > /etc/init.d/wmeshd-root-ap
printf '#!/bin/sh\nexit 0\n# new helper\n' > /usr/libexec/wmeshd-root-ap
kill -9 "$PPID"
MOCK
        chmod 0755 "$lab/mock-installer"
        cat > "$lab/pidof" <<'PIDOF'
#!/bin/sh
[ "$1" = wmeshd ] && printf '1234\n'
PIDOF
        chmod 0755 "$lab/pidof"
        echo 'PASS disposable VM fixture prepared'
        ;;
    launch)
        PATH="$lab:$PATH"; export PATH
        expected=$(sha256sum "$lab/candidate" | awk '{print $1}')
        ROLE=relay EXPECTED_SHA256="$expected" CANDIDATE="$lab/candidate" \
            TRIAL_ID=vmtest GUARD_SCRIPT="$lab/guard.sh" \
            INSTALLER_SCRIPT="$lab/mock-installer" ROLLBACK_SECONDS=30 \
            exec sh "$lab/wrapper.sh"
        ;;
    verify)
        [ -f "$save_dir/rolled-back" ] || { echo 'guard did not roll back' >&2; exit 1; }
        (cd / && sha256sum -c "$lab/old.sha256")
        [ ! -e "$save_dir/guard.pid" ] && [ ! -e "$save_dir/guard.ready" ] || {
            echo 'guard markers remain' >&2; exit 1;
        }
        [ ! -d "$save_dir/finalize.lock" ] || { echo 'guard lock remains' >&2; exit 1; }
        [ "$(cat "$save_dir/rollback.retry-count")" = 1 ] || { echo 'expected one observable rollback retry' >&2; exit 1; }
        [ -f "$lab/restart.failed-once" ] && grep -qx restart "$lab/service-actions"
        echo 'PASS SSH-shell death triggered rollback; first restart failed, retry restored service and cleaned guard'
        ;;
    cleanup)
        [ ! -f "$save_dir/guard.pid" ] || kill "$(cat "$save_dir/guard.pid")" 2>/dev/null || :
        rm -f /usr/sbin/wmeshd /etc/config/wmesh /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap
        rm -rf "$lab" "$save_dir"
        echo 'PASS disposable VM fixture removed'
        ;;
    *) echo 'usage: vm-inner setup|launch|verify|cleanup' >&2; exit 2 ;;
esac
