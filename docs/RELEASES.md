# Releases and firmware compatibility

WantasticMesh releases target T2 and similar AArch64 Qualcomm IPQ systems
running an OpenWrt or QSDK userland. Release builds are produced for ARM64;
the other architectures below are available as development builds.

WantasticMesh userspace source is licensed under the GPL-3.0. The kernel
modules under `kernel/` are GPL-2.0. Linux, Qualcomm firmware and vendor
driver libraries keep their original licenses and are never relabeled.

## Installing a release

```sh
curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh
```

The installer downloads the ARM64 binary from the release channel at
`wmesh.wantastic.app`, verifies that it is an ELF executable, checks it
against the published SHA-256 checksums, and installs it atomically as
`/usr/bin/wmeshd`. It writes a default configuration to
`/etc/wmesh/wmesh.conf` only if none exists, installs a procd service on
OpenWrt (or a systemd unit elsewhere) and never edits `/etc/config/wireless`.
A running daemon keeps executing its old binary until the operator restarts
the service. `sh get.sh --uninstall` removes everything the installer put in
place.

## Release pipeline

A `v*` tag on a tested revision runs the release workflow: it tests and vets
the Go code, builds the ARM64 binary with `CGO_ENABLED=0`, attaches SHA-256
checksums and a signed build-provenance attestation, and publishes a draft
release. Manual workflow runs produce downloadable build artifacts without
publishing. Checksums let the installer detect corruption; the attestation is
verified off-device. No signing key is stored in the repository.

`tools/release-build.sh arm64` produces the same archive locally.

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
  --userspace build/release/wmeshd-linux-arm64.tar.gz \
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
