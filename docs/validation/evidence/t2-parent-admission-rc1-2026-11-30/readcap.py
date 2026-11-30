"""Decode only the fixed header. The capture stops before encrypted payload."""
import csv
import struct
import sys

reader = open(sys.argv[1], "rb")
global_header = reader.read(24)
assert global_header[:4] == bytes.fromhex("d4c3b2a1")
assert struct.unpack_from("<II", global_header, 16) == (80, 113)
seen = set()
exchange_groups = {}
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(("utc", "wire_version", "type", "sender_node", "boot", "sequence", "exchange_group"))
while packet := reader.read(16):
    sec, usec, caplen, full_len = struct.unpack("<IIII", packet)
    data = reader.read(caplen)
    assert len(data) == caplen
    h = data[16:]
    if data[14:16] != b"\x88\xb5" or len(h) < 64 or h[:4] != b"WMSH":
        continue
    key = (h[4], h[5], h[16:32].hex(), h[32:40].hex(), int.from_bytes(h[56:64], "big"))
    if h[8:16].hex() != "0011223344556677" or key in seen:
        continue
    seen.add(key)
    group = exchange_groups.setdefault(h[40:56], len(exchange_groups) + 1)
    writer.writerow((f"{sec}.{usec:06}", *key, group))
