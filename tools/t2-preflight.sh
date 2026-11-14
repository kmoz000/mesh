#!/bin/sh
# Read-only check for the supplied T2 vendor candidate. Never installs packages.
set -eu
blocked=0
check() {
 if "$@"; then return 0; fi
 blocked=1
}
[ "$(uname -m)" = aarch64 ] || { echo 'BLOCK: requires AArch64'; blocked=1; }
[ "$(uname -r)" = 5.4.213 ] || { echo 'BLOCK: candidate was supplied for kernel 5.4.213'; blocked=1; }
command -v opkg >/dev/null || { echo 'BLOCK: opkg required'; exit 1; }
echo 'Kernel package identity:'
opkg status kernel | sed -n '/^Package:/p; /^Version:/p; /^Architecture:/p'
installed() {
 if opkg status "$1" 2>/dev/null | grep -q '^Status: .* installed$'; then
  printf 'PRESENT: %s\n' "$1"
 else
  printf 'BLOCK: missing installed dependency %s\n' "$1"
  return 1
 fi
}
for pkg in libc libgcc1 librt libnl-tiny1 libopenssl3 libnl200 wireless-tools kmod-crypto-crc32c kmod-lib-crc32c kmod-cfg80211-internal libroxml2 qca-cfg80211 kmod-qca-cnss qca-sal-rule kmod-bonding kmod-qca-nss-ppe-vp kmod-qca-nss-ppe-ds; do
 check installed "$pkg"
done
if command -v iw >/dev/null; then
 echo 'Advertised radio interface modes:'
 iw list | sed -n '/Supported interface modes:/,/Band [0-9]/p'
fi
echo 'Package presence and kernel version do not establish driver ABI compatibility.'
echo 'Module vermagic/symbol checks, firmware pairing and recovery testing remain required.'
[ "$blocked" = 0 ] || exit 1
