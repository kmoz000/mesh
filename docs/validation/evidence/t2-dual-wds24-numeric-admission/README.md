# Numeric-name four-address station admission on T2

On 30 November 2026 the QSDK root accepted the numeric VAP unit in `cawds24` and created a station VDEV with firmware MAC 06:03:7f:12:15:15. The holder then refused the live readback. Its gate checks name, PHY, type, four-address mode, matching kernel and device MAC, and administrative DOWN status. This build emitted one combined mismatch message, so the retained output cannot distinguish which field disagreed. The kernel released the VIF when the holder closed. The second VIF was never requested, leaving simultaneous four-address station capacity unresolved.

The root verified its original operating channel, stock AP/PHY occupancy, boot, interface identities and wireless configuration digest. Its Ethernet ARP and 6 GHz IP checks passed before and after. The relay remained on channel 11, with zero stock AP clients. It received 12 of 12 source-bound 6 GHz ICMP replies across the trial. No station joined a BSS. No channel change was requested. The root removed the private stage after once more verifying restoration.

The exact source is c1a4b0c0, ARM64 holder SHA-256 2d710d02b69f10128a51c32c162e53ea3acf8158f3526d9a3493a1d27fe5f898, guard SHA-256 77a318fad7a8ab0ef651255ce926ae4ca54459f41a9472441645c8147aab4dd7.
