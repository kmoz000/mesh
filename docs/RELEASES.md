# Releases and firmware compatibility

Current release scope: T2 and similar AArch64 Qualcomm IPQ/OpenWrt systems.
Only ARM64 archives are produced by release CI. Other architecture targets
remain available for development builds and are not supported releases.
An IPQ family match permits userspace installation; it does not validate
wireless capabilities or compatibility with the supplied vendor driver bundle.

WantasticMesh original userspace source is MIT licensed. Linux kernel modules,
Qualcomm firmware, and vendor driver libraries retain their original licenses.
They are not bundled or relabeled MIT. A full firmware bundle requires matching
SDK sources/build inputs, kernel ABI, driver/firmware versions, and redistribution
rights for each component. The supplied demo-expiring modules are not modified.

After a tagged release has passed CI and its draft has been published:

```sh
curl -fsSL https://raw.githubusercontent.com/kmoz000/mesh/main/install.sh | sh
```

For a reproducible version, use the installer from the same tag:

```sh
curl -fsSL https://raw.githubusercontent.com/kmoz000/mesh/v1.0.0/install.sh | WMESH_VERSION=v1.0.0 sh
```

`v1.0.0` is an example, not an existing release guarantee. The installer fails
if the release or checksum is unavailable. It installs without starting or
restarting the daemon, preserves existing configuration and saves the previous
binary as `/usr/sbin/wmeshd.previous`. Existing processes continue running their
old executable until the operator restarts the service.

The release workflow tests and vets the Go code, builds the ARM64 binary, adds
SHA-256 checksums and GitHub build provenance, then creates a draft release.
Manual workflow runs create downloadable CI artifacts without publishing.
Checksums detect corruption; the installer does not verify GitHub attestations
on-device. No private signing key is embedded in the repository.

The following build targets remain in the local build helper. Only the ARM64
row is currently released or accepted by the online installer.

| Artifact | Build target | Architecture mapping |
|---|---|---|
| arm64 | Linux ARM64 | aarch64 |
| armv7 | Linux ARM, GOARM=7 | armv7 |
| armv5 | Linux ARM, GOARM=5 | armv5/armv6 |
| mips / mipsle | Linux MIPS 32-bit, soft float | explicit WMESH_ARCH |
| mips64 / mips64le | Linux MIPS 64-bit, soft float | explicit WMESH_ARCH |
| amd64 | Linux x86-64 | x86_64 |

MIPS operators must match userspace ELF class and endianness, not just the
kernel's uname string. Successful cross-compilation does not establish QSDK
hardware support. Every firmware still needs nl80211/control-socket capability
checks, supported Go kernel ABI, a device execution test, and the benchmark
acceptance gates before it can be called supported. Production use also needs
validation of the service/config schema and forwarding behavior.

Build one archive locally using `tools/release-build.sh arm64`. Tagging a tested
revision with `v*` triggers the workflow; publication of the resulting draft
remains gated on the device and benchmark validation record.

## Platform integration bundles

The authorized supplied vendor IPKs can be packaged unchanged alongside our
MIT userspace archive using `tools/bundle-platform.py`. Original notices and
maintainer scripts stay inside the original packages; the bundler never runs
those scripts. The manifest records full control metadata and SHA-256 hashes.
These bundles have separate licensing for their vendor components.

```sh
python3 tools/bundle-platform.py \
  --packages /path/to/extracted/vendor-ipks \
  --userspace build/release/wmeshd-linux-arm64.tar.gz \
  --output build/platform/t2-candidate.tar.gz \
  --profile t2-aarch64-kernel-5.4.213-unvalidated
```

The local candidate built from the supplied third-party-mesh 2.0.1 archive contains four
IPKs: batctl, custom batman-adv, QCA Wi-Fi, and QCA hostapd/supplicant. It is not
an installable complete firmware dependency closure. In particular:

- The supplied hostapd/supplicant package requires `libopenssl3`; observed T2
  firmware provides `libopenssl1.1`.
- Driver packages require `kmod-cfg80211-internal` and additional QCA modules;
  exact package availability, module vermagic and exported symbols need checking.
- Package architecture is AArch64 Cortex-A73. These binaries cannot be reused
  in the ARM32/MIPS/x86 userspace releases.
- No demo-expiration patch or license-header replacement is performed.

The generic installer installs only our userspace release. Platform archives
are local integration candidates until firmware compatibility and recovery
are tested. Public CI does not contain the private supplied vendor packages.

Run `sh tools/t2-preflight.sh` on a candidate T2 to inspect the supplied vendor
bundle's dependency prerequisites without changing the device. A nonzero exit
reports a known mismatch. Passing this check still requires module ABI and
physical service validation before installing the vendor packages.
