# Remote parent station visibility (v3 candidate)

An optional noncritical type-7 Report TLV carries at most eight authorized
hostapd station observations as `(AP BSSID, station MAC, age milliseconds)`.
The AP BSSID must also be an AP owned in the same authenticated Report. Older
v3 readers skip the TLV. The value has a fixed 14-byte body and no credential.

The agent's read-only telemetry worker collects the station list only from a
`wmbh0` or `wmbh1` socket with the exact private root-owned config, owner
marker and sysfs phy binding used by the managed AP. It re-reads the socket's
AP identity, accepts only hostapd `STA` details with authorized flags, inspects
at most 16 station list entries and publishes at most eight. Each observation
expires after three seconds. A failed read drops the previous observation on
refresh. Candidate scans and station readback stay off the packet loop.

The controller's read-only visibility check requires an authenticated,
nonstale parent Report with a nonzero boot and sequence, exactly one matching
owned AP BSSID, a station record for that BSSID no older than three seconds,
and an independent root-owned, root-boot-scoped NodeID-to-STA-MAC binding.
The parent cannot identify a child by inventing a NodeID in its Report.

**This is not post-trial outcome proof.** A later Report can retransmit a
station cache entry read before the child trial finished. Controller receipt
time must not be treated as the hostapd read time. Remote `CanObserve` and
`Observe` are therefore not wired into the automatic actor; its current
root-only parent proof remains the actuation gate. To resolve a remote parent
outcome, the controller needs a challenge issued after the terminal child
outcome, with a fresh parent-side hostapd read causally bound to that
challenge and authenticated to the parent boot/report sequence. Until then,
remote-parent trials fail closed before issuance.
