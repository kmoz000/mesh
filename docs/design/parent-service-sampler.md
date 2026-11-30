# Bidirectional parent service sampling

`backhaul.LinuxParentServiceSampler` implements the optional measured parent
trial gate. It is constructed only with `-parent-trial-experimental` and
`-parent-trial-measure-experimental`, plus explicit endpoint IP, port, path,
and byte count flags. An incomplete endpoint prevents installation. Without
these flags, legacy recovery trials are unchanged. The controller does not
enable adaptive exploration from the agent flag alone.

The dedicated LAN endpoint must accept an HTTP `POST` to the configured path
with an exact `N`-byte body and `X-Wmesh-Nonce`. It must consume the whole body
before returning status 204 with an empty body, the identical nonce in
`X-Wmesh-Nonce`, and `X-Wmesh-Received-Bytes: N`. This receipt proves that the
upload reached the endpoint before the timer stopped. A generic static-file
server does not satisfy this contract. The request uses `Content-Length: N`
and no chunked encoding.

The repository includes `cmd/wmesh-measure-endpoint` to serve this contract
on a chosen LAN host. Start it with explicit `-listen`, `-path`, and `-bytes`
values matching the agent flags; for example,
`wmesh-measure-endpoint -listen 192.0.2.1:8080 -path /probe.bin -bytes 4194304`.
It does not start with the router daemon or bind a public interface by default.

The same path must serve an immutable HTTP `GET` resource and honor
`Range: bytes=0-(N-1)` with status 206, exact `Content-Range`, exact `N`-byte
`Content-Length`, and the full body. `N` is fixed per sampler within 1–64 MiB.
Redirects, compression, short bodies, wrong ranges, wrong lengths, and missing
receipts fail closed. A sample's POST and GET share one three-second timeout
or the caller's earlier deadline. Baseline and target use the same endpoint,
path, and byte count. The sampler changes no association, address, or route.

Before, between, and after the transfers it checks the exact BSSID, SSID,
frequency, source address and source-specific route to the endpoint. Each
TCP connection binds its local address to that source. For a bridged STA,
the kernel next-hop neighbor and bridge forwarding database must identify
the station port. If either entry is cold at the initial check, one empty,
source-bound TCP connection may populate it. A known competing port fails
qualification. The sampler rechecks the path around the upload and download.

`UploadBps` counts acknowledged request bytes and `DownloadBps` counts
response bytes over their respective complete request intervals. `RTT` is
TCP connect time, a proxy that includes local scheduling and handshake
effects. The policy requires both directions and RTT, more than 10% gain in
the weaker direction, and at most 10% regression in each direction and RTT.
One sample is not a field-calibrated score; repeated hardware trials and a
stable endpoint are needed before adaptive selection can be claimed.

The separate controller flag `-auto-parent-degraded-explore-experimental`
allows a freshly degraded direct link to trial a rootward alternate even when
that alternate adds a hop. This flag also requires
`-auto-parent-experimental`. The agent must advertise the authenticated
`ServiceMeasureReady` readiness bit, which it sets only when the source-bound
measurement gate was configured successfully. The controller still verifies
the exact BSSID, AP owner, radio, security, current link, target rootward path,
and rollback eligibility. The trial's measured bidirectional comparison
determines commit or rollback; a scan signal or hop count does not stand in
for target throughput. This path is disabled by default and has no alternate-
parent hardware qualification yet.
For a non-root target, the controller also needs
`-remote-parent-proof-experimental` and fresh challenged parent-side station
readback; root-only AP readback cannot authorize or reconcile that switch.


The agent records the directive ID, BSSID, acknowledged upload and download
rates, and TCP connect latency for each successful measurement. When the
baseline transfer outlasts the candidate scan, the agent may perform one
passive scan on the instructed channel. The target must still pass its exact
BSSID, frequency, freshness and security checks before association.

## Exploring a slow service on a strong radio link

On the relay, `parent_service_budget_ms` sets the maximum acceptable TCP connection time to the configured measurement endpoint. The CLI equivalent is `-parent-trial-service-budget-ms`. Zero disables these checks. Values from 1 to 998 ms enable them when parent trials and the measured endpoint are configured. On the controller, `parent_degraded_trials` enables guarded exploration.

The relay opens one source-bound TCP connection per readiness cycle, normally every two seconds. It sends no application data on this connection. Three consecutive successful handshakes must each exceed the budget on the same verified parent path within six seconds. A failed connection, changed association or failed path check clears the evidence. The relay adds time spent in its readiness cache to the reported age. The controller also counts the time since it received that report. It logs the admission reason, observed radio conditions, minimum connection time and budget when it issues a trial.

A slow connection authorizes a comparison. Keeping the alternate still requires the measured upload and download, path ownership, fresh parent-side association proof and rollback checks described above. The optional probes and thresholds are local to the configured endpoint.
