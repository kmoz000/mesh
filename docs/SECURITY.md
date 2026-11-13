# WantasticMesh security model

This document describes the private WantasticMesh control protocol. It does not
make security claims for the router firmware, kernel, Wi-Fi driver/firmware,
hostapd, wpa_supplicant, or the wireless data plane.

## Protocol protections

- Each configured node gets an independently generated 32-byte control key.
  The shared wireless network key is not a control-key derivation root and is
  used only for WPA3/802.11s credentials. Compromise of one leaf therefore does
  not disclose another leaf's control key.
- Datagrams use AES-256-GCM. The complete cleartext header is authenticated as
  additional data; the body is encrypted. Agent and controller directions use
  separate derived keys, and each process boot has a separate derived key.
- The codec refuses to encode a non-increasing sequence for the active outbound
  sender/boot/direction, preventing accidental GCM nonce reuse. Retransmission
  must reuse the already encoded bytes.
- Reports are accepted only for a fresh, one-shot controller challenge. Acks
  must echo the challenge of the agent's most recent report.
- Announce, Query, Ack, and Report sequences are replay checked. The controller
  remembers eight retired boot IDs per node to reject recent boot-window
  rollback attempts while preserving bounded memory.
- The wire size is capped at 1200 bytes. Report radio, link, and position counts
  are checked before fixed-size decoding, and trailing or truncated data is
  rejected.

## Operational requirements

- Generate the network master key from a cryptographically secure random
  source. Store it at `/etc/wmeshd/net.key`, owned by root and mode `0600`.
- Generate a different control key for every leaf. Store it on that leaf at
  `/etc/wmeshd/control.key` and in the root's `/etc/wmeshd/agents.txt`; both
  files must be owned by root and mode `0600`.
- Give every node a stable, unique node ID. Do not reuse an identity and key on
  two live devices.
- Boot IDs and challenges depend on the operating system random source. Failure
  or deterministic replacement of that source invalidates replay and nonce
  assumptions; repeated challenges fail closed when detected.
- Keep management access and rollback outside the mesh path when changing radio
  configuration.

## Security limits

- Replay state is in memory, not persistent. After a controller restart, a
  captured old Announce can be accepted as an untrusted discovery hint, but it
  cannot produce the fresh challenged Report required to refresh topology or
  liveness. Recent boot history is bounded to eight entries while the process
  runs.
- The protocol has no forward secrecy and no automated key-rotation handshake
  yet. Replace affected per-leaf control keys and the wireless key operationally
  after suspected compromise.
- Compromise of the root's `agents.txt` exposes every control key. Compromise of
  one leaf exposes only that leaf's control key, although the separately shared
  wireless key still affects the WPA3/802.11s data plane on every node.
- A node holding a valid key can lie about its own telemetry. The controller
  authenticates origin, freshness, and integrity; it cannot prove that an
  authorized node's measurements are truthful.
- UDP discovery and authentication do not currently include per-source rate
  limiting. Network-layer filtering and management-plane isolation remain
  important against resource-exhaustion traffic.
- Control-plane encryption does not replace WPA3-SAE on the wireless backhaul
  or normal client isolation and firewall policy.

## Verification

Run `go test ./...` on the build host. Security-focused tests cover ciphertext
and header tampering, wrong keys and senders, outbound nonce reuse, report and
Announce replay, challenge expiry/reuse, retired-boot rollback, Ack correlation,
malformed lengths/counts, and fuzzed decoder inputs.
