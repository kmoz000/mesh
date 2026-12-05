"""Prospective v3 iperf3 3.10.1 UDP evidence with bounded finalization tail."""

from __future__ import annotations

import math


class IperfEvidenceError(ValueError):
    pass


def _count(value: object, name: str) -> int:
    if isinstance(value, bool) or not isinstance(value, int) or value < 0:
        raise IperfEvidenceError(f"{name} is not a nonnegative integer")
    return value


def _time(value: object, name: str) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value):
        raise IperfEvidenceError(f"{name} is not a finite timestamp")
    return float(value)


def _sum_record(result: dict, role: bool, name: str) -> dict:
    try:
        row = result["end"]["sum"]
        if row["sender"] is not role:
            raise IperfEvidenceError(f"{name} role changed")
        _count(row["bytes"], f"{name} bytes")
        _count(row["packets"], f"{name} packets")
        _count(row["lost_packets"], f"{name} loss")
        _time(row["end"], f"{name} end")
        return row
    except (KeyError, TypeError) as exc:
        raise IperfEvidenceError(f"{name} summary missing") from exc


def _receiver_intervals(receiver: dict, *, socket: int, end: float,
                        client_end: float, client_interval_end: float,
                        duration_s: int) -> tuple[int, int, int, float]:
    intervals = receiver.get("intervals")
    if not isinstance(intervals, list) or not intervals:
        raise IperfEvidenceError("receiver intervals missing")
    total_bytes = total_packets = total_lost = 0
    prior_end = 0.0
    for index, interval in enumerate(intervals):
        try:
            row = interval["sum"]
            streams = interval["streams"]
            if not isinstance(streams, list) or len(streams) != 1:
                raise IperfEvidenceError("receiver stream count changed")
            stream = streams[0]
            start = _time(row["start"], "interval start")
            stop = _time(row["end"], "interval end")
            if (start < -0.000001 or stop <= start or
                    start < prior_end - 0.000001 or start - prior_end > 0.002):
                raise IperfEvidenceError(f"receiver interval {index} overlaps or has a gap")
            if (row["sender"] is not False or stream["sender"] is not False or
                    row.get("omitted") is not False or stream.get("omitted") is not False):
                raise IperfEvidenceError("receiver interval role or omission changed")
            if _count(stream["socket"], "interval socket") != socket:
                raise IperfEvidenceError("receiver interval socket changed")
            for field in ("bytes", "packets", "lost_packets"):
                if _count(row[field], f"interval {field}") != _count(stream[field], f"stream {field}"):
                    raise IperfEvidenceError(f"receiver interval {field} disagrees with stream")
            if (abs(_time(stream["start"], "stream start") - start) > 0.002 or
                    abs(_time(stream["end"], "stream end") - stop) > 0.002):
                raise IperfEvidenceError("receiver interval/stream times disagree")
            total_bytes += row["bytes"]
            total_packets += row["packets"]
            total_lost += row["lost_packets"]
            prior_end = stop
        except (KeyError, TypeError) as exc:
            raise IperfEvidenceError("receiver interval fields missing") from exc
    tail = end - prior_end
    # Only the aggregate finalization tail may differ. Interval-to-interval
    # continuity above retains its 2 ms bound. Packet and byte totals must
    # still match the independent sender exactly.
    if not 0 <= tail <= min(0.005, 0.001 * duration_s) + 0.000000001:
        raise IperfEvidenceError("receiver interval coverage incomplete")
    if (abs(prior_end - client_interval_end) > 0.002 or
            abs(end - client_end) > 0.005):
        raise IperfEvidenceError("client/receiver final times disagree")
    return total_bytes, total_packets, total_lost, tail


def parse_t2_udp_3101(client: dict, receiver: dict, *, root_ip: str,
                       relay_ip: str, port: int, duration_s: int,
                       offered_mbps: int, block_size: int = 1200) -> dict:
    """Return delivered bytes only when the exact 3.10.1 evidence agrees.

    T2 3.10.1 can report end.sum.bytes=0 despite complete non-overlapping
    receiver intervals. That anomaly is explicit, and interval fallback is
    accepted only with zero loss and exact client packet/byte agreement.
    """
    try:
        for result, local, remote, local_port, remote_port in (
                (client, root_ip, relay_ip, None, port),
                (receiver, relay_ip, root_ip, port, None)):
            start = result["start"]
            if start["version"] != "iperf 3.10.1":
                raise IperfEvidenceError("iperf3 version differs from T2 3.10.1")
            test = start["test_start"]
            if (test["protocol"] != "UDP" or test["num_streams"] != 1 or
                    test["blksize"] != block_size or test["duration"] != duration_s or
                    test["reverse"] != 0 or test["omit"] != 0):
                raise IperfEvidenceError("UDP test parameters changed")
            connected = start["connected"]
            if not isinstance(connected, list) or len(connected) != 1:
                raise IperfEvidenceError("UDP connection count changed")
            peer = connected[0]
            if (peer["local_host"] != local or peer["remote_host"] != remote or
                    (local_port is not None and peer["local_port"] != local_port) or
                    (remote_port is not None and peer["remote_port"] != remote_port)):
                raise IperfEvidenceError("bound UDP endpoints changed")
        client_port = _count(client["start"]["connected"][0]["local_port"], "client local port")
        receiver_port = _count(receiver["start"]["connected"][0]["remote_port"],
                               "receiver remote port")
        if not 1 <= client_port <= 65535 or receiver_port != client_port:
            raise IperfEvidenceError("UDP session ephemeral port changed")
        if client["start"]["cookie"] != receiver["start"]["cookie"]:
            raise IperfEvidenceError("iperf3 session cookie changed")
        if _count(receiver["start"]["target_bitrate"], "target bitrate") != offered_mbps * 1_000_000:
            raise IperfEvidenceError("receiver target bitrate changed")
        if client["server_output_json"] != receiver:
            raise IperfEvidenceError("client-embedded receiver JSON differs")
        client_sum = _sum_record(client, True, "client")
        receiver_sum = _sum_record(receiver, False, "receiver")
        for name, summary in (("client", client_sum), ("receiver", receiver_sum)):
            observed_end = _time(summary["end"], f"{name} measured end")
            if not 0 < observed_end <= duration_s + 2:
                raise IperfEvidenceError(f"{name} measured duration exceeds bound")
        socket = _count(receiver["start"]["connected"][0]["socket"], "receiver socket")
        udp = receiver["end"]["streams"][0]["udp"]
        if (_count(udp["socket"], "end socket") != socket or udp["sender"] is not False or
                any(udp[field] != receiver_sum[field]
                    for field in ("bytes", "packets", "lost_packets"))):
            raise IperfEvidenceError("receiver end stream disagrees with summary")
        client_intervals = client["intervals"]
        if not isinstance(client_intervals, list) or not client_intervals:
            raise IperfEvidenceError("client intervals missing")
        final_client = client_intervals[-1]["sum"]
        if final_client.get("omitted") is not False or final_client.get("sender") is not True:
            raise IperfEvidenceError("client final interval role or omission changed")
        client_socket = _count(client["start"]["connected"][0]["socket"], "client socket")
        client_udp = client["end"]["streams"][0]["udp"]
        if (_count(client_udp["socket"], "client end socket") != client_socket or
                client_udp["sender"] is not True or
                any(client_udp[field] != client_sum[field]
                    for field in ("bytes", "packets", "lost_packets")) or
                abs(_time(client_udp["end"], "client UDP end") -
                    _time(final_client["end"], "client final interval end")) > 0.000001):
            raise IperfEvidenceError("client end stream disagrees with intervals or summary")
        if (abs(_time(udp["start"], "receiver UDP start") -
                _time(receiver_sum["start"], "receiver summary start")) > 0.000001 or
                abs(_time(udp["end"], "receiver UDP end") -
                    _time(receiver_sum["end"], "receiver summary end")) > 0.000001):
            raise IperfEvidenceError("receiver end stream time disagrees with summary")
        interval_bytes, interval_packets, interval_lost, terminal_gap = _receiver_intervals(
            receiver, socket=socket, end=_time(receiver_sum["end"], "receiver end"),
            client_end=_time(client_sum["end"], "client end"),
            client_interval_end=_time(final_client["end"], "client final interval end"),
            duration_s=duration_s)
    except (KeyError, IndexError, TypeError) as exc:
        raise IperfEvidenceError("iperf3 evidence fields missing") from exc
    if interval_packets != receiver_sum["packets"] or interval_lost != receiver_sum["lost_packets"]:
        raise IperfEvidenceError("receiver interval packet/loss totals disagree")
    if client_sum["packets"] != interval_packets or client_sum["lost_packets"] != interval_lost:
        raise IperfEvidenceError("client/receiver packet or loss totals disagree")
    if interval_lost != 0:
        raise IperfEvidenceError("interval fallback requires zero receiver loss")
    if (interval_bytes <= 0 or interval_bytes != client_sum["bytes"] or
            interval_bytes != interval_packets * block_size):
        raise IperfEvidenceError("receiver interval bytes disagree with client packets")
    aggregate_bytes = receiver_sum["bytes"]
    if aggregate_bytes not in (0, interval_bytes):
        raise IperfEvidenceError("receiver aggregate bytes disagree with intervals")
    rate = client_sum["bits_per_second"]
    if isinstance(rate, bool) or not isinstance(rate, (int, float)) or not math.isfinite(rate) or rate <= 0:
        raise IperfEvidenceError("client send rate invalid")
    return {"sent_bytes": client_sum["bytes"], "received_bytes": interval_bytes,
            "receiver_aggregate_reported_bytes": aggregate_bytes,
            "packets": interval_packets, "lost_packets": interval_lost,
            "client_send_bits_per_second": float(rate),
            "receiver_throughput_claim": False, "receiver_bytes_source":
            "interval_sum_v310" if aggregate_bytes == 0 else "aggregate_v310",
            "aggregate_bytes_anomaly": aggregate_bytes == 0,
            "aggregate_zero_interval_fallback": aggregate_bytes == 0,
            "receiver_terminal_gap_seconds": terminal_gap,
            "receiver_terminal_gap_tolerated": terminal_gap > 0.002}
