# Post-outcome remote parent proof, wire and verifier candidate

The optional v3 type-8 Report TLV encodes one `(controller exchange,
owned AP BSSID, station MAC, read age)` observation. Parsing requires the
same Report to contain that owned AP BSSID. The controller-side verifier also
requires a root-owned child NodeID-to-STA-MAC binding, exact parent boot,
sequence newer than the challenge's parent sequence, the exact challenge,
and a Report received after the controller issued it. A challenge can only
be constructed after the child terminal outcome. Cached type-7 station
visibility cannot satisfy this verifier.

The v3 Query now has an exact optional AP BSSID and STA MAC request after its
v2 prefix. A new explicit `BuildParentProofQuery` method emits this body only
to a pinned agent boot that has authenticated v3 Report telemetry. Ordinary
Queries and all v2 peers keep the v2 body and behavior. The agent queues the
authenticated request without socket I/O in the packet loop. Its dedicated
telemetry worker re-reads the owned AP identity and the named station from
hostapd **after** the request arrives, then tags that result with the Query
exchange. A failed read clears the proof, and the periodic station cache is
never retagged. Subsequent Reports can carry a proof for at most three
seconds. A Report sent immediately in answer to the challenge may contain no
proof if the worker has not finished yet; the normal two-second Query cadence
allows a later Report to carry it.

The controller actor has an injected remote proof
adapter. It treats an authenticated owned-AP Report plus an independently
bound station MAC as the ability to attempt a challenge, not as proof of a
completed switch. After a terminal child outcome it sends one exact v3 Query,
retains the encoded exchange, and retries that same packet at most twice at
one-second spacing. It resolves only after a later authenticated parent
Report carries the matching challenged proof. A lost or reordered Report,
wrong exchange, changed parent boot, timeout, or actor recreation leaves the
controller's pending command occupied. The actor globally serializes trials,
so a second child cannot replace an outstanding challenge. Software tests
cover those cases and the full Query → agent queue → later Report wire path.

The controller constructs this adapter only with
`-protocol-v3-experimental`, `-auto-parent-experimental`,
`-parent-stations-file`, and `-remote-parent-proof-experimental`. The last
flag installs an authenticated Query sender through the controller's learned
address book; a missing destination or failed send retains the challenged
exchange for bounded retry. Without it, runtime proof stays root-only.
No T2 router has been run with the remote flag. Software tests do not prove
RF association, link forwarding, or router-local rollback. Per-port
forwarding proof is also missing for bridged traffic; the existing gates
remain fail closed in that case.
