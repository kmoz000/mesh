#!/bin/sh
# Exercise the published-archive installer contract in isolated Linux hosts.
# The ARM64 binary is installed but never executed by this lab.
set -eu
cd "$(dirname "$0")/.."

out=${1:-build/installer-lab-result.txt}
mkdir -p "$(dirname "$out")" build/installer-lab/release build/installer-lab/other build/installer-lab/missing build/installer-lab/bad build/installer-lab/tampered build/installer-lab/badarch build/installer-lab/stage build/installer-lab/badarch-stage build/installer-lab/mock
result_tmp="${out}.tmp.$$"
trap 'test ! -s "$result_tmp" || cat "$result_tmp" >&2; rm -f "$result_tmp"' EXIT HUP INT TERM
tools/release-build.sh arm64 build/installer-lab/release
tools/release-build.sh amd64 build/installer-lab/other
archive=cameshd-linux-arm64.tar.gz
docker_arch=$(docker info --format '{{.Architecture}}')
case "$docker_arch" in
    aarch64|arm64) docker_platform=linux/arm64 ;;
    x86_64|amd64) docker_platform=linux/amd64 ;;
    *) printf 'unsupported Docker architecture: %s\n' "$docker_arch" >&2; exit 1 ;;
esac

sha() {
    if command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | awk '{print $1}'
    else sha256sum "$1" | awk '{print $1}'
    fi
}
archive_hash=$(sha "build/installer-lab/release/$archive")
binary_hash=$(tar -xOzf "build/installer-lab/release/$archive" ./bin/cameshd | {
    if command -v shasum >/dev/null 2>&1; then shasum -a 256 | awk '{print $1}'
    else sha256sum | awk '{print $1}'; fi
})
printf '%s  %s\n' "$archive_hash" "$archive" > build/installer-lab/release/SHA256SUMS
cp "build/installer-lab/release/$archive" build/installer-lab/missing/
cp "build/installer-lab/release/$archive" build/installer-lab/bad/
printf '%064d  %s\n' 0 "$archive" > build/installer-lab/bad/SHA256SUMS

tar -xzf "build/installer-lab/release/$archive" -C build/installer-lab/stage
sed 's/^binary_sha256=.*/binary_sha256=0000000000000000000000000000000000000000000000000000000000000000/' \
    build/installer-lab/stage/BUILD.txt > build/installer-lab/stage/BUILD.txt.new
mv build/installer-lab/stage/BUILD.txt.new build/installer-lab/stage/BUILD.txt
tar -czf "build/installer-lab/tampered/$archive" -C build/installer-lab/stage .
printf '%s  %s\n' "$(sha "build/installer-lab/tampered/$archive")" "$archive" > build/installer-lab/tampered/SHA256SUMS

tar -xzf "build/installer-lab/release/$archive" -C build/installer-lab/badarch-stage
tar -xOzf build/installer-lab/other/cameshd-linux-amd64.tar.gz ./bin/cameshd > build/installer-lab/badarch-stage/bin/cameshd
wrong_binary_hash=$(sha build/installer-lab/badarch-stage/bin/cameshd)
sed "s/^binary_sha256=.*/binary_sha256=$wrong_binary_hash/" \
    build/installer-lab/badarch-stage/BUILD.txt > build/installer-lab/badarch-stage/BUILD.txt.new
mv build/installer-lab/badarch-stage/BUILD.txt.new build/installer-lab/badarch-stage/BUILD.txt
tar -czf "build/installer-lab/badarch/$archive" -C build/installer-lab/badarch-stage .
printf '%s  %s\n' "$(sha "build/installer-lab/badarch/$archive")" "$archive" > build/installer-lab/badarch/SHA256SUMS

cat > build/installer-lab/mock/uname <<'UNAME'
#!/bin/sh
if [ "$1" = -m ]; then printf 'aarch64\n'; else exec /bin/uname "$@"; fi
UNAME
chmod 0755 build/installer-lab/mock/uname

case_run() {
    mode=$1
    fixture=$2
    docker run --rm --platform "$docker_platform" \
        -e "TEST_MODE=$mode" -e "EXPECTED_BINARY=$binary_hash" \
        -v "$PWD/build/installer-lab/$fixture:/release:ro" \
        -v "$PWD/build/installer-lab/mock/uname:/mock/uname:ro" \
        -v "$PWD/web/public/install/get.sh:/get.sh:ro" \
        alpine:3.20 sh -ec '
        apk add --no-cache curl >/dev/null
        PATH=/mock:$PATH; export PATH
        case "$TEST_MODE" in
          linux)
            WMESH_RELEASE_URL=file:///release sh /get.sh --no-service > /tmp/install.log 2>&1
            test "$(sha256sum /usr/bin/cameshd | awk '\''{print $1}'\'')" = "$EXPECTED_BINARY"
            test -f /etc/wmesh/wmesh.conf
            printf "PASS verified generic ARM64 archive installed exact binary\n" ;;
          openwrt)
            mkdir -p /etc/config /etc/init.d; touch /etc/openwrt_release
            WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/install.log 2>&1
            test "$(sha256sum /usr/sbin/cameshd | awk '\''{print $1}'\'')" = "$EXPECTED_BINARY"
            grep -q "BIN=/usr/sbin/cameshd" /etc/init.d/wmeshd
            tar -xOzf /release/cameshd-linux-arm64.tar.gz ./files/etc/init.d/wmeshd | cmp - /etc/init.d/wmeshd
            tar -xOzf /release/cameshd-linux-arm64.tar.gz ./files/etc/init.d/wmeshd-root-ap | cmp - /etc/init.d/wmeshd-root-ap
            tar -xOzf /release/cameshd-linux-arm64.tar.gz ./files/usr/libexec/wmeshd-root-ap | cmp - /usr/libexec/wmeshd-root-ap
            grep -q "option enabled '\''0'\''" /etc/config/wmesh
            grep -q "option root_ap_enabled '\''0'\''" /etc/config/wmesh
            grep -q "option root_ap_wds '\''0'\''" /etc/config/wmesh
            grep -q "option key_file '\''/etc/wmeshd/control.key'\''" /etc/config/wmesh
            grep -q "option backhaul_key_file '\''/etc/wmeshd/net.key'\''" /etc/config/wmesh
            grep -q "option backhaul_orphan_takeover '\''0'\''" /etc/config/wmesh
            mkdir -p /lib /etc/wmeshd
            touch /etc/wmeshd/control.key
            cat > /lib/functions.sh <<"MOCK"
config_load() { :; }
config_get() {
    eval "value=\${WCFG_$3-}"
    [ -n "$value" ] || value=$4
    eval "$1=\$value"
}
config_get_bool() { config_get "$@"; }
procd_open_instance() { :; }
procd_close_instance() { :; }
procd_set_param() { printf "%s\n" "$@" >> /tmp/procd-params; }
procd_append_param() { procd_set_param "$@"; }
MOCK
            WCFG_enabled=1 WCFG_role=relay WCFG_net=0011223344556677 \
              WCFG_backhaul_key_file=/etc/wmeshd/net.key \
              WCFG_backhaul_orphan_takeover=1 \
              WCFG_controller_id=00112233445566778899aabbccddeeff \
              WCFG_backhaul_ssid=single WCFG_backhaul_radio=wifi2 \
              WCFG_backhaul_mlo_ssid=multi WCFG_backhaul_mlo_radios=wifi2,wifi3 \
              sh -ec ". /etc/init.d/wmeshd; start_service"
            grep -qx /etc/wmeshd/control.key /tmp/procd-params
            grep -qx WMESH_BACKHAUL_KEY_FILE=/etc/wmeshd/net.key /tmp/procd-params
            grep -qx WMESH_BACKHAUL_ORPHAN_TAKEOVER=1 /tmp/procd-params
            grep -qx WMESH_BACKHAUL_MLO_SSID=multi /tmp/procd-params
            grep -qx WMESH_BACKHAUL_MLO_RADIOS=wifi2,wifi3 /tmp/procd-params
            grep -qx /usr/sbin/cameshd /tmp/procd-params
            : > /usr/sbin/wmeshd; chmod 0755 /usr/sbin/wmeshd
            : > /tmp/procd-params
            WCFG_enabled=1 WCFG_role=relay WCFG_net=0011223344556677 \
              WCFG_controller_id=00112233445566778899aabbccddeeff \
              WCFG_daemon_bin=/usr/sbin/wmeshd \
              sh -ec ". /etc/init.d/wmeshd; start_service"
            grep -qx /usr/sbin/wmeshd /tmp/procd-params
            if WCFG_enabled=1 WCFG_role=relay WCFG_net=0011223344556677 \
              WCFG_controller_id=00112233445566778899aabbccddeeff \
              WCFG_backhaul_mlo_ssid=multi WCFG_backhaul_mlo_radios=wifi2,wifi3 \
              sh -ec ". /etc/init.d/wmeshd; start_service" > /tmp/invalid.log 2>&1; then
                echo "incomplete MLO service config accepted"; exit 1
            fi
            grep -q "MLO requires relay role" /tmp/invalid.log
            : > /tmp/procd-params
            WCFG_enabled=1 WCFG_role=root WCFG_root_ap_enabled=1 WCFG_root_ap_wds=1 \
              sh -ec ". /etc/init.d/wmeshd-root-ap; start_service"
            grep -qx /bin/sh /tmp/procd-params
            grep -qx /usr/libexec/wmeshd-root-ap /tmp/procd-params
            grep -qx WMESH_ROOT_AP_SAE_FILE=/etc/wmeshd/backhaul.sae /tmp/procd-params
            grep -qx WMESH_ROOT_AP_WDS=1 /tmp/procd-params
            grep -qx WMESH_ROOT_AP_BIN=/usr/sbin/cameshd /tmp/procd-params
            printf "operator-config\n" > /etc/config/wmesh
            WMESH_RELEASE_URL=file:///release sh /get.sh --no-service > /tmp/upgrade.log 2>&1
            grep -qx operator-config /etc/config/wmesh
            printf "PASS verified OpenWrt binary/service/config, relay key and MLO startup, preserved operator config\n" ;;
          missing|bad|tampered|badarch)
            if WMESH_RELEASE_URL=file:///release sh /get.sh --no-service > /tmp/install.log 2>&1; then
                cat /tmp/install.log; exit 1
            fi
            case "$TEST_MODE" in
              missing) grep -q "SHA256SUMS is missing" /tmp/install.log ;;
              bad) grep -q "checksum mismatch" /tmp/install.log ;;
              tampered) grep -q "does not match its build manifest" /tmp/install.log ;;
              badarch) grep -q "not little-endian ARM64 ELF" /tmp/install.log ;;
            esac
            test ! -e /usr/bin/cameshd
            test ! -e /usr/sbin/cameshd
            printf "PASS %s release rejected before binary install\n" "$TEST_MODE" ;;
        esac'
}

{
    printf 'kind=isolated release installer verification; ARM64 binary is not executed\n'
    printf 'archive_sha256=%s\n' "$archive_hash"
    printf 'binary_sha256=%s\n' "$binary_hash"
    printf 'source_sha256='
    python3 -c 'import runpy; print(runpy.run_path("tools/mesh3-l2-validate.py")["source_digest"]())'
    printf 'installer_sha256=%s\n' "$(sha web/public/install/get.sh)"
    case_run linux release
    case_run openwrt release
    case_run missing missing
    case_run bad bad
    case_run tampered tampered
    case_run badarch badarch
} > "$result_tmp"
mv "$result_tmp" "$out"
trap - EXIT HUP INT TERM
cat "$out"
