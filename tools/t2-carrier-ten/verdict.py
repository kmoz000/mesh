"""Classify one attempted physical fault without replacing missing evidence."""
import gzip
from pathlib import Path

def evaluate(directory, summary, port):
    hw=Path(directory)/"hardware"
    errors=[]
    def require(condition, reason):
        if not condition: errors.append(reason)
    def receipt(name, marker):
        path=hw/name
        if path.exists():
            content=path.read_text()
        elif Path(str(path)+".gz").exists():
            with gzip.open(str(path)+".gz","rt") as f: content=f.read()
        else:
            return False
        return bool(content.splitlines()) and "rc=0" in content.splitlines()[0] and marker in content
    restored=all(receipt(name, marker) for name,marker in (
        ("39-phy-stop","phy_stage_removed"),("39-phy-restore","[Status]:ENABLE"),
        ("39-local-rollback","baseline-restored"),("38-local-rollback","baseline-restored"),
        ("38-stage-removed","owned-stage-removed"),("39-stage-removed","owned-stage-removed")))
    require(restored,"incomplete restoration")
    require(receipt("39-wifi-during-carrier","wifi_ssh_during_carrier_0"),"no independent access during fault")
    require(receipt("39-returned","dedicated-source HTTP payload verified"),"missing post-return application health")
    require(receipt("39-start","wired_return_probe_path_pinned"),"no pinned primary")
    require(receipt("39-physical-fault","cycle=1 carrier_restored"),"missing physical fault and restore")
    agent=summary["agent"]
    for marker in ("service_verified_on_wireless_fallback","primary_service_verified_after_return"):
        require(sum(line.endswith(" "+marker) for line in agent)==1,marker)
    require(agent.count("marked_wired_return_tcp_verified")>=3,"fewer than three marked return checks")
    require(not any("observation_error" in x for x in agent),"service observation error")
    for name in ("38-server.csv","39-client.csv"):
        app=summary[name];sock=app["socket_events"]
        expected=[f"198.18.210.2:{port}","198.18.213.1:54210"]
        if name.startswith("38"): expected.reverse()
        require(app["complete"] and app["received"]==420,"incomplete records: "+name)
        require(len(sock)==2 and sock[0][1]=="start" and sock[1][1]=="end"
                and sock[0][3:6]==sock[1][3:6] and sock[0][4:6]==expected,"socket generation: "+name)
    c=summary["carrier"]
    require(c["last_prior_one"]<c["first_zero"]<=c["last_zero"]<c["first_next_one"]
            and c["strict_wall_end"]>c["strict_wall_start"] and c["max_zero_sample_spacing"]<=.4,"incomplete carrier timing")
    m=summary["wifi_management"]
    require(m["sent"]>0 and m["received"]==m["sent"] and m["consecutive"] and m["covers_fault_and_return"] and (m["max_interval_s"] or 999)<=2.5,"independent management loss")
    strict=True;timely=True
    for direction in ("relay_to_root","root_to_relay"):
        air=summary["wifi"][direction]
        require(air["total_payload_segments"]>0 and summary["wire"][direction]["mirrored_payload_before_fault"]>0
                and summary["wire_gateway"][direction]["segments_after_daemon_verified"]>0,
                "unproven three-path payload: "+direction)
        strict &= air["mirrored_payload_during_zero"]>0
        lo,hi=summary["wire_gateway"][direction]["from_actual_up_edge_seconds"]
        require(0<=lo<=hi,"invalid rising-edge bound: "+direction)
        timely &= hi<=5
    return dict(verified=not errors,restored=restored,errors=errors,strict_zero_both=strict,
                upper_bound_within_5s=timely,all_gates=not errors and strict and timely)
