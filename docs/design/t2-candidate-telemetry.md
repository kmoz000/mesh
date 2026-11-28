# Read-only T2 backhaul candidate telemetry

The controller needs both an owned AP BSSID and a fresh observation of an
unassociated candidate before it may consider a new parent. This candidate
adds two bounded readback APIs; neither selects, scans for, or joins an AP.

`hostapd.Conn.ReadIdentity` reads only `STATUS` and `GET_CONFIG` for one AP
socket. It returns BSSID, SSID, frequency, advertised AKM and explicit PMF
readback. Missing PMF stays unknown; SAE alone does not prove PMF mode. On
the current T2 root, the observed `STATUS` and `GET_CONFIG` readbacks contain
the backhaul BSSID, SSID, 6595 MHz and SAE, but `GET_CONFIG` does not expose
`ieee80211w`/PMF. The identity is therefore **incomplete for a target
transaction** until a separate trusted PMF readback is implemented.

`backhaul.Link.CachedCandidates` reads only the already associated STA's
`STATUS`, `SCAN_RESULTS` and at most 16 `BSS <BSSID>` details. It skips the
current BSSID, requires exact SSID/frequency/BSSID agreement, and rejects a
cached BSS older than 30 seconds. The API deliberately sends no `SCAN`:
an active scan could interrupt the single T2 backhaul and needs a guarded
traffic trial first. The current relay cache listed only the associated
root BSS, with a BSS age around 2375 seconds; a completed association is
separate evidence and does not make that cached scan result fresh.

Scan security flags are advertisements, not authenticated AKM/PMF proof.
The result carries the flags and PMF-known bit explicitly. It does not map
a BSSID to a NodeID or prove association, reverse reachability, forwarding,
latency or capacity. A later protocol revision must carry each node's
authenticated AP identity and separately confirm security and end-to-end
traffic before any path directive can use a candidate.
