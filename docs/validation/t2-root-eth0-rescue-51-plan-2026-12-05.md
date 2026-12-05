# Root eth0 SSH rescue through relay .51 — one-shot trial completed

The reviewed one-shot trial completed and restored its baseline on 5 December;
see the [live evidence](evidence/root-eth0-rescue51-live-2026-12-05/README.md).
Its command output was transcribed from this session, not tee'd as an
original terminal capture. A persistent rule, repeat trial and claim of
root-RF-independent recovery remain **NO-GO** without separate review:
the test proved the final `.51` eth5 → root eth0 hop while both mesh radios
and `.51` management were healthy.

## Read-only baseline, 5 December

Root `.38` eth0 is `192.168.24.250/24`, unbridged and UP; `.51` eth5 is
`192.168.24.245/24`, unbridged and UP. Each route lookup chooses the direct
Ethernet port with the stated source address; each ARP cache resolves the
other MAC. Root Dropbear listens on `0.0.0.0:22001`. Root INPUT policy is
DROP and eth0 enters `zone_wan_input`; the only existing underlay SSH allow
is `.39` `192.168.24.252` to root `.250` TCP22, now a stale port. A single
`.51` eth5-bound ICMP probe got no reply; one TCP22001 connect got immediate
refusal. These observations are consistent with the WAN reject rule, not a
verified SSH rescue path.

Root `/etc/config/firewall` SHA-256 is
`c53d9d8f9b64e49c9303984d39315e73fd87c448d29f843e90c284015ab84c63`;
the complete `iptables -S zone_wan_input` snapshot SHA-256 is
`aba97dfe56085b3c94cb3a2e269708a123810dd8089d860799b6da4558648eae`.
Both are pinned by the draft actor. Recheck live boot, WAN/6 GHz service,
eth0 link/address/route, chain order, port listener, and `.51` eth5, primary
metric100, standby metric300, wired metric500 immediately before a trial.

## Narrow temporary trial

`tools/t2-root-eth0-rescue-51.sh` inserts exactly one tagged IPv4 rule at
position 2 in `zone_wan_input`, after the empty custom chain and before WAN
reject:

```text
-i eth0 -s 192.168.24.245/32 -m mac --mac-source 00:03:7f:ba:db:af -d 192.168.24.250/32 -p tcp --dport 22001 -m conntrack --ctstate NEW -m comment --comment wmesh-root-eth0-rescue-51-20261205 -j ACCEPT
```

No FORWARD rule, bridge membership, route, radio, Dropbear setting, UCI
change or firewall reload is involved. Stage the script as root:root 0755
The source MAC matches the root eth0 ARP record and `.51` eth5 address;
root `iptables -m mac` is available. MAC pinning narrows accidental access
on this shared Ethernet segment; SSH host-key and key authentication remain
the identity checks because a local MAC can be spoofed.
at `/tmp/wmesh-root-eth0-rescue-51/trial.sh` and the init file as 0755 at
`/tmp/wmesh-root-eth0-rescue-51/wmesh-root-eth0-rescue-51-watch` inside a
new root:root 0700 directory, with checked local/remote SHA-256. Do not
enable the ephemeral procd service at boot. Its respawning watcher is armed
and verified before insertion; a monotonic deadline requests removal after
25 seconds, with an exact child receipt and repeated rule-absence checks.
The opener and cleanup share an FD8 kernel flock so an arm expiry cannot
declare cleanup while insertion begins. The iptables child closes that FD;
the watcher may terminate only the exact stalled opener PID/start/cmdline
after deadline, then drains the child receipt before checking rule absence.
If child identity or iptables state becomes uncertain, retain a quarantine
receipt and the watcher for manual wired review rather than claim cleanup.

The intended order after an independent safety audit and disposable OpenWrt
fault test is `preflight` → `arm` → `open` → one `.51` eth5-bound SSH banner
and key-auth handshake to `192.168.24.250:22001` → one Mac SSH connection
proxied through `.51`, with a pinned root eth0 host key and root
`SSH_CONNECTION` proving source `.245`, destination `.250` → `stop` →
`verify` → `disarm`. Require root WAN and 6 GHz AP, `.39` primary, and
`.51` three route metrics and bridge absence before and after. Keep probe
traffic minimal; do not overlap radio survey. A failed SSH handshake is a
failed/inconclusive rescue validation even if the firewall rule counter rises.

For the Mac proof, first check that `127.0.0.1:22251` is free and that the
root's existing overlay host-key entry is pinned. Open a loopback-only SSH
tunnel through `.51` (the jump endpoint uses its management address; its
forwarded connection should leave eth5 as `.245`):

```sh
ssh -i /Users/kimo/.ssh/wantastic_t2_lab_rsa -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o ExitOnForwardFailure=yes -o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedAlgorithms=+ssh-rsa -p 22001 -L 127.0.0.1:22251:192.168.24.250:22001 -N root@10.255.255.51
```

In another shell, connect through that tunnel with the root's pinned host
key alias, and read only the socket identity:

```sh
ssh -i /Users/kimo/.ssh/wantastic_t2_lab_rsa -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o HostKeyAlias=10.255.255.38 -o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedAlgorithms=+ssh-rsa -p 22251 root@127.0.0.1 'printf "%s\n" "$SSH_CONNECTION"'
```

Require the root to report client `192.168.24.245` and server
`192.168.24.250`; close the exact tunnel PID after the readback. Forwarding
through `.51` and host-key alias behavior have not yet been proven for this
path, so connection failure is inconclusive and must not prompt a broader
firewall rule.

## Rollback and remaining gates

The automatic rollback removes only the exact owned tagged rule, then checks
its absence from a successful full chain listing. The original chain hash
must match after removal. The root `/etc/config/firewall` bytes are never
changed. If a future persistent allow is wanted, use a separate reviewed
UCI transaction with a fresh byte-for-byte backup; the November .39 backup
does not represent current state.

The initial live gate required independent review, disposable OpenWrt fault
tests and a fresh exact root/.51 preflight. Those gates were met for one
bounded trial. A persistent rule, a replay or a fault-injected live trial
remains outside this authorization.
The 25-second deadline is a removal trigger, not a guarantee against a
blocked kernel operation; quarantine requires operator recovery.

The `tools/test_t2_root_eth0_rescue_51_vm.sh` fixture pins the actor and
init hashes, requires a disposable OpenWrt/QEMU identity and root-owned VM
sentinel, and uses real procd with mocked iptables. It covers watcher
SIGKILL/respawn, a pre-receipt child released after opener death, and a
TERM-ignoring first delete. Hosted OpenWrt run 47513559267 passed all six
fault markers and the local five-case chain mock passed. The HUP case is a
caller surrogate, and the lock-order case uses a synthetic FD8 holder;
neither is a claim of real transport-loss or reboot survival.
