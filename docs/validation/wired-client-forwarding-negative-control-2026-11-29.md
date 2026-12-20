# Local relay reachability is not client forwarding

The isolated Linux namespace [uplink lab](../../tools/uplink-lab.sh) now has a
negative control before its wired and simulated mesh failover sequence. It
places a disposable address on the relay bridge and takes both root-facing
veth peers down. A client namespace reaches the relay bridge at `10.77.0.254`
for 2/2 ICMP replies, while client traffic to the root address `10.77.0.1`
fails. The test then removes the relay address, restores both root-facing
peers and flushes the client neighbor entry before its usual end-to-end
forwarding baseline.

The [raw lab output](evidence/uplink-local-only/lab.txt) passed the full
20-second selector test. Its continuous client-to-root probe returned 115/120
replies across one simulated wired loss and return, with a 0.624-second
maximum interval between replies. The bridge selected only the simulated
mesh uplink after loss and only the wired uplink after return. The duplicate
relay LAN-address preflight still refused a mesh handoff. Raw output SHA-256:
`0301863e4b37b745c7e0aa34c0a2ded827db9d46b9db32f906cde83df1306306`;
lab script SHA-256:
`2d3feb1e0b6c98f114f49a49242ed2b06faf6215a3647e5bb963250cdc87d150`.

This lab proves the selector's behavior in Linux veth/bridge namespaces and
demonstrates why a relay-local DHCP lease or ping cannot certify forwarding
to the root. It does not contain a QSDK four-address station, an over-the-air
client, a physical Ethernet cable or a T2 wired-failover result. A device
trial must observe actual client-origin packets beyond the root while the
selected uplink and client association are independently read back.
