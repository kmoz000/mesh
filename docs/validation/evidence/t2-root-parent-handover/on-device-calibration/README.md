# On-device calibration replay

The root T2 verified the compressed artifact and expanded ELF in a private tmpfs stage. The binary identified revision 5480d4f5b0ad. It ran `radio calibrate -` separately for the two committed datasets under internal/calibration/testdata. Each dataset was replayed once with its original limits and once with only `limits.max_tcp_retransmits_per_gib` set to zero. The JSON receipts preserve the full output.

For the original backhaul dataset the device selected the 2.040 Gbit/s offer in each direction. The directional follow-up identified the twice-qualified 2.080 Gbit/s root–relay and 2.100 Gbit/s relay–root offers, with worst-run TCP payload rates of 2.0724 and 2.0922 Gbit/s respectively. That dataset had no fresh stock control and the command therefore retained its declared baseline. Requiring zero TCP retransmits retained only the relay–root directional qualification. The earlier complete A/B/A lost both paced selections under that stricter policy.

The operator-provided datasets describe sender pacing. This read-only replay generated no traffic. The controller PID/start ticks, config hashes and AP ifindex matched before and after, and the private executable and transfer archive were removed. No daemon was replaced.
