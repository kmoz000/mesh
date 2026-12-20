# Two simultaneous protected upstreams on the two physical T2s

On November 30, 2026, the controller chassis joined two separate private backhaul BSSs served by the relay chassis. Each station used a different physical radio. The 2.4 GHz station used 2417 MHz at 20 MHz and the 5 GHz station used 5745 MHz at 80 MHz. Both were up together and each completed SAE, required PMF, used a BSSID-pinned Multi-AP profile and retained four-address mode. QSDK acknowledged and read back WDS, Multi-AP and backhaul-STA parameters for each station.

| Band | Station | Peer BSSID | Forwarded endpoint MAC | Learned WDS port | ICMP from endpoint | ICMP to endpoint |
| --- | --- | --- | --- | --- | --- | --- |
| 2.4 GHz | cawds24 | 06:03:7f:12:83:83 | 0a:7c:8a:28:ef:07 | ath5.sta1 | 2/2 | 2/2 |
| 5 GHz | cawds25 | 06:03:7f:12:46:46 | 0e:7c:8a:28:ef:07 | ath4.sta1 | 2/2 | 2/2 |

Each source ran behind its station bridge in a separate temporary network namespace. Both peer destination addresses lived in a third namespace behind the AP bridge. The station checked source-bound routes and ping replies. The peer separately verified both stations were WDS/PMF-authorized, found each distinct behind-station source in the neighbor and dynamic bridge forwarding tables, and returned both source-bound probes on each path. This run establishes two independently attributable radio edges. It did not exercise a downstream client's parent selection, roam latency, path capacity, or a third physical chassis.

The station/control tools are at df8516f and the paired AP guard is at e777a61. Both used a private static namespace helper because neither stock QSDK system provided nsenter. The operator verified its own-netns, inherited-fd and PID forms on both routers before starting the guards. `staged.txt` records the SHA-256 digests in operator transfer order. The station order is nsenter, guard, hold, bridges. The AP order is nsenter, cameshd, wmeshd-root-ap, guard, hold. Each CSA stage contained one guard. SAE material remained in private temporary stages.

Both private APs and their WDS children shut down. The first station-side bridge cleanup attempt returned an error after the holder exited successfully. Its independent backup retried and published the restored marker. A fresh stock baseline check independently found no experiment bridges, stations, source addresses or routes. Both stock APs returned to their original 2462/20 MHz and 5580/80 MHz settings, and the 5 GHz driver completed its DFS channel availability check. Both wireless configuration digests matched the initial snapshots. The independent production 6 GHz path delivered 70 of 70 pings at 2.289 ms mean RTT across the handoff and cleanup window. The operator removed all four campaign directories after these confirmations.
