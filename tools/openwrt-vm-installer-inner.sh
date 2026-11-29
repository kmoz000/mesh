#!/bin/sh
# Run only in the isolated OpenWrt ARM64 VM. The host wrapper stages inputs.
set -eu
lab=/tmp/wmeshd-vm-installer-lab
archive=$lab/release/cameshd-linux-arm64.tar.gz
binary=/usr/sbin/cameshd
config=/etc/config/wmesh

cleanup() {
    /etc/init.d/wmeshd disable 2>/dev/null || :
    /etc/init.d/wmeshd-root-ap disable 2>/dev/null || :
    rm -f /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap "$binary" "$config"
    rmdir /etc/wmeshd 2>/dev/null || :
    rm -rf "$lab"
}

# Refuse to touch a VM with an existing installation or operator config.
for path in "$binary" "$config" /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap; do
    [ ! -e "$path" ] || { echo "BLOCKED existing $path"; exit 2; }
done
[ -f /etc/openwrt_release ] || { echo 'BLOCKED not OpenWrt'; exit 2; }
[ "$(uname -m)" = aarch64 ] || { echo 'BLOCKED not ARM64'; exit 2; }
trap cleanup EXIT HUP INT TERM

mkdir -p "$lab/mock"
cat > "$lab/mock/wget" <<'WGET'
#!/bin/sh
# Transport shim only: the actual installer verifies archive and manifest.
[ "$1" = -q ] && [ "$2" = -O ] && [ "$#" = 4 ] || exit 2
case "$4" in
    file:///tmp/wmeshd-vm-installer-lab/release/*|file:///tmp/wmeshd-vm-installer-lab/badarch/*) cp "${4#file://}" "$3" ;;
    *) exit 2 ;;
esac
WGET
chmod 0755 "$lab/mock/wget"
export PATH="$lab/mock:$PATH"

echo "vm_release=$(cat /etc/openwrt_release | sed -n 's/^DISTRIB_DESCRIPTION=//p')"
echo "archive_sha256=$(sha256sum "$archive" | awk '{print $1}')"
echo "installer_sha256=$(sha256sum "$lab/get.sh" | awk '{print $1}')"
if ! WMESH_RELEASE_URL=file://$lab/release sh "$lab/get.sh" > "$lab/install.log" 2>&1; then
    cat "$lab/install.log"
    echo 'FAIL initial installer run'
    exit 1
fi
expected=$(sed -n 's/^binary_sha256=//p' "$lab/manifest.txt")
actual=$(sha256sum "$binary" | awk '{print $1}')
[ "$actual" = "$expected" ] || { cat "$lab/install.log"; echo 'FAIL installed binary hash'; exit 1; }
echo "PASS archive installed exact ARM64 binary $actual"
for pair in 'files/etc/init.d/wmeshd /etc/init.d/wmeshd' \
    'files/etc/init.d/wmeshd-root-ap /etc/init.d/wmeshd-root-ap' \
    'files/usr/libexec/wmeshd-root-ap /usr/libexec/wmeshd-root-ap'; do
    set -- $pair
    tar -xOzf "$archive" "./$1" | cmp - "$2" || { echo "FAIL service payload $1"; exit 1; }
done
grep -q "option enabled '0'" "$config"
grep -q "option root_ap_wds '0'" "$config"
grep -q "option uplink_failover '0'" "$config"
echo 'PASS exact service payloads and disabled default config'

# A valid operator UCI edit must survive a second installer invocation.
uci set wmesh.global.net='0123456789abcdef'
uci set wmesh.global.enabled='1'
uci commit wmesh
printf '# operator-preservation-marker\n' >> "$config"
before=$(sha256sum "$config" | awk '{print $1}')
if ! WMESH_RELEASE_URL=file://$lab/release sh "$lab/get.sh" > "$lab/upgrade.log" 2>&1; then
    cat "$lab/upgrade.log"
    echo 'FAIL upgrade installer run'
    exit 1
fi
after=$(sha256sum "$config" | awk '{print $1}')
[ "$before" = "$after" ] || { echo 'FAIL operator config changed on upgrade'; exit 1; }
[ "$(uci -q get wmesh.global.net)" = 0123456789abcdef ]
[ "$(uci -q get wmesh.global.enabled)" = 1 ]
[ "$(sha256sum "$binary" | awk '{print $1}')" = "$expected" ]
echo "PASS upgrade preserved operator UCI config sha256=$after"

# Model an older live installation with distinct bytes, then fail after the
# service commits but before the daemon rename. The transaction must restore
# every prior file and leave the running process and UCI edit intact.
printf '#!/bin/sh\nexec sleep 120\n' > "$binary"
chmod 0755 "$binary"
printf '#!/bin/sh\nexit 1\n# old controller\n' > /etc/init.d/wmeshd
printf '#!/bin/sh\nexit 1\n# old root AP\n' > /etc/init.d/wmeshd-root-ap
printf '#!/bin/sh\nexit 1\n# old helper\n' > /usr/libexec/wmeshd-root-ap
for path in "$binary" /etc/init.d/wmeshd /etc/init.d/wmeshd-root-ap /usr/libexec/wmeshd-root-ap; do
    chmod 0755 "$path"
done
old_bin=$(sha256sum "$binary" | awk '{print $1}')
old_controller=$(sha256sum /etc/init.d/wmeshd | awk '{print $1}')
old_ap=$(sha256sum /etc/init.d/wmeshd-root-ap | awk '{print $1}')
old_helper=$(sha256sum /usr/libexec/wmeshd-root-ap | awk '{print $1}')
"$binary" & old_pid=$!
cat > "$lab/mock/mv" <<'MV'
#!/bin/sh
if [ "$1" = -f ] && [ "$3" = /usr/sbin/cameshd ]; then
    case "$2" in *.new) exit 73 ;; esac
fi
exec /bin/mv "$@"
MV
chmod 0755 "$lab/mock/mv"
if WMESH_RELEASE_URL=file://$lab/release sh "$lab/get.sh" > "$lab/commit-failed.log" 2>&1; then
    echo 'FAIL injected daemon commit failure was accepted'; exit 1
fi
rm "$lab/mock/mv"
[ "$(sha256sum "$binary" | awk '{print $1}')" = "$old_bin" ]
[ "$(sha256sum /etc/init.d/wmeshd | awk '{print $1}')" = "$old_controller" ]
[ "$(sha256sum /etc/init.d/wmeshd-root-ap | awk '{print $1}')" = "$old_ap" ]
[ "$(sha256sum /usr/libexec/wmeshd-root-ap | awk '{print $1}')" = "$old_helper" ]
[ "$(sha256sum "$config" | awk '{print $1}')" = "$after" ]
kill -0 "$old_pid"
[ -z "$(find /usr/sbin /etc/init.d /usr/libexec /etc/config -name '*.wmeshd-install.*' -print)" ]
echo 'PASS injected late commit failure restored old daemon and service payloads; process/config survived'
cat > "$lab/mock/cp" <<'CP'
#!/bin/sh
case "$2" in /usr/libexec/wmeshd-root-ap.wmeshd-install.*.new) exit 74 ;; esac
exec /bin/cp "$@"
CP
chmod 0755 "$lab/mock/cp"
if WMESH_RELEASE_URL=file://$lab/release sh "$lab/get.sh" > "$lab/stage-failed.log" 2>&1; then
    echo 'FAIL injected service stage failure was accepted'; exit 1
fi
rm "$lab/mock/cp"
[ "$(sha256sum "$binary" | awk '{print $1}')" = "$old_bin" ]
[ "$(sha256sum /etc/init.d/wmeshd | awk '{print $1}')" = "$old_controller" ]
[ "$(sha256sum "$config" | awk '{print $1}')" = "$after" ]
[ -z "$(find /usr/sbin /etc/init.d /usr/libexec /etc/config -name '*.wmeshd-install.*' -print)" ]
echo 'PASS injected service stage failure left prior installation untouched'
WMESH_RELEASE_URL=file://$lab/release sh "$lab/get.sh" > "$lab/retry.log" 2>&1
[ "$(sha256sum "$binary" | awk '{print $1}')" = "$expected" ]
kill -0 "$old_pid"
kill "$old_pid" 2>/dev/null || :
echo 'PASS exact archive installed on retry after both failures'

if WMESH_RELEASE_URL=file://$lab/badarch sh "$lab/get.sh" --no-service > "$lab/badarch.log" 2>&1; then
    echo 'FAIL wrong-architecture archive was accepted'
    exit 1
fi
grep -q 'not little-endian ARM64 ELF' "$lab/badarch.log" || { cat "$lab/badarch.log"; echo 'FAIL wrong-architecture rejection reason'; exit 1; }
[ "$(sha256sum "$binary" | awk '{print $1}')" = "$expected" ] || { echo 'FAIL wrong-architecture archive replaced binary'; exit 1; }
[ "$(sha256sum "$config" | awk '{print $1}')" = "$after" ] || { echo 'FAIL wrong-architecture archive changed config'; exit 1; }
echo 'PASS valid-checksum wrong-architecture archive rejected before binary/config changes'
echo 'PASS VM installer/config preservation; services were enabled but never started'
