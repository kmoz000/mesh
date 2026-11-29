# T2 PTMP scheduler read-only visibility, 29 November 2026 UTC

The branch contained `tdma status` and `tdma plan` implementations but did
not dispatch the `tdma` command. The installed `22c49f1` binary on root
`10.255.255.38` rejected `tdma` as unknown. This candidate connects the
read-only commands and gates `apply`, `activate`, `reset`, and `disable` behind
`WMESH_TDMA_APPLY_EXPERIMENTAL=1`. The gate was tested on Linux.

A temporary ARM64 candidate binary was copied to `/tmp` on the root T2. The
local and device SHA-256 both matched
`cf1dc0d32f36d14e5bcd0fadb0c4441a99420fd5185db1ff42fc52ec4d47999c`.
The following commands ran without the experimental write gate:

```text
wmeshd tdma status -interfaces wmbh0
PTMP scheduler visibility: interfaces=1 stations=1
  if=wmbh0 sta=00:03:7f:12:1b:1b signal=-44dBm rx=1987.2M tx=4211.2M inactive=300000ms weight=unsupported/unreported

wmeshd tdma plan -interfaces wmbh0 -sample-ms 1000
enhanced PTMP plan: interfaces=1 stations=1 sample=1000ms apply=false
  if=wmbh0 sta=00:03:7f:12:1b:1b weight=256->192 active=false demand=256 efficiency=448 reliability=1024

wmeshd tdma apply -interfaces wmbh0
wmeshd tdma: tdma weight writes require WMESH_TDMA_APPLY_EXPERIMENTAL=1
```

The plan is a computation, not evidence that the driver can enforce a weight.
The station's airtime weight was absent from the driver readback; `ptmp.Apply`
requires exact readback and cannot pass its enforcement gate on this snapshot.
No station weight or native QSDK TDMA setting was changed. A separate
[guarded native TDMA attempt](qsdk-native-tdma-live-ab-2026-11-29.md) had
already received EIO when trying to disable the radio's TDMA configuration.
Neither interface supplies a qualified runtime scheduler actuator on this
firmware. The temporary binary was removed after the read-only check.

The installed `/usr/sbin/wmeshd` SHA-256 remained
`921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647`;
the root boot ID remained `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` and
`wmbh0` still had `qdisc noqueue 0: root refcnt 2`. These results are
contemporaneous SSH terminal readings, not a preserved raw terminal log.
