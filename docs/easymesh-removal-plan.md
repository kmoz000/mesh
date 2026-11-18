# Migration from EasyMesh

WantasticMesh replaces the proprietary QCA EasyMesh stack on QSDK 12+ routers
(IPQ5332, IPQ9574) with its own open control plane. This guide describes what
is removed, why, what replaces it, and the order in which to do it on a live
device or in a firmware build.

---

## 1. What is removed

### Userspace

| Package | Role in the EasyMesh stack |
|---|---|
| `qca-ezmesh`, `qca-ezmesh-cmn`, `qca-ezmesh-alg` | The EasyMesh daemon (combined controller/agent), its IEEE 1905 and HyFi libraries, and the steering/policy library |
| `qca-wsplcd-map`, `qca-wsplcd-init` | Wi-Fi Simple Configuration push daemon with Multi-AP extensions; synchronises credentials between APs over IEEE 1905 and WPS |
| `qca-whc-repacd-map`, `qca-whc-repacd-init`, `qca-whc-init` | Extender auto-configuration scripts that drive backhaul selection, Wi-Fi restarts and the SON service lifecycle |
| `qca-ieee1905-init`, `libieee1905` | QCA's IEEE 1905.1 library and its init glue |
| `qca-libhyfi-bridge`, `qca-hyctl` | Userspace half of the HyFi bridge and its control utility |
| `qca-son-mem-debug`, `qca-wifison-ext-lib`, `qti-autorole` | SON memory debugger, SON extension library, automatic role selection |
| `hyfi-ui`, `luci-hyfi*`, `luci-whc*` | LuCI tabs for HyFi/WHC/SON |

### Init scripts

| Script | Action |
|---|---|
| `/etc/init.d/ezmesh` | Disabled and removed with the package |
| `/etc/init.d/install_ezmesh` | Disabled **first**: it reinstalls `ezmesh` from an on-flash package cache at boot when the binary is missing |
| `/etc/init.d/wsplcd`, `/etc/init.d/repacd` | Removed with their packages |

### Kernel modules: kept loaded

| Module | Decision |
|---|---|
| `hyfi_bridging` (`kmod-qca-hyfi-bridge`) | Unloadable once `ezmesh` is stopped; the standard Linux bridge takes over L2 forwarding. The package stays installed. |
| `emesh_sp` (`kmod-emesh-sp`) | **Stays loaded.** `kmod-qca-nss-ecm-premium`, the hardware offload engine for IP forwarding and NAT, depends on it. With `ezmesh` gone the module has no userspace consumer and costs nothing; removing it disables NSS offload and drops WAN forwarding from line rate to CPU-bound. |

---

## 2. What stays

The radio stack is independent of EasyMesh and is required for Wi-Fi on these
SoCs:

- the QCA unified Wi-Fi driver (`wifi_3_0`, `qca_ol`, `umac`, `qdf`) and its
  firmware;
- the QCA-patched `cfg80211` and the `cfg80211tool` / `wlanconfig` utilities
  (`qca-cfg80211`);
- the QCA-forked `hostapd` and `wpa_supplicant` (`qca-hostapd`,
  `qca-wpa-supplicant`), which carry the MLO and runtime `ADD bss_config`
  extensions WantasticMesh uses;
- `libwifisoncfg` and `libhyficommon`, which `qca-cfg80211` depends on.

---

## 3. What replaces it

WantasticMesh is a GPL-3.0 Go daemon (`wmeshd`) that owns mesh topology,
backhaul formation, channel coordination, self-healing, client steering and
status reporting, using only standard nl80211 and the hostapd and
wpa_supplicant control sockets. It links no vendor library and uses no vendor
IPC.

| EasyMesh function | QCA implementation | WantasticMesh |
|---|---|---|
| Topology discovery (1905.1 CMDU, multicast `01:80:c2:00:00:13`) | `libieee1905` + `ezmesh` | Own protocol: Announce/Query on EtherType `0x88B5`, multicast `03:57:4d:53:48:01`, authenticated X25519 + AES-GCM exchange. Topology carries measured RSSI, per-link confidence, MLO metadata and GPS. |
| Backhaul formation (WPS M8 credential push, 4addr STA) | `wsplcd` + `ezmesh` + hostapd Multi-AP | `internal/backhaul` forms a WPA3-SAE station at runtime (`NL80211_CMD_NEW_INTERFACE` + wpa_supplicant global control) and re-forms it on drop. The SAE password is derived from the network key; no WPS or DPP. Measured on 6 GHz, 160 MHz, EHT. |
| MLO backhaul (802.11be multi-link) | Vendor hostapd MLO, vendor UCI | `internal/backhaul/mlo.go` creates, joins and supervises the multi-link station; 2.7–2.9 Gbit/s measured. The multi-link AP is configured in the running hostapd. |
| Backhaul optimisation (channel/power selection) | `ezmesh` + `libezmeshalg` | `internal/coord` plans channels across the mesh; hostapd `CHAN_SWITCH` with `AP-CSA-FINISHED` confirmation. Backhaul radios are never retuned. |
| Client steering (802.11v BTM) | `libezmeshalg` decisions via hostapd | `internal/steering`: `BSS_TM_REQ` via hostapd, and raw BTM action frames via `NL80211_CMD_FRAME` for interfaces hostapd does not manage |
| AP identification | 1905 AL MAC | `internal/vendorie`: a vendor information element (OUI `03:57:4D`) in beacons carrying role, network ID, protocol version and capabilities |
| Event delivery | 1905 notifications | nl80211 multicast (`mlme`, `scan`, `regulatory`) and the hostapd event socket: station connect/disconnect, CSA completion, DFS radar/CAC/NOP |
| Traffic separation | HyFi bridge, Multi-AP VLANs | Standard Linux bridge with a 4addr station; VLAN tagging is bridge configuration |
| L2 path selection | `hyfi_bridging` | Standard Linux bridge. Multi-uplink topologies run STP or stay tree-structured (one uplink per leaf). |
| Status reporting | `ezmesh` UCI + 1905 topology response | `/tmp/wmesh-status.json`: radios, links, surveys, telemetry, GPS and the coordination plan |
| QoS / service priority (SAWF/SCS/MSCS) | `emesh_sp` + `libezmeshalg` | Standard Linux `tc` and netfilter |

Fronthaul credential distribution to newly joining APs is not part of
WantasticMesh; fronthaul SSIDs are provisioned through the platform's normal
configuration.

### Interfaces WantasticMesh uses

Standard nl80211 (`internal/nl80211`, `internal/radio`): `NEW_INTERFACE`,
`DEL_INTERFACE`, `GET_STATION` (by MAC; the QCA driver returns an empty
station dump on AP and STA vaps), `GET_SURVEY`, `SET_POWER_SAVE`,
`GET_INTERFACE`, `GET_WIPHY`, `SET_WIPHY`, `SET_STATION`, `FRAME`, `VENDOR`,
and the `mlme`/`scan`/`regulatory` multicast groups.

hostapd control socket: `CHAN_SWITCH`, `STA-FIRST`/`STA-NEXT`, `STATUS`,
`ADD bss_config`, `BSS_TM_REQ`, `SET vendor_elements`, `UPDATE_BEACON`,
`ATTACH` for events.

wpa_supplicant global control socket: `INTERFACE_ADD`, `INTERFACE_REMOVE`,
`ADD_NETWORK`/`SET_NETWORK`/`ENABLE_NETWORK`, `REMOVE_NETWORK`, `STATUS`,
`SCAN`/`SCAN_RESULTS`.

Platform tool: `cfg80211tool <if> powersave 0`, alongside nl80211
`SET_POWER_SAVE`. It belongs to the driver package and survives the removal.

### Behaviour after removal

- The optional vendor triggers in `internal/radio/vendoripc.go` (the `ezmesh`
  command FIFOs) report `ErrVendorUnavailable` when no reader exists and the
  daemon continues; the coordination engine plans channels on its own.
- The IEEE 1905 observer in `wmeshd` is a passive supplement that marks
  observed links at low confidence. With no 1905 traffic it stays idle;
  measured nl80211 links are the primary topology input.

---

## 4. Runtime migration on a live device

Run the stages in order. After each stage, confirm SSH access, the AP
interfaces, client association, and (once `wmeshd` runs) the backhaul link.

```sh
# Stage 1: disable EasyMesh
uci set ezmesh.config.Enable=0
uci set wsplcd.config.MapEnable=0
uci commit ezmesh
uci commit wsplcd
/etc/init.d/ezmesh stop
/etc/init.d/wsplcd restart

# Stage 2: prevent boot-time re-enable and the auto-reinstaller
/etc/init.d/ezmesh disable
/etc/init.d/install_ezmesh disable

# Stage 3 (optional): unload the HyFi bridge; the Linux bridge takes over
rmmod hyfi_bridging

# Stage 4: remove EasyMesh userspace once wmeshd is installed and running
opkg remove --force-removal-of-dependent-packages \
  qca-ezmesh qca-ezmesh-alg qca-ezmesh-cmn \
  qca-whc-repacd-map qca-whc-repacd-init \
  qca-wsplcd-map qca-wsplcd-init \
  hyfi-ui luci-hyfi luci-hyfi-advanced \
  luci-whc luci-whc-lbd luci-whc-lbd-advanced \
  luci-whc-lbd-diaglog luci-whc-repacd luci-whc-repacd-advanced

# Stage 5: remove the shared libraries no other package depends on
opkg remove libieee1905 qca-ieee1905-init qca-libhyfi-bridge \
  qca-hyctl qca-son-mem-debug qca-wifison-ext-lib qti-autorole
```

Keep `kmod-emesh-sp` and `kmod-qca-hyfi-bridge` installed (NSS ECM
dependency) and keep `libwifisoncfg` and `libhyficommon` (`qca-cfg80211`
dependency). Check `opkg whatdepends <pkg>` before removing any library not
listed above.

Each stage is reversible: restore the UCI values and re-enable the init
scripts for stages 1–2, `insmod hyfi_bridging` for stage 3, and reinstall from
the package cache for stages 4–5.

---

## 5. Build-time removal

### OpenWrt / QSDK `.config`

```
# Deselect
CONFIG_PACKAGE_qca-ezmesh=n
CONFIG_PACKAGE_qca-ezmesh-alg=n
CONFIG_PACKAGE_qca-ezmesh-cmn=n
CONFIG_PACKAGE_qca-wsplcd-map=n
CONFIG_PACKAGE_qca-wsplcd-init=n
CONFIG_PACKAGE_qca-whc-repacd-map=n
CONFIG_PACKAGE_qca-whc-repacd-init=n
CONFIG_PACKAGE_qca-whc-init=n
CONFIG_PACKAGE_qca-ieee1905-init=n
CONFIG_PACKAGE_libieee1905=n
CONFIG_PACKAGE_qca-libhyfi-bridge=n
CONFIG_PACKAGE_qca-hyctl=n
CONFIG_PACKAGE_qca-son-mem-debug=n
CONFIG_PACKAGE_qca-wifison-ext-lib=n
CONFIG_PACKAGE_qti-autorole=n
CONFIG_PACKAGE_hyfi-ui=n
CONFIG_PACKAGE_luci-hyfi=n
CONFIG_PACKAGE_luci-hyfi-advanced=n
CONFIG_PACKAGE_luci-whc=n
CONFIG_PACKAGE_luci-whc-lbd=n
CONFIG_PACKAGE_luci-whc-lbd-advanced=n
CONFIG_PACKAGE_luci-whc-lbd-diaglog=n
CONFIG_PACKAGE_luci-whc-repacd=n
CONFIG_PACKAGE_luci-whc-repacd-advanced=n

# Keep (radio and offload)
CONFIG_PACKAGE_kmod-qca-wifi-unified-profile=y
CONFIG_PACKAGE_kmod-qca-hyfi-bridge=y       # NSS ECM dependency
CONFIG_PACKAGE_kmod-emesh-sp=y              # NSS ECM dependency
CONFIG_PACKAGE_kmod-qca-nss-ecm-premium=y
CONFIG_PACKAGE_qca-cfg80211=y
CONFIG_PACKAGE_qca-hostapd=y
CONFIG_PACKAGE_qca-wpa-supplicant=y
CONFIG_PACKAGE_libwifisoncfg=y              # qca-cfg80211 dependency
CONFIG_PACKAGE_libhyficommon=y              # libwifisoncfg dependency
```

### Image builder

```sh
make image PACKAGES="-qca-ezmesh -qca-ezmesh-alg -qca-ezmesh-cmn \
  -qca-wsplcd-map -qca-wsplcd-init -qca-whc-repacd-map -qca-whc-repacd-init \
  -qca-whc-init -qca-ieee1905-init -libieee1905 -qca-libhyfi-bridge \
  -qca-hyctl -qca-son-mem-debug -qca-wifison-ext-lib -qti-autorole \
  -hyfi-ui -luci-hyfi -luci-hyfi-advanced -luci-whc -luci-whc-lbd \
  -luci-whc-lbd-advanced -luci-whc-lbd-diaglog -luci-whc-repacd \
  -luci-whc-repacd-advanced wmeshd"
```

---

## 6. Operating rules

- **Never delete a multi-link netdev** on this firmware (`iw dev <mld> del`
  reboots the router). WantasticMesh deletes only link vdevs and reuses the
  multi-link device.
- **Keep `emesh_sp` loaded** to preserve NSS hardware offload.
- **Run STP or a tree topology** when `hyfi_bridging` is unloaded and a leaf
  has more than one uplink.
- **Disable `install_ezmesh` before removing packages**, or the next boot
  reinstalls them.
- **Keep wired out-of-band management** during link-kill tests; the mesh is
  the path under test.
