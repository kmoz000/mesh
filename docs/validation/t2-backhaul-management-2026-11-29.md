# Temporary independent T2 management over backhaul

During the 29 November candidate rollout preflight, the relay's `wantasticd`
self-update stopped the overlay SSH path for roughly five minutes. The 6 GHz
backhaul stayed associated and forwarded source-bound ICMP. Relay Dropbear
already listened on TCP 22, but the relay INPUT firewall allowed only ICMP
from root `10.98.98.1` to relay `10.98.98.2` on `wmbhsta0`. Root Dropbear also
listened on TCP 22; root INPUT did not admit relay backhaul TCP 22.

The two temporary scripts add a single exact INPUT rule each, bound to source,
destination, ingress interface, TCP 22, and a trial-specific comment:

| Device | Rule | Script |
| --- | --- | --- |
| Relay | `10.98.98.1/32 → 10.98.98.2/32`, `wmbhsta0`, TCP 22 | `tools/t2-temporary-relay-backhaul-ssh.sh` |
| Root | `10.98.98.2/32 → 10.98.98.1/32`, `br-lan`, TCP 22 | `tools/t2-temporary-root-backhaul-ssh.sh` |

Each script first checks the exact address and active association, refuses an
existing identical rule or stale trial ID, and starts a detached router-local
watcher. The watcher removes its own rule after 900 seconds, on an explicit
`stop`, or on process exit. A reboot also clears the runtime firewall rule.
No UCI, persistent firewall, Dropbear, radio, or route setting changes. The
root and relay rules were armed as `live29` and independently verified using
host SSH proxy commands through the opposite router. Relay readback returned
`dev wmbhsta0` and root readback returned `dev br-lan`; both boot IDs and
running daemon SHA-256 remained unchanged. Both script `status` calls showed
an active detached watcher after the initiating SSH session exited.

For a new trial ID, copy each script to `/tmp`, then on the appropriate router:

```sh
sh /tmp/t2-temporary-relay-backhaul-ssh.sh arm TRIAL_ID
sh /tmp/t2-temporary-relay-backhaul-ssh.sh status TRIAL_ID
sh /tmp/t2-temporary-relay-backhaul-ssh.sh stop TRIAL_ID
```

Use the root script on the root with the same actions. Verify host proxy SSH
through the opposite router before installing a candidate. The alternate
path depends on the opposite router's overlay to reach the host, so it cannot
replace a physical console if both overlay tunnels fail together. A timed
rule does not make an unstable radio path safe by itself; preserve the
candidate's separate boot-durable rollback guard and traffic probes.
