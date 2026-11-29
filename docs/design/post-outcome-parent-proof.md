# Post-outcome remote parent proof, wire and verifier candidate

The optional v3 type-8 Report TLV encodes one `(controller exchange,
owned AP BSSID, station MAC, read age)` observation. Parsing requires the
same Report to contain that owned AP BSSID. The controller-side verifier also
requires a root-owned child NodeID-to-STA-MAC binding, exact parent boot,
sequence newer than the challenge's parent sequence, the exact challenge,
and a Report received after the controller issued it. A challenge can only
be constructed after the child terminal outcome. Cached type-7 station
visibility cannot satisfy this verifier.

**No live producer or actor wiring is enabled.** Current v3 Query has a fixed
body with no target BSSID or STA MAC. The agent answers it immediately using
the periodic telemetry cache. A Query sent after the child outcome can
therefore be answered with a station observation made before the outcome.
Tagging that old observation with the new exchange would create false proof.
The existing worker refreshes every ten seconds; simply using a later Report
receipt time does not establish read order.

The runtime protocol needs a bounded request carrying the exact parent BSSID
and independently bound STA MAC. After authenticating the request, an agent
worker must perform a new owned-hostapd `STATUS` and `STA` read **after** the
request, off the packet loop, and report the exact exchange only with those
fresh results. The controller must reject any missing, stale, duplicate,
wrong-boot or wrong-exchange response. A failed worker read must clear the
response rather than reuse the periodic cache. The request and response need
separate tests for controller restart, lost messages, reordered reports and
two children sharing one AP. Until this path and per-port forwarding proof
are implemented and hardware-qualified, remote parent trial issuance and
resolution stay fail-closed.
