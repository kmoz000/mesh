"""Check captured service classes and replay the common application measurements."""
from pathlib import Path
import json
import struct
import sys
import tarfile

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT.parent))
from score import score


def headers(pcap, expected_ports):
    endian = {b"\xd4\xc3\xb2\xa1": "<", b"\xa1\xb2\xc3\xd4": ">"}[pcap[:4]]
    dlt = struct.unpack_from(endian + "I", pcap, 20)[0]
    # The capture interface may expose Ethernet or Linux cooked headers.
    offsets = {1: (12, 14), 113: (14, 16), 276: (0, 20)}
    if dlt not in offsets:
        raise ValueError(f"unsupported capture DLT {dlt}")
    ethertype, payload = offsets[dlt]
    pos, classes = 24, []
    while pos < len(pcap):
        length = struct.unpack_from(endian + "I", pcap, pos + 8)[0]
        packet = pcap[pos+16:pos+16+length]
        pos += 16 + length
        if len(packet) != length or packet[ethertype:ethertype+2] != b"\x08\x00":
            raise ValueError("expected a complete IPv4 header")
        ip = packet[payload:]
        tcp_offset = (ip[0] & 15) * 4
        port = int.from_bytes(ip[tcp_offset:tcp_offset+2], "big")
        if (ip[0] >> 4 != 4 or ip[9] != 6 or ip[12:20] != bytes([10,98,98,2,10,98,98,1]) or
                int.from_bytes(ip[2:4], "big") <= 500 or port not in expected_ports):
            raise ValueError("unexpected source, destination, protocol, port, or packet size")
        classes.append(ip[1] >> 2)
    return classes


def replay(slot, path):
    result = score(slot, path, per_stream_offer=262500000)
    dscp = 8 if slot.startswith("b") else 0
    with tarfile.open(path) as archive:
        def read(name):
            return archive.extractfile(f"{slot}.{name}").read()
        for port in range(5202, 5206):
            if json.loads(read(f"{port}.json"))["start"]["test_start"]["tos"] != dscp * 4:
                raise ValueError("incorrect requested bulk traffic class")
        result["bulk_dscp"] = headers(read("bulk.pcap"), range(5202, 5206))
        result["echo_dscp"] = headers(read("echo.pcap"), [5206])
    result["mark_verified"] = result["bulk_dscp"] == [dscp]*4 and result["echo_dscp"] == [0]*4
    result["qualified"] &= result["mark_verified"]
    return result


if __name__ == "__main__":
    print(json.dumps({s: replay(s, ROOT / (s + ".tgz")) for s in ("a1","b1","b2","a2")}, indent=2))
