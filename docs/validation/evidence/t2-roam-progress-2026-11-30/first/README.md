# First protected T2 comparison: ROAM-first opt-in, no verified gain

On 30 November 2026, root T2 `.38` ran two disposable SAE/PMF-required BSSIDs on its existing 2417 MHz, 20 MHz radio. Relay T2 `.39` used one isolated `csta24` station and a guarded temporary channel alignment from stock 2462 to 2417 MHz. Root bridge endpoint `198.18.88.1:5201` and relay source `198.18.88.2` carried TCP connects every 100 ms with an 80 ms deadline. The client had one unpinned profile. Each AP invitation named exactly the other configured neighbor with no disassociation deadline. Root AP and relay STA cleanup were independent; production 6 GHz management stayed connected.

| Move | Flag | Direction | Failed consecutive TCP attempts | Last good→next good |
| --- | --- | --- | ---: | ---: |
| 1 | off | B→A | 10 | 1.100 s |
| 2 | ROAM-first opt-in | A→B | 17 | 1.800 s |
| 3 | ROAM-first opt-in | B→A | 11 | 1.200 s |
| 4 | off | A→B | 11 | 1.199 s |

All four commands reported target authorization and unpinned policy. Target-side hostapd readbacks showed `[AUTHORIZED][MFP]`; relay status showed `SAE`, `pmf=2`, `COMPLETED` on each target. The two TCP streams recorded 1,451 successes of 1,500 attempts; all 49 failures were in these four consecutive handoff runs. The QSDK debug log was reduced to allowlisted event names before deletion. It contains fresh target selection and accepted BTM response for every move, but no `ROAM <target>` text. That absence cannot distinguish an unlogged command from a skipped opt-in path. This trial therefore does not establish that ROAM-first executed or improved service. It motivated the subsequent target-authentication progress guard.

Root APs, bridge, private prefix and credential stage were removed. Relay `csta24`, its route, private credential/config/debug and executables were removed. Independent guard restored stock relay ath0 to 2462/20; root ath0 remained 2417/20. Both production 6 GHz paths and rootward routes were verified. This is one client between two BSSIDs on one root chassis; it is not physical cross-node roaming. Raw probe CSVs, safe event markers, command outputs and AP readbacks are retained here. Root invite uptimes were 339359.40, 339396.29, 339438.54 and 339466.21 seconds. Cross-device UTC alignment from three read-only root uptime brackets was approximately 1795686414.56 seconds with a conservative 0.3-second error; per-move TCP gaps above use only the relay probe's own timestamps.
