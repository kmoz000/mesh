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
