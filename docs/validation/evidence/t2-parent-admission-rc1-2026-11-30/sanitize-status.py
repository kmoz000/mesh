import csv, json, sys
writer=csv.writer(sys.stdout,lineterminator="\n")
writer.writerow(("utc_state","sender_node","boot","sequence","reports","stale","telemetry_stale","age_s","report_age_s","auth_failures","active_nodes","link_peer_mac","link_rssi_dbm"))
seen=set()
for l in sys.stdin:
    if not l.strip(): continue
    s=json.loads(l)
    for n in s["nodes"]:
        k=(n["id"],n["boot"],n["sequence"])
        if k in seen: continue
        seen.add(k)
        links=[l for l in n.get("links",[]) if l.get("backhaul") and l["peer_mac"]=="02037f12dddf"]
        link=links[0] if links else {}
        writer.writerow((s["at"],*k,n["reports"],n["stale"],n["telemetry_stale"],n["age_s"],n["report_age_s"],
                         s["metrics"].get("auth_failures"),s["active_nodes"],link.get("peer_mac"),link.get("rssi_dbm")))
