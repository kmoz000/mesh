# .51 low-rate UDP route observer (source-only)

`t2-udp-route-observer.c` sends 1,200-byte UDP datagrams to the fixed
`198.18.0.1:52151` receiver target. It accepts optional duration (1–60
seconds; default 30) and rate (5–10 packets/second; default 5). Each datagram
uses a new, unbound UDP socket; `connect` selects a fresh source, and the
program logs `getsockname` before `send`. Only `10.98.99.2` and `10.99.99.2`
are allowed to send. The IP TTL is 1, so a packet for a missing root receiver
cannot normally be forwarded beyond the directly connected root.

The first 40 payload bytes are:

| Offset | Bytes | Meaning |
| --- | ---: | --- |
| 0 | 4 | ASCII `WMR1` |
| 4 | 1 | Format version 1 |
| 5 | 3 | Reserved zero |
| 8 | 8 | Random run nonce, big-endian |
| 16 | 8 | Sequence, big-endian, starting at 0 |
| 24 | 8 | Sender `CLOCK_MONOTONIC` nanoseconds, big-endian |
| 32 | 8 | Sender UTC nanoseconds, big-endian |

The remaining 1,160 bytes are zero. The CSV includes the same nonce and
sequence, attempted UTC/monotonic time, selected source and port, result,
payload length, and errno. A nonzero exit means at least one send failed,
used an unapproved source, missed a slot, or ended before all planned slots.

For a root capture, first verify the temporary `lo` /32 and exact INPUT
permit are active, then capture the two AP ingress interfaces separately:

```sh
tcpdump -i wmbh0 -n -tttt -s 128 -XX 'udp and dst host 198.18.0.1 and dst port 52151'
tcpdump -i wmbh1 -n -tttt -s 128 -XX 'udp and dst host 198.18.0.1 and dst port 52151'
```

In each UDP payload, locate hex `57 4d 52 31`; decode the nonce from the
following bytes 8–15 and sequence from bytes 16–23. Match these to the CSV.
The two root ingress captures, or a receiver that logs ingress ifindex and
nonce/sequence, are needed to establish the actual radio path. A sender
`sent` row only means the local kernel accepted the datagram. A missing
software capture can also reflect hardware offload, so it does not alone
prove packet loss. A route can change between `getsockname` and `send`, and
an allowed source address alone does not prove egress interface. The source
gate reduces accidental eth5 sends but cannot rule out a connect-to-send
reroute using an earlier Wi-Fi source. Cross-host
one-way latency requires a measured clock error bound; the CSV timestamps
alone do not supply it.

This source has not been built or deployed. Any build and receiver trial must
use a reviewed exact source hash and an isolated backup access path.
