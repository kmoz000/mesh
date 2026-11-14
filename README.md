# mesh — WantasticMesh

[Technical paper (PDF)](docs/papers/WantasticMesh-T2-Technical-Paper.pdf) · [T2 release guide](docs/RELEASES.md)

A tiny, MIT-licensed mesh control plane for Qualcomm **T2** routers (IPQ95xx).
The supplied firmware includes QCA EasyMesh components, which should own the
T2 backhaul. WantasticMesh (`wmeshd`) provides authenticated policy and
telemetry. Its 802.11s path is unavailable on the current T2 driver. AP/STA backhaul
remains a separate supported interface model requiring validation of the
current pure-Go adapters.

> **Safe by design.** The installer and daemon are *additive only*: they never
> edit `/etc/config/wireless`, never run `wifi`, never reboot. The wireless
> backhaul is a **runtime** interface (gone on stop/reboot). Your production
> (PMTP) APs are left byte‑for‑byte unchanged — the installer proves it by
> comparing the `wireless` config checksum before and after.

```mermaid
graph LR
  WAN([WAN])
  subgraph ROOT["Root · Multi-AP Controller"]
    RC["wmeshd"]
    RBH(["Backhaul BSS<br/>wmesh-bh · 6 GHz · WPA3-SAE"])
  end
  subgraph NODE["Mesh node · Multi-AP Agent"]
    AC["wmeshd"]
    ABH(["Backhaul STA<br/>6 GHz"])
    FH(["Fronthaul BSS<br/>clients"])
  end
  WAN --- RC
  ABH ==>|"wireless backhaul"| RBH
  AC <-->|"report · plan"| RC
```

One node runs as **root** (controller); the others run as **leaves** (agents).
For the supplied T2 firmware, retain the vendor QCA EasyMesh backhaul and
integrate WantasticMesh through verified APIs. Standalone runtime AP/STA and
802.11s modes apply only to drivers exposing the required capabilities.

---

## Requirements

- **Device:** Qualcomm T2 (IPQ9574), OpenWrt/QSDK with **procd** + **UCI**, `aarch64`/**musl**, `root` access.
- **Radio:** a 6 GHz radio for the backhaul (other radios stay production APs).
- **Runtime interfaces:** Linux `nl80211`, a running `hostapd`/`wpa_supplicant`
  control socket, and the normal kernel/firmware Wi-Fi stack. `wmeshd` does not
  dynamically link vendor libraries.
- **To run a network:** one unique 32-byte control key per leaf, one **root**
  (controller), and a supported backhaul API. The standalone wireless key is
  needed only for compatible experimental driver paths.
- **GPS (optional):** the board's GPS + its vendor daemon's fix file.

Full details, diagrams and test results: **[docs/DOCUMENTATION.md](docs/DOCUMENTATION.md)**.

## Install

On each T2, one line (the installer is additive — it prints the `wireless`
checksum before/after and aborts if they differ):

```sh
curl -fsSL https://raw.githubusercontent.com/kmoz000/mesh/main/install.sh | sh
```

No `curl`? Most T2 firmware has `wget`:

```sh
wget -qO- https://raw.githubusercontent.com/kmoz000/mesh/main/install.sh | sh
```

It downloads `/usr/sbin/wmeshd`, a procd service, and a default **disabled**
config. (Offline / from a clone: `sh install/install.sh`. Many nodes at once:
see *Fleet deploy* below.)

## Configure

Put the 32-byte wireless network key (64 hex chars, shared only for WPA3/802.11s)
on every node, and provision a different random 32-byte control key on every
leaf. A compromised leaf must never possess a derivation root for its peers:

```sh
printf '%s' '<64-hex-network-key>' > /etc/wmeshd/net.key && chmod 600 /etc/wmeshd/net.key

# --- a LEAF (relay) ---
printf '%s' '<unique-64-hex-control-key>' > /etc/wmeshd/control.key && chmod 600 /etc/wmeshd/control.key
uci set wmesh.global.role='relay'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-leaf-node-id>'
uci set wmesh.global.controller_id='<32-hex-root-node-id>'
uci set wmesh.global.controller_addr='<root-ip>'        # optional, for routed backhauls
uci set wmesh.global.backhaul_ssid='wmesh-bh'           # enables the wireless backhaul
uci set wmesh.global.backhaul_radio='wifi2'             # the 6 GHz radio
uci set wmesh.global.backhaul_bssid='<root-AP-bssid>'   # optional lock
uci set wmesh.global.backhaul_freq='6595'               # optional (ch 129)
uci set wmesh.global.gps='1'                            # optional GPS distance sync

# --- OR, on EVERY node, enable secure 802.11s multi-hop ---
uci set wmesh.global.mesh_id='wantastic-mesh'
uci set wmesh.global.mesh_radio='wifi2'
uci set wmesh.global.mesh_freq='6595'
uci set wmesh.global.mesh_bridge='br-lan'               # optional L2 client transit

# --- the ROOT (controller) ---
uci set wmesh.global.role='root'
uci set wmesh.global.net='<16-hex-network-id>'
uci set wmesh.global.id='<32-hex-root-node-id>'

# Allowlist every leaf on the root, copying that leaf's unique control key.
# Format: node-id key-id control-key (key ID 1 is the default).
printf '%s\n' '<32-hex-leaf-node-id> 1 <same-unique-64-hex-control-key>' > /etc/wmeshd/agents.txt
chmod 600 /etc/wmeshd/agents.txt

# then, on every node:
uci set wmesh.global.enabled='1'
uci commit wmesh
/etc/init.d/wmeshd start
```

> **Migration from the earlier two-field allowlist:** generate a new unique
> control key for every leaf, install it as `/etc/wmeshd/control.key`, and add
> the same key as the third field of that leaf's root allowlist entry. The old
> `<node-id> <key-id>` format is intentionally rejected; do not derive control
> keys from the shared wireless `net.key`.

Start without `mesh_bridge` for the RF test. Bridging extends one Layer-2
broadcast domain across the mesh; avoid parallel wired paths unless STP has
been intentionally configured and validated.

## Verify

```sh
# on the root:
cat /tmp/wmesh-state.txt         # nodes, radios, measured links (RSSI), GPS pos/distance

# on a leaf:
iw dev wmbhsta0 link             # shows "Connected to <root AP>  signal -44 dBm"

# in 802.11s mode, on any node:
wmeshd mesh status -if wmesh0    # active state and directly peered MPs
```

## Uninstall

```sh
sh install/uninstall.sh          # stops the daemon, removes the runtime backhaul + service
```

Your `/etc/config/wireless` is never touched; the uninstaller confirms the
checksum is unchanged.

---

## Root AP (once per network)

The root's `wmesh-bh` backhaul AP is created as an additive hostapd BSS on the
6 GHz radio (WPA3‑SAE, bridged to `br-lan`). It is set up once per network and is
not part of the per‑node installer. See
[docs/DOCUMENTATION.md](docs/DOCUMENTATION.md).

## Fleet deploy (from your laptop)

```sh
./install/deploy.sh root@10.0.0.11 root@10.0.0.12 ...
```

For older T2 firmware that needs legacy SSH algorithms, set `SSH`/`SCP` (and
`SSHPASS`) first — see the header of `install/deploy.sh`.

## Build from source

A prebuilt Linux/AArch64 binary ships in `install/bin/wmeshd-aarch64`. Rebuilding
requires only Go 1.24 or newer—no vendor SDK, sysroot, C compiler, or target
shared libraries:

```sh
tools/build.sh install/bin/wmeshd-aarch64
```

Run the complete host-side test suite with `go test ./...`. The bounded
simulator exercises encrypted controller/agent convergence at 128 nodes; this
is a software scale test, not a claim that 128 physical radios have been
validated.

## How it works

- **Experimental backhaul** — on compatible drivers the leaf creates a STA vdev at runtime (`NL80211_CMD_NEW_INTERFACE`)
  and joins the root's `wmesh-bh` AP with a key both sides derive from the network
  key. No vendor tooling, no config edits.
- **Experimental multi-hop** — compatible drivers can create a secured 802.11s mesh-point vdev;
  Linux performs HWMP path selection/forwarding, while wmeshd manages SAE,
  lifecycle, peer telemetry, recovery, and optional bridge membership. The
  current T2 driver does not advertise mesh-point mode; use QCA EasyMesh there.
- **Telemetry** — radios and links come from standard nl80211; each measured link
  carries real RSSI. GPS (optional) adds position and inter‑node distance.
- **Coordination** — the controller builds a last‑known‑good graph and runs a
  channel‑planning + self‑heal engine that respects the backhaul.

Full design, diagrams and test results: [docs/DOCUMENTATION.md](docs/DOCUMENTATION.md).
The implementation/validation boundary and remaining work are tracked in
[docs/FEATURES.md](docs/FEATURES.md).

## Layout

| path | what |
|---|---|
| `cmd/wmeshd` | the daemon + CLI (`run`, `controller`, `agent`, `backhaul`, `mesh`, `radio`, `status`) |
| `internal/` | protocol, transport, controller, agent, coord, radio, nl80211, hostapd, backhaul, meshpoint, gnss |
| `install/` | the additive installer, procd service, default config, prebuilt binary |
| `tools/` | dependency-free Go cross-build and diagnostics |

## License and clean-room boundary

WantasticMesh's project-authored userspace source is available under the
[MIT License](LICENSE). It is an independent implementation built on documented
Linux and daemon interfaces; no third-party demo binary or expiry mechanism
is incorporated.

The license does not relicense the Linux kernel, router firmware, Wi-Fi
firmware/driver, hostapd, wpa_supplicant, or any other separately distributed
runtime component. Use those components under their own licenses and obtain any
required vendor authorization.
