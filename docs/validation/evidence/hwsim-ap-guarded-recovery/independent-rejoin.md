# Preserving an independently recovered AP association

The previous supervisor could disable an already forwarding two-link AP while acting on an earlier member fault. In the matched OpenWrt fixture the previous release issued two further BSS disables and lost 75 of 80 primary probes. The corrected supervisor kept the restored pair active and received all 80 probes.

| ARM64 binary and rejoin timing | Further AP-DISABLED events | Primary ICMP received/sent | Foreground result |
| --- | ---: | ---: | --- |
| Previous, after individual ENABLE | 2 | 5/80 | owned_mld_members_reset_verified |
| Corrected, during locked standby probe | 0 | 80/80 | owned_mld_protected_pair_preserved |
| Corrected, after individual ENABLE | 0 | 80/80 | owned_mld_protected_pair_preserved |

The guest ran OpenWrt 24.10.4, Linux 6.6.110, a hostapd 2.12-devel MLD with fixed BSSIDs on 2412/2437 MHz, and a separate 2462 MHz SAE standby. The fixture held one real standby ping, independently rejoined the protected two-link leaf, then released the ping. Fresh TCP from 198.18.78.2 via mld0 to 198.18.87.1:8080 returned HTTP 200 before release in all three rows. ICMP ran for two seconds at 25 ms intervals around release. After release, the corrected binary retained both authorized PMF member rows, station valid/active masks 0x3/0x3, and fresh HTTP 200. The packet window begins **after the controlled rejoin**. It does not measure the initial member outage.

The previous build used source 7f9b8f1d and SHA-256 cb3a1c0dece60bb185c6b8eaf378769705a3ebb0558e4d5658d495ea81293607. The corrected executable used the source committed in 1ee1550 and SHA-256 b66456e048ec0acf9b3d9ebe9cea7afdf9f2fcaf623e0f37760e773515be8065. The ARM64 recovery tests also passed on this guest.

A separate single-link reconnect attempt left an authorized row in hostapd while the station was disconnected, the kernel table was empty, and primary HTTP timed out. With the final code, independent kernel association, authorization and MFP all have to corroborate any member-preservation result. Another reconnect on this guest reestablished both links. We did not reproduce a forwarding single-member preservation result with the final binary. The unit regression covers that branch. An earlier, separate OpenWrt experiment recorded one authorized link and fresh primary HTTP. [Single-link evidence](../../hwsim-service-host-fallback-2026-11-30.md)

To repeat, provision the fixed-BSSID up-host guest described in this directory, run spec.sh with AP_RECOVERY_BACKEND=per_member, and put the chosen executable at STAGE/cameshd in a private directory. Run the script below first for locked and then after-enable. Give the previous executable its own stage and pass after-enable previous-reset. Each stage and guard directory is single-use. This experiment exercises the shipped opt-in root-ap mlo-recover CLI. Physical T2 single-link survival remains unverified. [Reproduction script](independent-rejoin.sh)
