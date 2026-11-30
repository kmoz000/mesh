#!/bin/sh
# Test the web installer against one exact release archive, including failure
# after service payloads have changed but before the binary commit.
set -eu
cd "$(dirname "$0")/.."
archive_source=${1:?usage: candidate-installer-rollback-lab.sh /path/to/cameshd-linux-arm64.tar.gz}
archive_source=$(cd "$(dirname "$archive_source")" && pwd)/$(basename "$archive_source")
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT HUP INT TERM
cp "$archive_source" "$fixture/cameshd-linux-arm64.tar.gz"
if command -v shasum >/dev/null 2>&1; then
    digest=$(shasum -a 256 "$fixture/cameshd-linux-arm64.tar.gz" | awk '{print $1}')
else
    digest=$(sha256sum "$fixture/cameshd-linux-arm64.tar.gz" | awk '{print $1}')
fi
printf '%s  cameshd-linux-arm64.tar.gz\n' "$digest" > "$fixture/SHA256SUMS"
mkdir "$fixture/mock"
cat > "$fixture/mock/uname" <<'MOCK'
#!/bin/sh
if [ "$1" = -m ]; then printf 'aarch64\n'; else exec /bin/uname "$@"; fi
MOCK
chmod 0755 "$fixture/mock/uname"
# The installer inspects and copies the ARM64 payload but never executes it.
# Run the fixture on the Docker host architecture so x86 CI needs no binfmt.
docker run --rm \
    -v "$fixture:/release:ro" \
    -v "$PWD/web/public/install/get.sh:/get.sh:ro" \
    alpine:3.20 sh -ec '
    apk add --no-cache curl >/dev/null
    mkdir -p /etc/config /etc/init.d /usr/libexec /usr/sbin /mock
    cp /release/mock/uname /mock/uname
    PATH=/mock:$PATH; export PATH
    touch /etc/openwrt_release
    printf "#!/bin/sh\nexec sleep 30\n" > /usr/sbin/cameshd
    chmod 0755 /usr/sbin/cameshd
    printf "#!/bin/sh\n# legacy rollback binary\nexec sleep 30\n" > /usr/sbin/wmeshd
    chmod 0755 /usr/sbin/wmeshd
    cp /usr/sbin/wmeshd /tmp/legacy-bin
    printf "old-controller\n" > /etc/init.d/wmeshd
    printf "old-root-ap\n" > /etc/init.d/wmeshd-root-ap
    printf "old-helper\n" > /usr/libexec/wmeshd-root-ap
    printf "operator-config\n" > /etc/config/wmesh
    cp /usr/sbin/cameshd /tmp/old-bin
    cp /etc/init.d/wmeshd /tmp/old-init
    cp /etc/init.d/wmeshd-root-ap /tmp/old-ap-init
    cp /usr/libexec/wmeshd-root-ap /tmp/old-helper
    /usr/sbin/cameshd & old_pid=$!
    cat > /mock/mv <<"MOCK"
#!/bin/sh
if [ "$1" = -f ] && [ "$3" = /usr/sbin/cameshd ]; then
    case "$2" in *.new) exit 73 ;; esac
fi
exec /bin/mv "$@"
MOCK
    chmod 0755 /mock/mv
    if WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/failed.log 2>&1; then
        echo "FAIL injected binary commit was accepted" >&2; exit 1
    fi
    cmp /usr/sbin/cameshd /tmp/old-bin
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    cmp /etc/init.d/wmeshd /tmp/old-init
    cmp /etc/init.d/wmeshd-root-ap /tmp/old-ap-init
    cmp /usr/libexec/wmeshd-root-ap /tmp/old-helper
    grep -qx operator-config /etc/config/wmesh
    kill -0 "$old_pid"
    test -z "$(find /usr/sbin /etc/init.d /usr/libexec /etc/config -name "*.wmeshd-install.*" -print)"
    printf "PASS injected late commit failure restored old binary and all service payloads; process/config survived\n"
    rm /mock/mv
    cat > /mock/cp <<"MOCK"
#!/bin/sh
case "$2" in /usr/libexec/wmeshd-root-ap.wmeshd-install.*.new) exit 74 ;; esac
exec /bin/cp "$@"
MOCK
    chmod 0755 /mock/cp
    if WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/stage-failed.log 2>&1; then
        echo "FAIL injected service stage failure was accepted" >&2; exit 1
    fi
    cmp /usr/sbin/cameshd /tmp/old-bin
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    cmp /etc/init.d/wmeshd /tmp/old-init
    cmp /etc/init.d/wmeshd-root-ap /tmp/old-ap-init
    cmp /usr/libexec/wmeshd-root-ap /tmp/old-helper
    grep -qx operator-config /etc/config/wmesh
    test -z "$(find /usr/sbin /etc/init.d /usr/libexec /etc/config -name "*.wmeshd-install.*" -print)"
    printf "PASS injected service staging failure left prior installation untouched\n"
    rm /mock/cp
    WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/success.log 2>&1
    tar -xOzf /release/cameshd-linux-arm64.tar.gz ./bin/cameshd | cmp - /usr/sbin/cameshd
    cmp /usr/sbin/wmeshd /tmp/legacy-bin
    grep -q "config_get BIN global daemon_bin" /etc/init.d/wmeshd
    tar -xOzf /release/cameshd-linux-arm64.tar.gz ./files/etc/init.d/wmeshd | cmp - /etc/init.d/wmeshd
    grep -qx operator-config /etc/config/wmesh
    kill -0 "$old_pid"
    printf "PASS exact archive installed on retry; operator config and old process survived\n"
    kill "$old_pid" 2>/dev/null || true
    '
printf 'archive_sha256=%s\n' "$digest"
