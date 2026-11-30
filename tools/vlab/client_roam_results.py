"""Summarize authenticated BTM and traffic in one kernel-uptime time domain."""
from bisect import bisect_left, bisect_right
from math import ceil


def p95(values):
    return sorted(values)[ceil(.95 * len(values)) - 1] if values else None


def summarize(dispatch, events, ap_events, probe):
    samples = probe["samples"]
    replies = sorted(s["reply_uptime_ms"] for s in samples if "reply_uptime_ms" in s)
    rows = []
    for row in events.splitlines():
        idx, source, target, a, b, ack, result, *extra = row.split()
        start, finish = int(a), int(b)
        service = int(extra[0]) if extra and int(extra[0]) else None
        end = service or finish
        # Include both boundary-straddling intervals. If no adjacent received
        # replies bracket a window, it has no measurable gap.
        lo, hi = bisect_left(replies, start), bisect_right(replies, end)
        bracketed = 0 < lo and hi < len(replies)
        window = replies[lo-1:hi+1] if bracketed else []
        gaps = [right-left for left, right in zip(window, window[1:])]
        responses = [line for line in ap_events.splitlines()
                     if "BSS-TM-RESP " in line and f"target_bssid={target}" in line
                     and start-10 <= int(line.split()[0]) <= finish+10]
        # The target authenticator reports the method used for this association.
        # A station can negotiate FT-SAE and still use full SAE during a move.
        ft = False
        if len(extra) == 3 and result == "authorized":
            _, target_ap, station = extra
            for event in ap_events.splitlines():
                fields = event.split()
                if (len(fields) >= 6 and fields[1] == target_ap
                        and fields[3:5] == ["AP-STA-CONNECTED", station]
                        and "auth_alg=ft" in fields[5:]
                        and start <= int(fields[0]) <= (service or finish) + 10):
                    ft = True
        rows.append(dict(ft_authentication=ft, attempt=int(idx), source_bssid=source, target_bssid=target,
                         request_uptime_ms=start, final_observation_uptime_ms=finish,
                         control_reply=ack, target_authorized=result == "authorized",
                         accepted_response=any("status_code=0 " in line for line in responses),
                         request_to_authorization_ms=finish-start if result == "authorized" else None,
                         service_reply_uptime_ms=service,
                         request_to_verified_service_ms=service-start if service else None,
                         max_bracketing_reply_gap_ms=round(max(gaps), 3) if gaps else None))
    gaps = [b-a for a, b in zip(replies, replies[1:])]
    return dict(dispatch=dispatch, attempts=rows, authorized=sum(r["target_authorized"] for r in rows),
                accepted_responses=sum(r["accepted_response"] for r in rows),
                verified_service=sum(bool(r["service_reply_uptime_ms"]) for r in rows),
                request_to_authorization_p95_ms=p95([r["request_to_authorization_ms"] for r in rows
                                                      if r["target_authorized"]]),
                probe={k: v for k, v in probe.items() if k != "samples"},
                max_actual_reply_gap_ms=round(max(gaps), 3) if gaps else None,
                reply_rtt_p95_ms=p95([s["rtt_ms"] for s in samples if "rtt_ms" in s]),
                ap_events=ap_events.splitlines())
