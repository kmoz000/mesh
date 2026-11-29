# Read-only parent service sampling

`backhaul.LinuxParentServiceSampler` implements the existing
`ParentServiceSampler` interface for an optional adaptive parent trial. The
agent constructs it only with `-parent-trial-experimental` and
`-parent-trial-measure-experimental`, plus explicit
`-parent-trial-measure-ip`, `-parent-trial-measure-port`,
`-parent-trial-measure-path`, and `-parent-trial-measure-bytes`. The CLI
rejects an incomplete endpoint before installing a trial worker. The
sampler reads the current owned association immediately before and after each
sample, and rechecks the target's fresh candidate/security evidence after
the baseline transfer. A missing or inconclusive sample rejects or rolls
back the trial. Without these flags, the daemon does not construct or invoke
the sampler. The controller does not enable degraded-link exploration from
this agent flag alone.

The endpoint must serve an HTTP `GET` for one immutable resource and honor
`Range: bytes=0-(N-1)` with status 206, exact `Content-Range`, exact
`N`-byte `Content-Length`, and the full body. The caller chooses `N` once at
sampler construction, within 1–64 MiB. A 4 MiB transfer can be very short at
multi-Gbit/s Wi-Fi 6/7 rates, making connection and scheduling variance a
large part of the observation; choose a longer transfer when the trial
deadline and endpoint capacity allow it. Redirects, compression, partial
bodies, wrong ranges and wrong lengths fail closed. The sampler reads at
most `N` bytes and caps a sample at three seconds or the caller's earlier
deadline. Both baseline and target requests use the same destination,
resource and byte count. It generates traffic but changes no interface,
association, address or route.

Before and after the transfer it checks the exact BSSID, SSID and frequency;
the retained source address on the selected interface; absence of a bridge
master; and `ip route get <destination> from <source>` selecting the intended
interface and source. The HTTP connection binds its local TCP address to that
source. A bridged STA needs independent per-port path proof and is rejected.

`GoodputBps` counts response bytes over the complete request interval,
including setup overhead. `RTT` is TCP connect time, a path RTT proxy that
also includes local scheduling and handshake effects. One sample is not a
field-calibrated parent score; repeated hardware trials and a stable
dedicated endpoint are required before connecting this interface to live
adaptive selection.
