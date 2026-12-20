# Protected leaf handoff with continuous forwarded traffic

On November 30, 2026, an ARM64 OpenWrt guest moved a four-address leaf between two SAE/PMF front APs. Both Wi-Fi paths then traversed a second WDS link to the same root. A manual move request changed the selected front BSSID. The root bridge learned the same leaf endpoint MAC first on wmbh0.sta1 and then on wmbh1.sta1. Two reverse source-bound probes passed on each branch. Freezing the holder triggered independent restoration with both upstreams still authorized.

The leaf sent 160 ICMP requests, one every 50 ms, from 198.18.56.2 on ca-behind in the leaf endpoint namespace to 198.18.56.1 behind the root bridge. The root answered 145. The largest gap between received replies was 799.429 ms and the longest missing run was 15 requests. There were 22 confirmed replies before detaching A and 103 replies to traffic sent after verified B service. The count excludes packets within the clock anchor uncertainty at each boundary. This is the observed service gap at 50 ms sampling resolution in hwsim for an explicitly directed move.

The physical QSDK control was represented by a guest-only getter. The leaf read the expected shared value on the stock AP, the private upstream AP and its own new station before bringing the station up, starting its supplicant and moving to B. A separate run with the first getter returning zero refused the join and restored the leaf. The real guest kernel supplied the interface identities, WDS associations, FDB entries, route and ICMP records.

The November 30 T2 module has SHA-256 f29811c727b310f0cd77c4f00fa2ceedf5da5295ee6c8ad60e0dfe850cdf609e. Its vendor parameter 399 maps to athnewind/get_athnewind. In its getter at 0x101fc the accessor reads mask 1 from the physical device. In its setter, 0x176d8 calls wlan_rptr_vdev_ucfg_config and the case at 0x26fd70 selects the physical-device set/clear operation on that same mask. The stock configuration script sets it in global WDS mode. On the original physical failure it read zero. This receipt qualifies the leaf-side admission and observation procedure on the guest. The QSDK owner performs any shared policy changes.

## Reproduction

Build tools/t2-dual-wds24 and tools/t2-probe with CGO_ENABLED=0 GOOS=linux GOARCH=arm64, go build -trimpath -ldflags='-s -w'. In the private AP stage install them as leaf-hold and leaf-probe with mode 0700. Enable recording with the private mode-0600 file record-handoff containing the line 1. On the disposable guest, stage guard.source and leaf-guard as in tools/vlab/split-guarded-leaf.sh, then invoke tools/vlab/cohosted-parents.sh with CA_PARENT_LAYOUT=split-upstream, CA_PARENT_BOUNDED_LEAF pointing to that guest-side script and CA_LEAF_RADIO_POLICY=1. Use a fresh stage and CA_LEAF_RADIO_POLICY=0 for the refusal.

Collect state/leaf/handoff.json, handoff-move and handoff-b before stopping the leaf. Score the archive using python3 tools/t2-dual-wds24-ap/handoff.py DIRECTORY. All event timestamps use the endpoint kernel’s boot clock. A missing receipt or incomplete timing record gives no gap result.

| ARM64 ELF | SHA-256 |
| --- | --- |
| leaf-hold | 91701763e195c15030df177676a72c74354d3d66415ee538bf9c72bb40b1af6d |
| leaf-probe | c0b24eaa97683706ccd8f8bf72b5bf0d70ee46740f7c0c01b0277388d5c46e6d |
