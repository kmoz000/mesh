# Integrated T2 native backhaul and carrier failover, 29 November 2026

The root `.38` ran the production QSDK Multi-AP/WDS supervisor on a guarded,
private `ath4` 5 GHz BSS. Relay `.39` had a clean 5745 MHz/80 MHz phy2
trial window and **no** `csta88` netdev. The verified integrated ARM64
`cameshd` binary (SHA-256
`9f6fe0e80d2bb8d91d4bf649484cef9d269cf869fcc6a82e2fbde362cbd2746b`)
ran `backhaul form` with `-radio wifi1 -if csta88 -ssid camesh-trial-local
-bssid 0e:03:7f:12:41:41 -freq 5745 -4addr -multi-ap-backhaul
-key-file <private 0600 file> -timeout 15`. It created the station and
returned `associated` with exit code 0. Readback showed Linux/firmware MAC
`06:03:7f:12:46:46`, SAE `COMPLETED`, wiphy 2, `4addr: on`, QSDK WDS 1,
MAP 1, and backhaul STA type 128. Root confirmed authorized/MFP/WDS and
a dynamic `ath4.sta1` port in its isolated bridge. No credential is saved
in the evidence.

The integrated root also provided private DHCP at `198.18.88.4` to the
independent client MAC `02:ca:fe:88:00:03`. The client acquired
`198.18.88.3/29` over the isolated Ethernet VLAN. The relay then ran the
fixed production uplink Manager binary (SHA-256
`84d4775cd5558141a4b65054369638e78c99d536b5a56576fb50a62362be9375`)
with `-mesh-phy 2`, the native station, and a source-bound wired ARP health
target `198.18.88.1`.

Administratively bringing down **only the owned relay `eth0.4091` VLAN**
selected native `csta88` at 23:18:05 UTC; the previous binary had failed
this step on QSDK because sysfs `carrier` returned `EINVAL`. The new binary
logged a single wired ARP `network is down` probe error before selecting
WDS. The real DHCP client renewed its same `.88.3` address, `.88.4` server,
MAC, and 120-second lease at 23:18:06. All 20 source-bound TCP attempts
to the root's private port 5201 connected over WDS. Bringing the VLAN back
up selected `eth0.4091` at 23:18:20; DHCP renewed the same lease at
23:18:21 and all 20 wired TCP attempts connected. Root captured the
client's DHCP and TCP on the expected physical/WDS paths. The relay logs,
DHCP events and TCP CSVs are in
[`evidence/t2-integrated-native-2026-11-29/`](evidence/t2-integrated-native-2026-11-29/).
The independent root captures and cleanup proof are in
[`t2-native-dhcp-root-2026-11-29.md`](t2-native-dhcp-root-2026-11-29.md)
(root companion commits `3370678` and `ef1ecf7`).

The optional native TDMA throughput A/B/A trial was **not qualified**:
Manager had ended and relay VLAN remained in the client bridge, while root
FDB still pointed to Ethernet; root removed its VLAN midway through the
first iperf sample. That sample crossed changing paths and must not be
reported as Wi-Fi throughput. Neither radio's stock 30 Mbit/s TDMA cap was
changed.

The relay explicitly removed all trial links and namespace, restored its
stock 5580 MHz/80 MHz `ath1`, and verified unchanged boot ID, wireless
configuration hash, Ethernet carrier, management and 6 GHz routes, and
TDMA cap. Root used a separate watchdog for its production AP, DHCP and
VLAN fixture and restored them after the trial.

This validates shipped native backhaul formation and same-client DHCP/TCP
continuity through an administratively down isolated wired VLAN on these
T2s. It does not establish consumer roaming, physical cable removal,
uncapped client throughput, or unattended deployment to a production LAN.
