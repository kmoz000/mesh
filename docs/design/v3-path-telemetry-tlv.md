# Bounded v3 path telemetry extras

`internal/pathtelemetry` supplies a pure encoder and parser for optional v3
Report extras. The existing v2 radio/link/position records and their bytes do
not change. A v3 Report places these extras after its fixed 16-byte path
outcome and a two-byte big-endian extras length. The raw extras are at most
**384 bytes**, within the 1,200-byte authenticated datagram limit.

Each TLV has an 8-bit type, 16-bit big-endian value length, and value. Type 1
is a **locally owned AP BSS** read from hostapd; type 2 is an **unassociated
candidate advertisement** from the supplicant's existing scan cache. The
different types are the source/trust distinction. Both carry radio index,
exact BSSID, frequency, AKM-known bit and AKM mask, PMF-known bit and PMF
mode, and SSID (1–32 bytes). A candidate additionally carries signal in dBm
and scan-cache age in milliseconds (0–30,000). No key, passphrase or SAE
password has a wire field. Unknown PMF and AKM remain explicitly unknown.

At most four owned BSS records and four candidates fit the bounded schema.
The encoder sorts them deterministically and refuses a payload exceeding the
384-byte budget. Duplicate BSSIDs, including an identity appearing as both
owned and candidate, are rejected. The decoder checks lengths and all fields,
rejects unknown critical TLVs (high type bit), and skips unknown noncritical
TLVs. It leaves its output unchanged on malformed input.

`APFromReadback` and `CandidateFromCache` convert the read-only hostapd and
supplicant observations, checking their freshness again at Report generation.
A cached candidate never becomes an authenticated owner or an eligible parent
from this TLV alone. Controller-side interpretation must also bind the Report
to the sender's authenticated NodeID, require unique owned BSSID claims,
corroborate advertised security and current reachability, and validate the
applied tree before any path directive. The current T2 root's hostapd
`GET_CONFIG` omits PMF. No active scan is issued.

The agent accepts an optional `PathTelemetrySource` that returns an already
cached snapshot when it builds a negotiated v3 Report. This callback must not
read sockets or initiate scans. Invalid snapshots fail Report construction;
v2 never calls the source. The controller parses TLVs before accepting the
Report challenge and rejects a fresh second node claiming the same owned AP
BSSID. It copies typed extras into the node view only after the authenticated
Report passes freshness checks. Candidate entries remain advisory. The daemon
refreshes the cache outside the Report hot path and issues no path directives.

For the opt-in T2 root AP cache, PMF may be corroborated from wmeshd's
generated `wmeshd-root-ap/hostapd.conf` or
`wmeshd-root-ap-wmbh1/hostapd.conf` runtime file when hostapd
`GET_CONFIG` omits it. The read-only worker requires the exact `wmbh0` or
`wmbh1` socket, root-owned private config and owner marker, matching sysfs phy,
config and socket creation times, and live `STATUS` BSSID, SSID, and frequency
that agree with the generated interface, SSID, channel, and control directory.
Any failed check leaves PMF unknown. It never reads a vendor AP config or
prints generated config text, which contains the SAE password.
