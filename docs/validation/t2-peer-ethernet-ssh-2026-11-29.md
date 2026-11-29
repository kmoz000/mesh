# Peer Ethernet SSH recovery on the T2 pair

On 29 November 2026, through 21:02 UTC, each router authenticated to its peer through TCP port 22 on Ethernet in two separate connections. The host opened each connection using a TCP forward on the source router's existing management SSH session. The host pinned the destination SSH key to its existing trusted router entry. The destination returned its boot ID, Ethernet MAC and the accepted socket tuple from `SSH_CONNECTION`.

| Source on eth0 | Destination on eth0 | Successful TCP source ports | Destination boot ID | Destination eth0 MAC |
| --- | --- | --- | --- | --- |
| Root 192.168.24.250 | Relay 192.168.24.252 | 46226, 54680 | `ca6c9a17-1b59-4e82-9844-dee69d2c5a70` | e0:5d:54:4b:e5:de |
| Relay 192.168.24.252 | Root 192.168.24.250 | 46290, 46464 | `f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35` | e0:5d:54:4b:e6:d1 |

Before testing, each router reported its expected address on eth0, carrier 1 and a directly connected source-specific route to its peer through eth0. Each ARP entry matched the peer's separately read MAC and became REACHABLE after the first SSH pair. One intervening connection attempt emitted a password rejection and closed the SSH forward. A fresh connection then succeeded. The trial used the existing radio and network configuration throughout.

The relay session accepted the host's first leg from 10.255.255.44 to 10.255.255.39 on wantastic0. Its return route selected wantastic0. The relay's only IPv4 default selected eth0 through 192.168.24.1. Inspection of the running wantasticd process's socket inodes showed wildcard unconnected UDP sockets and loopback TCP sockets. These records contain no peer endpoint that ties the host's specific overlay session to eth0. The host routed direct 192.168.24.252 through utun5 and the direct SSH attempt reported network unreachable. Host-to-relay overlay followed by relay-to-root Ethernet SSH therefore works while that first session is available. Recovery from a shared overlay outage remains unproven.
