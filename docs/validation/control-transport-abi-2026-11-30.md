# Mesh control traffic across Linux ABIs

The alpha.7 packet transport received a matching frame on three of eight target ABIs. Commit `de20583` passed on all eight. Both source versions used the same two-socket experiment. A process bound two AF_PACKET datagram sockets to the loopback interface, sent the same multicast payload with the mesh EtherType, and required an identical payload and the loopback ifindex within one second. This exercises production send and receive code with actual Linux sockets. ARM64 ran natively in Linux. The other seven target binaries ran under QEMU user-mode emulation on the same kernel. The measurements do not require a Wi-Fi radio.

| Architecture | Alpha.7 | Corrected |
| --- | --- | --- |
| ARMv5, ARMv7 | Failed | Passed |
| MIPS, MIPS little-endian | Failed | Passed |
| MIPS64 big-endian | Failed | Passed |
| MIPS64 little-endian, AMD64, ARM64 | Passed | Passed |

The receive path laid out a Linux message header using fixed 64-bit offsets. It now uses the target Go syscall definitions. The destination protocol, returned interface index and multicast membership now use the byte order required by Linux. Ancillary timestamps use the target's native word size. The release build runs the packet round trip and timestamp, byte-order and interface tests for each architecture. The scoped sender test also rejects a request to transmit on a different interface. [Transport regression](../../internal/transport/raw_scope_linux_test.go) · [Release workflow](../../.github/workflows/release.yml)
