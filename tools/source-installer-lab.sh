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

    printf "#!/bin/sh\n# legacy daemon\nexec sleep 30\n" > /usr/sbin/wmeshd
    chmod 0755 /usr/sbin/wmeshd
    cp /usr/sbin/wmeshd /tmp/legacy-bin

    cp /bin/sleep /tmp/wmi/bin/cameshd-aarch64
    sh /tmp/wmi/install.sh > /tmp/initial.log
    printf "operator-mesh-config\n" > /etc/config/wmesh
    /usr/sbin/cameshd 10 & old_pid=$!
    sleep 0.1

    cp /bin/true /tmp/wmi/bin/cameshd-aarch64
    sh /tmp/wmi/install.sh > /tmp/upgrade.log
    cmp /bin/true /usr/sbin/cameshd
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    kill -0 "$old_pid"
    test "$(cat /etc/config/wireless)" = operator-wireless
    test "$(cat /etc/config/wmesh)" = operator-mesh-config
    test "$(find /usr/sbin /etc/init.d /usr/libexec -name "*.new.*" | wc -l)" -eq 0
    echo "PASS running daemon upgraded atomically; old process and operator config preserved"

    cp /bin/false /tmp/wmi/bin/cameshd-aarch64
    rm /tmp/wmi/files/usr/libexec/wmeshd-root-ap
    if sh /tmp/wmi/install.sh > /tmp/failed.log 2>&1; then
        echo "FAIL expected staging failure" >&2
        exit 1
    fi
    cmp /bin/true /usr/sbin/cameshd
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    test "$(find /usr/sbin /etc/init.d /usr/libexec -name "*.new.*" | wc -l)" -eq 0
    echo "PASS failed staging retained prior daemon and removed temporary files"

    cp /bin/false /tmp/wmi/bin/cameshd-aarch64
    cp /etc/init.d/wmeshd /tmp/old-service
    cp /etc/init.d/wmeshd-root-ap /tmp/old-ap-service
    cp /usr/libexec/wmeshd-root-ap /tmp/old-ap-helper
    cat > /usr/local/bin/mv <<"MOCK"
#!/bin/sh
if [ "$1" = -f ] && [ "$3" = /usr/libexec/wmeshd-root-ap ]; then
    case "$2" in *.new.*) exit 74;; esac
fi
exec /bin/mv "$@"
MOCK
    chmod +x /usr/local/bin/mv
    cp /source/files/usr/libexec/wmeshd-root-ap /tmp/wmi/files/usr/libexec/wmeshd-root-ap
    if sh /tmp/wmi/install.sh > /tmp/commit-failed.log 2>&1; then
        echo "FAIL expected service commit failure" >&2; exit 1
    fi
    cmp /bin/true /usr/sbin/cameshd
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    cmp /etc/init.d/wmeshd /tmp/old-service
    cmp /etc/init.d/wmeshd-root-ap /tmp/old-ap-service
    cmp /usr/libexec/wmeshd-root-ap /tmp/old-ap-helper
    echo "PASS failed service commit restored cameshd and service payloads; legacy binary preserved"
    kill "$old_pid" 2>/dev/null || true
'
