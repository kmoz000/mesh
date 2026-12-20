# Capability-mode relay cold start

An OpenWrt 24.10.4 ARM64 guest (kernel 6.6.110) exercised three network namespaces and six mac80211_hwsim radios. B initially associated to A, and A forwarded to root C. All application traffic crossed Wi-Fi. B's UCI configuration specified the root address and omitted the source. The leaf had neither a station interface nor an IPv4 route to C when the installed init code assembled its command and environment.

| Binary | After the leaf source became available |
| --- | --- |
| Published v0.2.0-rc.5 | Source preflight failed at init. The agent joined A and pinged C, and its process arguments still omitted the parent worker after 15 seconds. |
| First fix | The original agent PID 28470 switched directly to C. Root recorded outcome 2 and authorized B. During observation 121/127 source-bound pings returned, with a 436.9 ms maximum inter-reply gap. |
| Final fix, eee38bc1 | The fixture withheld the IP address for another eight seconds after B associated to A. After assigning 10.77.0.3 to the station's bridge, B switched directly to C using PID 31647 with unchanged process start ticks. During observation 125/130 pings returned, with a 369.0 ms maximum inter-reply gap. Five fresh post-switch pings returned. |

The fixture used the production init and OpenWrt procd JSON generator. As simulated nodes share a single system procd, the leaf harness intercepted the final service registration and launched the exact generated argv and environment in the leaf namespace. It supplied the IPv4 address at the simulated lease event. The parent trial used the normal controller and relay executables, a source-bound forwarding probe, root-side station authorization, and controller reconciliation. Timing describes the guest run.

To reproduce in a disposable guest, stage the matching ARM64 binaries as `/root/ca-cold-rc5` and `/root/ca-cold-next` with execute permission, and their init scripts at the same paths with the suffix `-init`. Stage the repository's `tools/vlab/lab.sh` and `parent-switch.sh` in `/root/`, and the adjacent `relay-init.sh` at `/root/ca-cold-relay-init.sh`. Run `sh /root/lab.sh parent-cold-rc5` and `sh /root/lab.sh parent-cold-next`, then `sh /root/lab.sh down`. The original RC5 and first-fix receipts used immediate address assignment after association. The current fixture inserts the eight-second delay in both cases.

The published RC5 ELF SHA256 was `d30e7c0d5cff81b06c56d075f83918b2e62f9c30045336250e222f00dd9379cb` and the first-fix ELF was `52eb1d1328871abf502797312162a9ed14dbdb276818993c517e7b3411304a3d`. The final receipt includes both init and ELF digests. [RC5](rc5.txt) · [First fix](first-fix.txt) · [Final fix](final.txt) · [Six focused ARM64 tests](focused-tests.txt)
