# Wired carrier detection on a Linux bridge

Five paired trials in a disposable Linux ARM64 network namespace measured how quickly the relay noticed wired carrier loss and moved its bridge to the standby port. Both paths used the production uplink manager, actual Linux carrier and bridge operations, and three duplicate-address probes for one bridge IPv4 address. A veth represented Ethernet and a dummy netdev represented the already-ready wireless station. The test observed bridge membership locally. It did not measure Wi-Fi forwarding or client traffic.

Each trial brought the veth peer down about 30 ms into a 500 ms agent tick. Times start at the invocation of the peer-down command. This timing deliberately exercises a loss early in the polling interval. The polling delay on an operating relay depends on when the fault arrives.

| Trial | Poll detection (ms) | Kernel event detection (ms) | Poll verified handoff (ms) | Kernel event verified handoff (ms) |
| --- | ---: | ---: | ---: | ---: |
| 1 | 468.55 | 1.45 | 794.17 | 334.55 |
| 2 | 465.90 | 0.74 | 783.70 | 319.16 |
| 3 | 474.58 | 1.15 | 785.80 | 312.26 |
| 4 | 468.03 | 0.66 | 792.82 | 315.61 |
| 5 | 466.54 | 0.86 | 783.21 | 331.00 |
| Median | 468.03 | 0.86 | 785.80 | 319.16 |

The kernel event triggers a fresh carrier read on the configured port. Port ownership, station readiness and duplicate-address checks still apply. The existing tick continues to handle carrier-up events and health probes. Four scheduled healthy samples are still required to prefer wired again, and a carrier-up upstream failure still requires two failed health probes.

Run the regression on Linux inside a disposable network namespace with the ip command, CAP_NET_ADMIN and CAP_NET_RAW.

```sh
WMESH_TEST_WIRED_NETNS=1 go test ./cmd/wmeshd -run '^TestWiredCarrierLinuxHandoff$' -count=5 -v
go test ./internal/uplink -run TestCarrierEventNoiseCannotAdvanceHealthyDebounce
```

## Bridges with multiple IPv4 addresses

A second Linux namespace experiment assigned four IPv4 addresses to the relay bridge. The same manager polled every 500 ms in both arms, starting with the wired carrier down and the mesh interface ready. Time runs from process launch through the first tick and ends when sysfs shows that the mesh port alone belongs to the relay bridge.

| Duplicate-address probes | Three observed launch-to-handoff times | Median |
| --- | --- | ---: |
| Three rounds per address in sequence | 1,777 / 1,766 / 1,773 ms | 1,773 ms |
| Probe all addresses in each of three rounds | 849 / 844 / 840 ms | 844 ms |

An independent capture on the far side of the mesh veth counted three outgoing requests for each of the four addresses in every run. Assigning the fourth address to the far side caused the manager to refuse the switch and preserve wired ownership. The isolated bridge suite also passed with that duplicate on its fourth address. These timings measure Linux bridge selection; the previous table independently measures the event-driven wakeup.

The IPv4 gateway lookup and AF_PACKET protocol selection passed the uplink unit suite both on native Linux ARM64 and under big-endian Linux MIPS emulation. The MIPS run exercised address decoding and packet-protocol field encoding. It did not use physical MIPS radios.

## Hardware harness parity

The daemon and `tools/uplink-lab` both register `uplink.ListenWiredLoss` and run `Manager.CarrierLoss` on the same thread as their 500 ms policy tick. A separate run of the ARM64 harness in a disposable Linux network namespace observed three veth carrier events in 3.529, 0.845 and 1.449 ms after the peer-down invocation. The harness verified exclusive standby bridge membership in 327.075, 324.699 and 331.176 ms, respectively, with one LAN IPv4 address. Bringing the peer up and sending SIGTERM or SIGINT restored exclusive wired membership before the harness exited. These measurements used virtual Ethernet and a dummy standby netdev.
