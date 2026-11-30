# Commissioned root mapping and capability-mode startup

The ARM64 OpenWrt 24.10.4 guest ran cameshd from commit `0ea8d257`, ELF SHA-256 `e67382ffa64f37f72dc8eec2f749c7b5047b607cd1652a28a8e41d78ede51631`.

In the three-node hwsim fixture, B initially associated with root C. C ran this command against its enrolled test agents and local hostapd, taking the relay's node ID, station MAC and associated BSSID on stdin.

```sh
cameshd parent-capable commission -install -net "$NET" -id "$CID" -agents /etc/wmeshd/agents.txt
```

The installed `/etc/wmeshd/admin-stations.json` matched stdout byte-for-byte. It used schema `wmesh.admin-stations.v1` and identified one enrolled station. Its SHA-256 was `50cce4e0b2be4e1c8f01a8c3098252fbbf32e7d11c173c002433d8f33cc3aed4`.

**Real procd startup.** The same file bytes and test keystore were copied from the simulated root into the guest's private root service directory. The installed mapping had UID 0 and mode 0600. The shipped config and init used the fresh-install `parent_mode=capable`; neither UCI binding path had a value. Each case started the service through `/etc/init.d/wmeshd start`. The service PID came from `ubus call service list`, and the flags below came from that PID's `/proc/<pid>/cmdline`.

| Root state | Running controller PID | Parent actor and remote proof flags | Administrative file argument |
| --- | ---: | --- | --- |
| Mapped B enrolled | 23264 | Both enabled | `-parent-admin-stations-file /etc/wmeshd/admin-stations.json` |
| B removed from keystore, A still enrolled | 23382 | Both absent | Absent |
| B enrolled again, mapping replaced with invalid `{}` | 23500 | Both absent | Absent |

**Radio forwarding.** In the three-node run, C's controller was launched directly with the commissioned file. It reconciled directive 1 with outcome 2, moving B from C's BSSID `42:00:00:00:00:00` to A's `42:00:00:00:03:00`. A reported B's station authorized. The 50 ms ping stream received 97/104 replies with a 464.9 ms maximum inter-reply gap, then five fresh source-bound pings from B to C returned 5/5. The procd startup checks and radio movement were separate runs using the same mapping.
