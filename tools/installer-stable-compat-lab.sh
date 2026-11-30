#!/bin/sh
# Exercise actual stable v0.1.0 and a current package without executing ARM64 code.
set -eu
cd "$(dirname "$0")/.."
stable=${1:?path to published v0.1.0 wmeshd-linux-arm64.tar.gz}
current=${2:?path to a current cameshd-linux-arm64.tar.gz}
case "$(shasum -a 256 "$stable" | awk '{print $1}')" in
  1d2e14a44ed304b3c5d8842cb119c4abf9dfb52c57ee291be1d80b1a8ae1978b) ;;
  *) echo 'stable archive hash mismatch' >&2; exit 1;;
esac
tmp=$(mktemp -d /tmp/cameshd-installer-compat.XXXXXX)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
for name in legacy new duplicate bad mixed; do mkdir "$tmp/$name"; done
cp "$stable" "$tmp/legacy/wmeshd-linux-arm64.tar.gz"
cp "$current" "$tmp/new/cameshd-linux-arm64.tar.gz"
legacy_hash=$(shasum -a 256 "$stable" | awk '{print $1}')
current_hash=$(shasum -a 256 "$current" | awk '{print $1}')
printf '%s  wmeshd-linux-arm64.tar.gz\n' "$legacy_hash" > "$tmp/legacy/SHA256SUMS"
printf '%s  cameshd-linux-arm64.tar.gz\n' "$current_hash" > "$tmp/new/SHA256SUMS"
cp "$stable" "$tmp/duplicate/wmeshd-linux-arm64.tar.gz"
cat "$tmp/legacy/SHA256SUMS" "$tmp/legacy/SHA256SUMS" > "$tmp/duplicate/SHA256SUMS"
cp "$stable" "$tmp/bad/wmeshd-linux-arm64.tar.gz"
printf '%064d  wmeshd-linux-arm64.tar.gz\n' 0 > "$tmp/bad/SHA256SUMS"
cp "$stable" "$tmp/mixed/wmeshd-linux-arm64.tar.gz"
cat "$tmp/new/SHA256SUMS" "$tmp/legacy/SHA256SUMS" > "$tmp/mixed/SHA256SUMS"

run() {
  fixture=$1 mode=$2
  docker run --rm -e "MODE=$mode" \
    -v "$tmp/$fixture:/release:ro" -v "$PWD/web/public/install/get.sh:/get.sh:ro" \
    alpine:3.20 sh -ec '
      apk add --no-cache curl >/dev/null
      mkdir -p /etc/config /etc/init.d /usr/sbin
      touch /etc/openwrt_release
      printf legacy > /usr/sbin/wmeshd; chmod 755 /usr/sbin/wmeshd
      printf operator > /etc/config/wmesh
      if [ "$MODE" = legacy ] || [ "$MODE" = new ]; then
        WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/install.log 2>&1 || { cat /tmp/install.log; exit 1; }
        test "$(cat /usr/sbin/wmeshd)" = legacy
        test "$(cat /etc/config/wmesh)" = operator
        test -x /usr/sbin/cameshd
        if [ "$MODE" = legacy ]; then
          test "$(sha256sum /usr/sbin/cameshd | awk '\''{print $1}'\'')" = 553ce611a69bcaf72472cdfa7ef6cbe6064d946a5a8c1417e05d0be7b0912a95
          grep -qx "BIN=/usr/sbin/cameshd" /etc/init.d/wmeshd
          grep -q /usr/sbin/cameshd /etc/init.d/wmeshd-root-ap
          grep -qx "bin=/usr/sbin/cameshd" /usr/libexec/wmeshd-root-ap
          grep -q "manual rollback" /tmp/install.log
        else
          tar xOzf /release/cameshd-linux-arm64.tar.gz ./files/etc/init.d/wmeshd | cmp - /etc/init.d/wmeshd
          tar xOzf /release/cameshd-linux-arm64.tar.gz ./files/etc/init.d/wmeshd-root-ap | cmp - /etc/init.d/wmeshd-root-ap
        fi
      else
        if WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/install.log 2>&1; then cat /tmp/install.log; exit 1; fi
        test ! -e /usr/sbin/cameshd
        test "$(cat /usr/sbin/wmeshd)" = legacy
        test "$(cat /etc/config/wmesh)" = operator
        case "$MODE" in
          duplicate) grep -q "duplicate or invalid" /tmp/install.log ;;
          bad) grep -q "checksum mismatch" /tmp/install.log ;;
          mixed) grep -q "download failed.*cameshd-linux-arm64" /tmp/install.log ;;
        esac
      fi
      echo "PASS $MODE"
    '
}
run legacy legacy
docker run --rm -v "$tmp/legacy:/release:ro" -v "$PWD/web/public/install/get.sh:/get.sh:ro" \
  alpine:3.20 sh -ec '
    apk add --no-cache curl >/dev/null
    printf legacy > /usr/bin/wmeshd; chmod 755 /usr/bin/wmeshd
    mkdir -p /etc/wmesh; printf operator > /etc/wmesh/wmesh.conf
    WMESH_RELEASE_URL=file:///release sh /get.sh --no-service > /tmp/install.log 2>&1 || { cat /tmp/install.log; exit 1; }
    test "$(cat /usr/bin/wmeshd)" = legacy
    test "$(cat /etc/wmesh/wmesh.conf)" = operator
    test "$(sha256sum /usr/bin/cameshd | awk '\''{print $1}'\'')" = 553ce611a69bcaf72472cdfa7ef6cbe6064d946a5a8c1417e05d0be7b0912a95
    echo "PASS legacy generic Linux"
  '
run new new
run duplicate duplicate
run bad bad
run mixed mixed
docker run --rm -v "$tmp/legacy:/release:ro" -v "$PWD/web/public/install/get.sh:/get.sh:ro" \
  alpine:3.20 sh -ec '
    apk add --no-cache curl >/dev/null
    mkdir -p /etc/config /etc/init.d /usr/libexec /usr/sbin /mock
    touch /etc/openwrt_release
    printf old-canonical > /usr/sbin/cameshd; chmod 755 /usr/sbin/cameshd
    printf legacy > /usr/sbin/wmeshd; chmod 755 /usr/sbin/wmeshd
    printf old-main > /etc/init.d/wmeshd
    printf old-ap > /etc/init.d/wmeshd-root-ap
    printf old-helper > /usr/libexec/wmeshd-root-ap
    printf operator > /etc/config/wmesh
    cat > /mock/mv <<"MOCK"
#!/bin/sh
if [ "$1" = -f ] && [ "$3" = /usr/sbin/cameshd ]; then
  case "$2" in *.new) exit 73;; esac
fi
exec /bin/mv "$@"
MOCK
    chmod 755 /mock/mv
    PATH=/mock:$PATH; export PATH
    if WMESH_RELEASE_URL=file:///release sh /get.sh > /tmp/install.log 2>&1; then cat /tmp/install.log; exit 1; fi
    test "$(cat /usr/sbin/cameshd)" = old-canonical
    test "$(cat /usr/sbin/wmeshd)" = legacy
    test "$(cat /etc/init.d/wmeshd)" = old-main
    test "$(cat /etc/init.d/wmeshd-root-ap)" = old-ap
    test "$(cat /usr/libexec/wmeshd-root-ap)" = old-helper
    test "$(cat /etc/config/wmesh)" = operator
    test -z "$(find /usr/sbin /etc/init.d /usr/libexec /etc/config -name "*.wmeshd-install.*" -print)"
    echo "PASS legacy transactional rollback"
  '
