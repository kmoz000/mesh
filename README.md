# wmeshd — WantasticMesh

[Technical paper (PDF)](docs/papers/WantasticMesh-T2-Technical-Paper.pdf) · [Documentation](docs/DOCUMENTATION.md) · [wmesh.wantastic.app](https://wmesh.wantastic.app)

A pure-Go Wi-Fi mesh control plane with a custom kernel stack for fast
self-healing networks on Qualcomm IPQ and OpenWrt devices. 17,800 lines of Go
(zero external dependencies) plus 1,200 lines of GPL-2.0 C kernel modules.

> **Safe by design.** The installer and daemon are *additive only*: they never
> edit `/etc/config/wireless`, never run `wifi`, never reboot. The wireless
> backhaul is a **runtime** interface (gone on stop/reboot). Your production
> APs are left byte-for-byte unchanged.

```mermaid
graph LR
  WAN([WAN])
  subgraph ROOT["Root · Controller"]
    RC["wmeshd"]
    RBH(["Backhaul BSS<br/>wmesh-bh · 6 GHz · WPA3-SAE"])
  end
  subgraph NODE["Mesh node · Agent"]
    AC["wmeshd"]
    ABH(["Backhaul STA<br/>6 GHz"])
    FH(["Fronthaul BSS<br/>clients"])
  end
  WAN --- RC
  ABH ==>|"wireless backhaul"| RBH
  AC <-->|"report · plan"| RC
```

One node runs as **root** (controller); the others run as **agents**.

---

## Requirements

- **Device:** Qualcomm IPQ (IPQ5332, IPQ9574, etc.) or any OpenWrt device with cfg80211/mac80211
- **Radio:** a 6 GHz radio for the backhaul (other radios stay production APs)
- **Runtime:** Linux 5.4+, `nl80211`, `hostapd`/`wpa_supplicant` control sockets
- **To run a network:** one unique 32-byte control key per agent, one root (controller)
- **GPS (optional):** board GPS + vendor fix file for distance sync

Full details, diagrams and test results: **[docs/DOCUMENTATION.md](docs/DOCUMENTATION.md)**.

## Install

On each device, one line:

```sh
curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh
```

No `curl`? Most OpenWrt firmware has `wget`:

```sh
wget -qO- https://wmesh.wantastic.app/install/get.sh | sh
```

The installer detects your architecture (arm64, arm, mips, mipsle, amd64),
downloads the correct binary, and installs the service. It is re-runnable for
upgrades.

## Configure

Put the 32-byte wireless network key (64 hex chars) on every node, and
provision a unique 32-byte control key on every agent:

```sh
printf '%s' '<64-hex-network-key>' > /etc/wmesh/node.key && chmod 600 /etc/wmesh/node.key

# Agent (leaf):
wmeshd -role agent -controller <root-ip>:9735

# Controller (root):
wmeshd -role controller -listen :9735
```

## Verify

```sh
cat /tmp/wmesh-state.txt         # nodes, radios, measured links (RSSI), GPS
wmeshd status                    # daemon status JSON
```

## How it works

- **Custom kernel stack** (1,200 lines C): TPACKET_V3 ring buffer for zero-copy
  frame injection, CMD_FRAME BTM steering, genetlink control, vendor IE injection.
  GPL-2.0 kernel modules for ethertype filtering and generic netlink.
- **nl80211 event engine**: real-time MLME, scan and regulatory events via
  multicast groups, plus hostapd control socket listeners per AP interface.
- **Runtime backhaul**: the agent creates a STA vdev at runtime
  (`NL80211_CMD_NEW_INTERFACE`) and joins the root's backhaul AP with a derived
  WPA3-SAE key. No vendor tooling, no config edits.
- **Telemetry**: radios and links from standard nl80211; each measured link
  carries real RSSI. GPS adds position and inter-node distance.
- **Coordination**: the controller builds a last-known-good graph and runs
  channel planning + self-heal that respects the backhaul topology.

## Build from source

Requires Go 1.24+. No vendor SDK, sysroot, C compiler, or target libraries:

```sh
GOOS=linux GOARCH=arm64 go build -o wmeshd ./cmd/wmeshd
```

Cross-compilation works for all major OpenWrt architectures:
`arm64`, `arm`, `mips`, `mipsle`, `amd64`.

Run the test suite: `go test ./...` (326 tests, 22 benchmarks, 1 fuzz target).

## Layout

| path | what |
|---|---|
| `cmd/wmeshd` | daemon + CLI (run, controller, agent, backhaul, mesh, radio, status) |
| `internal/` | protocol, transport, controller, agent, coord, radio, nl80211, hostapd, steering, vendorie |
| `kernel/` | GPL-2.0 kernel modules (wmesh_ethertype, wmesh_genl) |
| `tools/` | cross-build, release, diagnostics |
| `web/` | docs webapp (wmesh.wantastic.app) |

## License

WantasticMesh userspace source is licensed under the
[GNU General Public License v3.0](LICENSE). The kernel modules
(`kernel/`) are licensed under GPL-2.0, as required for Linux kernel code.

The license does not relicense the Linux kernel, router firmware, Wi-Fi
firmware/driver, hostapd, wpa_supplicant, or any other separately distributed
runtime component. Use those components under their own licenses.
