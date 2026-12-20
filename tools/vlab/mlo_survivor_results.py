"""Join OpenWrt MLO link-state readbacks with the source-bound probe series."""
import re


def summarize(text, probe):
    marker = re.search(r"^REQUEST (remove|disable) (\d+)\n([^\n]+)", text, re.M)
    snapshots = {}
    for block in re.split(r"^SNAPSHOT ", text, flags=re.M)[1:]:
        header, rest = block.split("\n", 1)
        label, uptime = header.split()
        fields = dict(re.findall(r"^(wpa_state|ap_mld_addr|wifi_generation|key_mgmt|pmf)=(\S+)", rest, re.M))
        mask = re.search(r"valid_links=(\S+) active_links=(\S+)", rest)
        fields["valid_links"], fields["active_links"] = mask.groups()
        fields["uptime_ms"] = int(uptime)
        fields["ap_links"] = {link: state for link, state in re.findall(r"AP_LINK (\d+)\nstate=(\w+)", rest)}
        snapshots[label] = fields
    start, post, end = [snapshots[key] for key in ("before", "after1", "final")]
    packets = probe["samples"]
    # Count packets sent after AP readback, allowing for the probe uptime anchor.
    after = [p for p in packets if p["sent_uptime_ms"] > post["uptime_ms"] + probe["uptime_anchor_error_ms"]]
    replies = sorted(p["reply_uptime_ms"] for p in packets if "reply_uptime_ms" in p)
    gaps = [b-a for a, b in zip(replies, replies[1:])]
    same_mld = bool(start.get("ap_mld_addr")) and all(
        state.get("ap_mld_addr") == start["ap_mld_addr"] and state.get("wpa_state") == "COMPLETED"
        for state in snapshots.values())
    removed = all(s["ap_links"] == {"0":"ENABLED", "1":"DISABLED"} for s in (post, end))
    traffic = [p for p in after if "reply_uptime_ms" in p]
    survived = (marker[3] == "OK" and removed and same_mld and start["active_links"] == "0x3"
                and end["valid_links"] == end["active_links"] == "0x1" and bool(traffic)
                and packets[-1]["sent_uptime_ms"] - max(p["reply_uptime_ms"] for p in traffic) <= 2*probe["interval_ms"])
    return dict(operation=marker[1], request_uptime_ms=int(marker[2]), hostapd_response=marker[3],
                snapshots=snapshots, probes={k:v for k,v in probe.items() if k!="samples"},
                sent_slots_after_readback=len(after), received_after_readback=len(traffic),
                max_interval_between_received_ms=round(max(gaps),3) if gaps else None,
                last_reply_to_final_send_ms=round(max(0,packets[-1]["sent_uptime_ms"]-replies[-1]),3) if replies else None,
                single_link_data_survived=survived)
