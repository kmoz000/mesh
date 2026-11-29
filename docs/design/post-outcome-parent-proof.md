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

**Live actor wiring remains disabled.** The actor must issue the exact Query
only after a terminal child outcome, retain the challenge across the parent
Report exchange, and resolve only after this verifier accepts an authenticated
matching proof. It must handle lost Queries and Reports, controller restart,
reordered reports, and two children sharing one AP without reusing an old
proof. Those end-to-end actor tests and hardware qualification are still
required. Per-port forwarding proof is also missing for bridged T2 traffic.
Remote parent trial issuance and resolution remain fail-closed until those
gates pass.
