#!/bin/sh
# Exercise the additive source installer against a running executable in an
# isolated Linux host. No router or cross-compiled binary is needed.
set -eu
cd "$(dirname "$0")/.."

docker run --rm -v "$PWD/install:/source:ro" debian:bookworm-slim sh -ec '
    mkdir -p /tmp/wmi/bin /etc/config /etc/init.d /usr/libexec
    cp -a /source/. /tmp/wmi/
    printf "operator-wireless\n" > /etc/config/wireless
    printf "#!/bin/sh\ntest -f /etc/config/wmesh\n" > /usr/local/bin/uci
    chmod +x /usr/local/bin/uci

    cp /bin/sleep /tmp/wmi/bin/wmeshd-aarch64
    sh /tmp/wmi/install.sh > /tmp/initial.log
    printf "operator-mesh-config\n" > /etc/config/wmesh
    /usr/sbin/wmeshd 10 & old_pid=$!
    sleep 0.1

    cp /bin/true /tmp/wmi/bin/wmeshd-aarch64
    sh /tmp/wmi/install.sh > /tmp/upgrade.log
    cmp /bin/true /usr/sbin/wmeshd
    kill -0 "$old_pid"
    test "$(cat /etc/config/wireless)" = operator-wireless
    test "$(cat /etc/config/wmesh)" = operator-mesh-config
    test "$(find /usr/sbin /etc/init.d /usr/libexec -name "*.new.*" | wc -l)" -eq 0
    echo "PASS running daemon upgraded atomically; old process and operator config preserved"

    cp /bin/false /tmp/wmi/bin/wmeshd-aarch64
    rm /tmp/wmi/files/usr/libexec/wmeshd-root-ap
    if sh /tmp/wmi/install.sh > /tmp/failed.log 2>&1; then
        echo "FAIL expected staging failure" >&2
        exit 1
    fi
    cmp /bin/true /usr/sbin/wmeshd
    test "$(find /usr/sbin /etc/init.d /usr/libexec -name "*.new.*" | wc -l)" -eq 0
    echo "PASS failed staging retained prior daemon and removed temporary files"
    kill "$old_pid" 2>/dev/null || true
'
