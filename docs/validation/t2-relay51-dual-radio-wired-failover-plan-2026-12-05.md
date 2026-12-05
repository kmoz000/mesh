# Relay .51 dual-radio probe-loss and wired overlay recovery — source-only plan

**Status: NO-GO for live fault injection.** This is a plan, not a staged or
executed trial. The existing .51 6 GHz metric-100 and 5 GHz metric-300
owners have each been tested separately. Simultaneous loss and fresh
Wantastic overlay management through eth5 have not been demonstrated.
The root eth0 SSH rescue trial proved only the last .51 eth5 → root eth0
hop while both .51 radios were healthy; see
[its evidence](evidence/root-eth0-rescue51-live-2026-12-05/README.md).
That root INPUT allow was temporary and removed. The opposite direction,
root → .51 eth5 TCP22001, has an existing narrow .51 INPUT allow and was
independently proven; it is the rescue direction for this trial. A
persistent root fw3 UCI allow for .51 → root is a separate NO-GO transaction.

## Read-only route and agent baseline

On .51, the expected defaults are 6 GHz `wmbhsta0` via `10.98.99.1`
metric 100, routed 5 GHz `wmbhsta1` via `10.99.99.1` metric 300, and
unbridged eth5 via `192.168.24.1` metric 500. The current Wantastic
endpoint is `172.239.44.171:51820` (`wg.wantastic.app`); the read-only
lookup selected `wmbhsta0` with source `10.98.99.2`. `wantastic0` is an UP
userland TUN with `10.255.255.51/32`; no `wg` CLI is installed on .51.
Neither a TUN address nor an existing SSH session proves the overlay will
survive the loss of both radio paths.

The installed `wantasticd status --json` exposes `running`,
`device_running`, `hub_reachable`, `hub_last_handshake` (Unix seconds),
`hub_handshake_age_sec`, `server_endpoint`, `tun_mode`, `tun_name`,
`rx_bytes`, and `tx_bytes`. A read-only sample on 5 December had
`running=true`, `device_running=true`, `hub_reachable=true`, endpoint
`172.239.44.171:51820`, TUN `wantastic0`, and a 7-second handshake age.
These are baseline observations; freshness during a fault must be measured
again. `hub_last_handshake` must advance after the fault begins, the age
must remain small, and both byte counters should be sampled as deltas.

## Proposed bounded observation

1. **Preflight without changes.** Pin .38/.51 boot IDs, both route-owner
   script hashes and procd PID/starttimes, exact route/association/guard
   ownership, firewall OUTPUT snapshot, endpoint DNS/IP, and the absence
   of prior fault tags. Verify .38 eth0 WAN and root 6 GHz AP, .39 primary,
   .51 eth5/6 GHz/5 GHz state, no bridge master, and three exact defaults.
   Save `ip -4 rule show`, `ip -6 rule show`, all relevant route tables
   referenced by those rules, and any packet marks used by Wantasticd;
   reject unfamiliar policy routing instead of assuming the main table
   controls the tunnel endpoint. Check the forced lookup from the eth5
   source as well as the unforced endpoint lookup.
   Establish fresh, pinned, key-only root → .51 eth5 SSH independent of
   `wantastic0`; verify the direct Ethernet route and SSH response in that
   direction. Root eth0 INPUT allow is not required for this outbound
   root-initiated rescue session. Do not infer .51 → root SSH reachability
   from this test.
2. **Arm local recovery before packet loss.** A procd-respawned .51 actor
   owns two unique, exact OUTPUT tags. It records boot ID, PID/starttime,
   interface ifindexes, monotonic deadline, insertion child receipts and
   the original OUTPUT chain hash. Prove actor liveness before inserting
   either rule. An independent root monitor checks WAN, root 6 GHz and .39;
   root → .51 eth5 SSH remains available throughout. No actor may change
   routes, radio configuration, IP addresses or bridge membership.
3. **Deny only the two gateway probes.** At positions 1 and 2 of .51 OUTPUT,
   ahead of the existing conntrack `RELATED,ESTABLISHED` ACCEPT, insert
   exact IPv4 ICMP echo-request DROPs:

   ```text
   -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request
   -o wmbhsta1 -s 10.99.99.2/32 -d 10.99.99.1/32 -p icmp --icmp-type echo-request
   ```

   Each gets a distinct transaction tag and counters. The second insertion
   must preserve the exact intended order, and a successful full OUTPUT
   snapshot must prove both tags occur exactly once in positions 1 and 2.
   Reject an existing overlapping rule. Interface/IP owner checks must be
   repeated after both inserts. The existing owners, not this actor, must withdraw their
   own metric-100 and metric-300 defaults after two failed probes. Keep
   this window short and device-local; a clock or SSH failure cannot extend
   it. A cleanup alarm is not a hard real-time guarantee if a kernel
   `iptables` operation hangs.
4. **Prove actual wired overlay use.** Require both tagged counters to rise,
   exact metric-100/300 absence, metric-500 presence and selection for
   `172.239.44.171`, source `192.168.24.245`, and unchanged unbridged eth5.
   Start a *new* key-auth SSH session to `10.255.255.51` after withdrawal
   from a proven **off-mesh origin** (for example the Mac over its separate
   public VPN/Internet path), disabling SSH connection reuse. A session
   originating on root .38 or another mesh node would not prove the WAN
   overlay path. Require the current .51
   `hub_last_handshake` to exceed the recorded fault start and remain fresh,
   with `hub_reachable=true`, `running=true` and `device_running=true`.
   A healthy tunnel may not renew its handshake in the short window; record
   **inconclusive** if it does not, without extending the fault deadline.
   Existing overlay packets or unchanged `hub_reachable` alone do not pass.
   For packet-path attribution, arm a separately reviewed, device-local
   bounded read-only capture on `.51` eth5 before the fault. It must record
   actual UDP packets to/from `172.239.44.171:51820` during the new SSH
   and end through its own exact PID watchdog even if host SSH dies. Match
   timestamps and packet direction to the fresh handshake and SSH; a route
   lookup alone is only an inference. Reject capture output lacking the
   pinned endpoint or showing packets only on a radio. No capture may alter
   interface state or promiscuity.
5. **Cleanup and restoration.** The .51 actor removes only its two exact
   rules, drains **both** late insert/delete child receipts, verifies both
   tags absent
   from a successful full OUTPUT read and the baseline chain restored.
   Then wait for two good probes per owner and exact metric-100/300
   restoration, with primary selected and metric-500 intact. Verify fresh
   root → .51 eth5 SSH, root WAN/.39/.51 health and no bridge master. Only
   after terminal cleanup proof may the ephemeral actor be disarmed.

Any owner identity change, foreign default, root or wired rescue loss,
quarantine, unreadable firewall/route state, insufficient timer margin or
failure to obtain a fresh overlay SSH makes the outcome **inconclusive**.
Do not widen firewall scope, remove routes directly, reload radios or
replay automatically. A fault test also needs a source-only/mock plus
disposable OpenWrt procd review of two-rule insert/stop races, partial
one-tag insertion, deletion of one tag before the other, watcher
SIGKILL/respawn, late children, hung delete and SSH loss before live GO.

## Persistent root allow is a separate gate

The temporary root rule has been removed. A boot-persistent fw3 allow
requires a fresh byte-for-byte backup of `/etc/config/firewall`, exact
candidate and baseline hashes, a transaction-bound boot guardian that
restores the original file if the initial authenticated .51 eth5 → root
eth0 proof fails, and disposable boot/crash tests. It must never delete
an already committed rescue rule simply because a later radio outage
prevents a new proof. No persistent rule or firewall reload is authorized
by this plan.
