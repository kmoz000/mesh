# WantasticMesh security model

This document describes the WantasticMesh control protocol. It makes no
security claims for the router firmware, kernel, Wi-Fi driver/firmware,
hostapd, wpa_supplicant, or the wireless data plane.

## Transport

The control plane runs directly on Ethernet. Every datagram is carried in a
frame with the private EtherType `0x88B5`; discovery uses the locally
administered multicast address `03:57:4d:53:48:01`. Neither role needs a
pre-configured peer address: the controller learns an agent's MAC from its
Announce and the agent learns the controller's from the Query that answers
it. No IP addressing, UDP or TCP is involved.

## Protocol protections

The wire format is version 1. Version 0 is refused: it had no handshake
freshness and no session keys. Every header carries the sender's highest
supported version, authenticated, so a later format can be adopted once both
ends advertise it.

- Each configured node gets an independently generated 32-byte control key.
  The shared wireless network key is not a control-key derivation root and is
  used only for WPA3/802.11s credentials. Compromise of one leaf therefore does
  not disclose another leaf's control key.
- Datagrams use AES-256-GCM. The complete cleartext header is authenticated as
  additional data; the body is encrypted. Agent and controller directions use
  separate derived keys, and each process boot has a separate derived key.
- Announce and Query are sealed under a key derived from the control key.
  Report and Ack are sealed under a session key that also mixes in an X25519
  secret from ephemeral keys the two ends exchange in Announce and Query. The
  ephemeral keys live only in process memory, so a control key that leaks later
  does not open reports recorded before either process restarted.
- The codec refuses to seal a sequence at or below the last one it sealed
  under the same key, preventing accidental GCM nonce reuse. Retransmission
  reuses the already encoded bytes.
- Reports are accepted only for a fresh, one-shot controller challenge. Only an
  accepted Report pins an agent's boot.
- Liveness is dated by the controller's own clock, never by arrival. A Report
  advances a node's liveness to the time its challenge was issued. An Announce
  under the pinned boot must advance the sequence and echoes the newest
  challenge the agent has answered; if the controller remembers issuing it
  (the last eight per agent), liveness advances to that issue time, and
  otherwise the Announce only prompts a Query. A datagram held back and
  released after its sender died is therefore accepted but revives nothing.
- Only an accepted Report changes the address the controller uses for an
  agent. An Announce from another address draws a Query to that address.
- An Announce under any other boot is an unverified hint, and the controller
  stores nothing for it. It answers the source with a probe Query whose
  challenge is a cookie: a MAC over the agent id, boot, announced public key
  and issue time, under a secret that lives only in the running controller.
  The agent announces again at once, echoing the cookie; that Announce pins
  the boot, provided the cookie is at most 15 s old and was issued after the
  previously pinned boot was last proven alive. A restarted node returns
  within one round trip. Recorded Announces from old boots cannot exhaust,
  displace or misdirect anything, because there is no per-boot state; each
  costs one MAC and one reply. The controller remembers eight retired boot
  IDs per node and never accepts them again.
- A node that is alive but has had no Report accepted within the stale TTL is
  flagged as having stale telemetry.
- A Query names the agent's boot and the newest agent sequence the controller
  has authenticated. The agent answers only if that is its current boot and a
  recent sequence, and, for a controller boot it has not pinned, only if the
  echo is newer than any it has answered. A recorded Query therefore draws no
  Report once either side has moved on.
- An Ack names the boot and sequence of the Report it acknowledges, and the
  agent accepts it once, for its most recent Report only.
- A lost Query or Report is retried every half second four times, then with
  doubling waits up to six seconds; an Announce echoing a remembered challenge
  restarts the fast retries. The last eight challenges stay answerable, once
  each, so a slow Report is not stranded by the re-queries. An agent whose
  Report goes unacknowledged for 0.4 s sends one early Announce echoing the
  same challenge. A challenge is valid for 90 seconds.
- The controller accepts up to two control keys per agent at once, selected by
  key id, so a key can be replaced without a gap (see below).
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
- To rotate a leaf's control key, add a second line for that node in
  `agents.txt` with a new key id and the new key, restart the root, install the
  new key and key id on the leaf and restart it, then remove the old line.
- All nodes of one network must run the same wire version. Upgrade the root
  and its leaves together; a v0 node and a v1 node ignore each other.
- Keep management access and rollback outside the mesh path when changing radio
  configuration.

## Security limits

- Replay state is in memory, not persistent. After a controller restart, a
  captured old Announce can be accepted as an untrusted discovery hint, but it
  cannot produce the fresh challenged Report required to refresh topology or
  liveness. Recent boot history is bounded to eight entries while the process
  runs.
- Forward secrecy is per process lifetime, not per message: the ephemeral keys
  are replaced when a process restarts. Announce and Query bodies (public keys
  and sequence echoes) are protected by the control key only.
- Key rotation is an operator procedure with an overlap window, not an
  automated handshake. Replace affected per-leaf control keys and the wireless
  key after suspected compromise.
- The WPA3 backhaul and 802.11s credentials are derived from the single shared
  network key, so one compromised node exposes the wireless data plane of the
  whole network. Wireless credentials are shared per network, not per node.
- Compromise of the root's `agents.txt` exposes every control key. Compromise of
  one leaf exposes only that leaf's control key, although the separately shared
  wireless key still affects the WPA3/802.11s data plane on every node.
- A node holding a valid key can lie about its own telemetry. The controller
  authenticates origin, freshness, and integrity; it cannot prove that an
  authorized node's measurements are truthful.
- Discovery and authentication on the EtherType `0x88B5` link layer have no
  per-source rate limit. Each replayed Announce from an unproven boot costs
  the controller one MAC and one reply of about the same size, so an attacker
  obtains reflection without amplification. Link-layer filtering and
  management-plane isolation remain the defence against resource-exhaustion
  traffic.
- Control-plane encryption does not replace WPA3-SAE on the wireless backhaul
  or normal client isolation and firewall policy.

## Verification

`go test ./...` on the build host runs the security tests: ciphertext and
header tampering, wrong keys and senders, wire-version rejection, outbound
nonce reuse, Report, Announce, Query and Ack replay across agent and controller
restarts, traffic withheld and released after its sender died, challenge
expiry and reuse, retry backoff and superseded challenges, retired-boot
rollback, Ack correlation, key rotation overlap, session-key separation,
malformed lengths and counts, and fuzzed decoder inputs.

`tools/mesh3-validate.py` repeats the adversarial cases against real daemons
on a three-node container mesh: an impostor with a wrong key, an unknown node
id, recorded traffic replayed after a restart, recorded traffic replayed to
keep a dead node alive, and announces delivered only after their sender died.
Results are in [`validation/`](validation/).
