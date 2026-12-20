# Releases and firmware compatibility

WantasticMesh releases target T2 and similar AArch64 Qualcomm IPQ systems
running an OpenWrt or QSDK userland. Release builds are produced for ARM64;
the other architectures below are available as development builds.

WantasticMesh userspace source is licensed under the GPL-3.0. The kernel
modules under `kernel/` are GPL-2.0. Linux, Qualcomm firmware and vendor
driver libraries keep their original licenses and are never relabeled.

## v0.1.0 supported scope

The remotely validated T2 profile is a two-node, single 6 GHz WPA3-SAE
backhaul control plane with deterministic link-health rules. The
[release scope and evidence](validation/v0.1.0-remote-scope.md) state what was
measured on both routers. MLO fault survival, wired client failover,
alternate-parent traffic recovery, and field AI prediction are experimental;
their passing software simulations are not physical traffic measurements.
The optional prediction model and advanced failover modes are disabled by
default. Operators should retain an independent recovery path when enabling
experimental modes.

## Installing a release

```sh
curl -fsSL https://aiwifimesh.wantastic.app/install/get.sh | sh
```

The installer downloads the ARM64 release archive and `SHA256SUMS` from the
repository's published GitHub release, requires a matching archive checksum,
checks the ELF and packaged binary hash, and installs it atomically. On
OpenWrt it installs `/usr/sbin/cameshd` and the packaged procd script, writing
the disabled default `/etc/config/wmesh` only when none exists. Other Linux
hosts use `/usr/bin/cameshd` and `/etc/wmesh/wmesh.conf`. It never edits
`/etc/config/wireless` or installs firmware-specific kernel modules.
On OpenWrt, all service payloads are staged and backed up before replacement;
the daemon binary is committed last, and a failed commit restores the prior
binary and service files. An existing UCI configuration is preserved.
A running daemon keeps executing its old binary until the operator restarts
the service. The existing `/usr/sbin/wmeshd` binary is retained for rollback;
the OpenWrt service name remains `wmeshd` to avoid a second daemon. To use the
legacy binary again, set `wmesh.global.daemon_bin=/usr/sbin/wmeshd`, commit
`wmesh`, then restart `/etc/init.d/wmeshd`. The root AP helper reads the same
setting. On systemd, set `WMESH_DAEMON_BIN=/usr/bin/wmeshd` in
`/etc/wmesh/wmesh.conf` and restart `wmeshd.service`.

## Release pipeline

A `v*` tag on a tested revision runs the release workflow: it tests and vets
the Go code, runs the current Ethernet control-plane, bridge-failover, and
routed-backhaul-failover container labs, builds the
ARM64 binary with `CGO_ENABLED=0`, attaches SHA-256 checksums and a signed
build-provenance attestation, and publishes a draft
release. Manual workflow runs produce downloadable build artifacts without
publishing. A draft release must be published before the one-line installer
can fetch it. Checksums let the installer detect corruption; the attestation is
verified off-device. No signing key is stored in the repository.
The on-device installer trusts the published HTTPS release and its checksum
file; it does not verify the provenance attestation on the router.

The [production readiness record](validation/production-readiness-2026-11-26.md)
lists hardware gates that CI cannot establish. A passing draft release is not
proof of AP-side MLO recovery or wired-uplink failover.

`tools/release-build.sh arm64` produces the same archive locally.
Each archive's `BUILD.txt` records its commit, whether the source tree was
dirty, the Go-input digest, a separate digest of all release and web-installer
inputs, and the packaged binary digest. The
commit alone does not identify a local build made from uncommitted edits.

## Build targets

| Artifact | Build target | Architecture |
|---|---|---|
| arm64 | Linux ARM64 | aarch64 (released) |
| armv7 | Linux ARM, GOARM=7 | armv7 |
| armv5 | Linux ARM, GOARM=5 | armv5/armv6 |
| mips / mipsle | Linux MIPS 32-bit, soft float | explicit `WMESH_ARCH` |
| mips64 / mips64le | Linux MIPS 64-bit, soft float | explicit `WMESH_ARCH` |
| amd64 | Linux x86-64 | x86_64 |

MIPS targets must match the userspace ELF class and endianness, not only the
kernel's `uname` string. A firmware is supported when it passes the
nl80211 and control-socket capability checks, runs the daemon on the device,
and meets the benchmark acceptance gates in the [technical paper](papers/).

## Platform integration bundles

`tools/bundle-platform.py` packages vendor IPKs unchanged alongside the
WantasticMesh userspace archive. The original notices and maintainer scripts
stay inside the vendor packages; the bundler never runs those scripts. The
manifest records full control metadata and SHA-256 hashes, and the vendor
components keep their own licensing.

```sh
python3 tools/bundle-platform.py \
  --packages /path/to/extracted/vendor-ipks \
  --userspace build/release/cameshd-linux-arm64.tar.gz \
  --output build/platform/t2-candidate.tar.gz \
  --profile t2-aarch64-kernel-5.4.213
```

Vendor packages are architecture-specific (AArch64 Cortex-A73) and bind to a
specific kernel ABI, hostapd/supplicant build and OpenSSL version; they are
not reused across the other build targets. The generic installer installs
only the WantasticMesh userspace. Public CI does not contain vendor packages.

`sh tools/t2-preflight.sh` inspects a T2 for the vendor bundle's dependency
prerequisites without changing the device. A nonzero exit identifies the
mismatch.
