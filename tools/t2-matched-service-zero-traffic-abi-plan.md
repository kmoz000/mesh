# Matched-service zero-traffic socket ABI candidate (source only)

This candidate adds `abi` to separate, newly built UDP and ICMP artifacts. It
does not change the archived production binaries or authorize a T2 run.

## Exact CLI and result

* UDP root: `udp abi tx A|B|C ROOT_BR_IFINDEX`
* UDP relay: `udp abi rx A|B|C 5|6 RELAY_IFINDEX`; A permits 6, B permits 5,
  C permits either path, and C must be invoked once per path.
* ICMP root: `icmp-rtt abi A|B|C ROOT_BR_IFINDEX`.

The UDP command uses the same production `init_flow` and `open_flow` as load:
fixed local IP and port, peer tuple construction, exact ifindex/name,
`SO_BINDTODEVICE` set/readback, local `bind`/`getsockname`, TX TTL=1 or RX
`IP_PKTINFO` set/readback, and nonblocking mode. C TX opens both sockets.
The ICMP command opens the same raw ICMP sockets as `probe` and now reads back
device binding, packet-info option, and bound local address. All `abi`
commands close sockets before a single `abi_ok` line. They call no
`sendto`, `recvmsg`, route/config write, or traffic loop. A failed bind or
option check returns 2, with no success line. These ports can briefly be
occupied; require exclusive stage ownership and no existing trial listener.

## Disposable qualification, no live run

Build separately hash-pinned static AArch64 normal and `T2_ABC_VM_FIXTURE`
artifacts in one serial hosted job. Check ELF machine/static linkage and
archive binaries/hashes. In official OpenWrt QEMU, create the existing
isolated root/relay 5G and 6G namespace topology with a VM sentinel and no
T2 interfaces. Run all valid A/B/C ABI roles, including both C RX paths;
assert exact one-line output, exit 0, zero packet send/receive counters,
socket/port absence and unchanged link/route/bridge state afterward. Mutation
cases: wrong ifindex, absent interface, wrong local address, occupied port,
raw-socket capability denial, `SO_BINDTODEVICE`/`IP_PKTINFO` failure, wrong
arm/path, and blocked output under independent exact-PID/start watchdog.
For no-packet proof, trace `sendto`, `sendmsg`, `recvfrom`, and `recvmsg` in
the disposable guest and require zero calls; also require zero observer UDP
and ICMP payloads. Preserve failure artifacts and terminal process receipts.

Before any target ABI proposal, review a new one-shot guard transaction:
fresh boot/nonce/PID/start and exact stage/service inventory, static artifact
SHA, independent 90s-or-greater receiver ownership, bounded root and relay
SSH/output/CPU, root WAN/.39/.51 wired health, no-loop route/bridge baseline,
and .51 storage/log headroom over the whole wall. The current .51 free-space
and Mac swap gates fail; no stage, upload, or socket run is approved.

This ABI mode would prove only that the kernel accepts socket creation,
binding, options, interface identity, and exact local tuple for that binary
and boot. It cannot prove radio egress, forwarding, UDP delivery, ICMP reply
path, packet parsing, offered-load fidelity, RTT, CPU under load, or a gain
from two links. Those remain separate guarded live measurements.
