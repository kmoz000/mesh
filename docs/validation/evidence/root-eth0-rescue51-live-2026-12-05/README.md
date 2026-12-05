# Root eth0 SSH rescue through relay .51: one bounded live trial

At 11:20–11:23 UTC on 5 December 2026, one temporary root `.38` INPUT
rule trial succeeded and was removed. No radio, bridge, route, power, UCI or
Dropbear configuration was changed. The root WAN, 6 GHz AP, `.39` primary,
and `.51` 6 GHz primary/5 GHz standby/wired fallback remained present.
[`observations.txt`](observations.txt) transcribes the nonsecret command
outputs shown in this session. The original terminal output was not tee'd
to disk, so these are operator-recorded readbacks rather than an
independently reproducible raw capture. [`SHA256SUMS`](SHA256SUMS) hashes
the saved transcript.

## Exact preflight

- Root boot `a01ba42e-d416-4c67-aec6-740f261a75d2`; `/etc/config/firewall`
  SHA-256 `c53d9d8f9b64e49c9303984d39315e73fd87c448d29f843e90c284015ab84c63`;
  `zone_wan_input` SHA-256
  `aba97dfe56085b3c94cb3a2e269708a123810dd8089d860799b6da4558648eae`.
- Root eth0 `192.168.24.250/24` unbridged, direct route to `.245`, ARP MAC
  `00:03:7f:ba:db:af`, Dropbear listening on `0.0.0.0:22001`; exact rule
  stage/state and procd service absent. Root WAN, `.39`, `.51` primary and
  `.51` wired probes each passed 1/1.
- `.51` boot `93863bf9-8cc2-4707-9277-6dede153739b`; eth5 `.245/24`
  with the same MAC, unbridged; metric100/300/500 defaults and both 6 GHz
  and 5 GHz WPA associations `COMPLETED`.
- The Mac established a loopback-only SSH tunnel through `.51` before the
  rule opened, and both existing host-key entries were pinned.

## Trial and cleanup

Root-owned temporary stage `/tmp/wmesh-root-eth0-rescue-51` had mode 0700;
actor/init had mode 0755 and SHA-256
`fc720a8092382ccfa32cdcf8c14b398f3241ecd1e72ad9a5255f7ca15ea49549` /
`23b1e8ad9fcfc1231ddea51a95a2384045932f94341281e039d188738946cfea`.
The actor returned `preflight_ok`, then `armed` with procd watcher PID 24237,
starttime 21234887 and the same root boot ID. Its initial status was
`rule=absent`, `watch=yes`.

One `open` returned `rescue=open`. The tagged rule appeared at position 2 in
`zone_wan_input`, before WAN reject, scoped to root eth0, `.51` source IP/MAC,
root destination IP, TCP22001 and conntrack NEW. The live counter showed
exactly one 60-byte TCP packet. A Mac SSH connection through `.51` then
authenticated with the pinned root host key; on root,
`SSH_CONNECTION=192.168.24.245 42182 192.168.24.250 22001` proved the
underlay ingress and destination.

`stop` returned `stop_requested`. An immediate `verify` was early because
the watcher removes the rule asynchronously; `status` still said present.
Two seconds later `status` said absent/stopped, `verify` returned
`verified_stopped`, and `disarm` returned `disarmed`. The Mac tunnel was
closed with its exact SSH control socket; the local listener disappeared.
No second `open` was attempted.

Independent postflight found the original firewall and chain hashes above,
no tagged rule, no procd watcher instance, `rule=absent`, `watch=no`,
`stopped=yes`, no quarantine, and the exact insert/delete/open/watch PIDs
exited or reused. Root eth0 remained unbridged; root WAN/6 GHz AP and 1/1
probes to `.39`, `.51` primary, `.51` wired and the Internet passed. `.39`
retained metric100 and its 6 GHz association. `.51` retained metric100/300/500,
both associations and unbridged eth5/STA interfaces.

The reviewed scripts and receipts remain inert in root tmpfs for audit;
there is no persistent firewall rule or enabled rescue service. This proves
one key-authenticated management connection through `.51` eth5 to root eth0
under the observed topology. It does not prove survival of a root reboot,
loss of `.51` management, or a permanent firewall configuration. Any
persistent allow requires a separate reviewed transaction.
