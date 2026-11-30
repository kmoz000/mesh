# Protected handoff confirmation

Repeat the prior two-invitation fixture with clean station binary `90edad12416ff2147bfaf413ef3515031f77d8cd` (ARM64 SHA256 `587b98af428230d1d64443b5ac2706c818874d3988c969026ddc9186f25c00f6`). Keep the same SSID, two SAE/PMF-required private BSSIDs on a single 2417 MHz radio, station MAC, 100 ms source-bound TCP cadence and 80 ms probe deadline. Invite once in each direction after the protected source association, working traffic and station monitor arm are independently verified.

Count native success only when the target reaches protected authorization and serves client traffic without an intervening explicit DISCONNECT. Keep the target-specific association attempt, first EAPOL message, DISCONNECT if present, candidate result, root target authorization and matched target TCP pairs for each invitation. Report each direction and retain a failed or inconclusive result. The previous build used forced recovery in both directions.

Compare the interval between the last observed source TCP SYN-ACK and first matched target TCP SYN-ACK using the same clock and method as the prior two transfers. A pair requires a reply from the same AP port and an acknowledgement of the client SYN sequence. End the capture and restore after the second transfer.
