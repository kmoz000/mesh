"""Trace the first missing reverse record on one server clock."""
from datetime import datetime
from decimal import Decimal
import argparse
import gzip
import json
from pathlib import Path
import re


def content(directory, name):
    with gzip.open(directory / (name + ".gz"), "rt") as stream:
        return stream.read()


def packets(directory, path, endpoints, origins):
    result = []
    for line in content(directory, path + ".packets").splitlines():
        time, src, dst, flags, size = re.fullmatch(r"(\d+\.\d+) IP (\S+) > (\S+): Flags \[([^]]+)\].* length (\d+)", line).groups()
        assert {src, dst} == set(endpoints)
        seq = re.search(r"\bseq (\d+)(?::(\d+))?", line)
        ack = re.search(r"\back (\d+)", line)
        if path == "wired" and "S" in flags:
            origins[src] = int(seq[1]) + 1
        size = int(size)
        first = int(seq[1])-origins[src] if size else None
        if size:
            assert int(seq[2])-int(seq[1]) == size
        result.append(dict(t=int(Decimal(time)*1_000_000), path=path, sender=endpoints[src],
                           first=first, end=first+size if size else None, flags=flags,
                           ack=int(ack[1])-origins[dst] if ack else None, sack="sack " in line))
    return result


def analyze(directory, trace=None):
    summary=json.loads((directory/"result.json").read_text())
    endpoints=dict(zip((s.replace(":",".") for s in summary["socket"]), ("client","server")))
    origins={}
    wired=packets(directory,"wired",endpoints,origins)
    wifi=packets(directory,"wifi",endpoints,origins)
    fault=int(dict(s.split() for s in content(directory,"fault").splitlines())["after_fault"])//1000
    clear=int(dict(s.split() for s in content(directory,"recover").splitlines())["before_recover"])//1000
    record=summary["directions"]["server_to_client"]["first_after_gap_seq"]
    hole=(record-1)*128
    def covers(p):
        return p["sender"]=="server" and p["first"] is not None and p["first"]<=hole<p["end"]
    ingress=next(p for p in wifi if p["sender"]=="client" and p["first"] is not None and fault<p["t"]<clear)
    fill=next(p for p in wifi if covers(p) and p["t"]>=ingress["t"])
    ack=next(p for p in wifi if p["sender"]=="client" and p["ack"]>hole and p["t"]>=fill["t"])
    attempts=[p for p in wired if covers(p) and fault<p["t"]<ingress["t"]]
    def event(p):
        return dict(after_fault_ms=(p["t"]-fault)/1000,first=p["first"],end=p["end"],ack=p["ack"])
    data=dict(record=record,missing_byte=hole,server_wired_attempts=[event(p) for p in attempts],
              first_wifi_ingress=event(ingress),first_wifi_hole_fill=event(fill),first_advancing_ack=event(ack),
              ingress_to_fill_ms=(fill["t"]-ingress["t"])/1000,
              last_wired_attempt_to_ingress_ms=(ingress["t"]-attempts[-1]["t"])/1000 if attempts else None)
    if (directory/"relay-wired.packets.gz").exists():
        moved=re.search(r"^(\S+) address_and_route_moved$",content(directory,"agent.log"),re.M)[1]
        sec,ns=moved.removesuffix("Z").split(".")
        move=int(datetime.fromisoformat(sec+"+00:00").timestamp())*1_000_000+int(ns.ljust(9,"0"))//1000
        tx=lambda path:[p["t"] for p in packets(directory,path,endpoints,origins) if p["sender"]=="client" and p["first"] is not None]
        data["last_wired_client_data_before_logged_move_ms_relay_clock"]=(move-max(t for t in tx("relay-wired") if t<move))/1000
        data["logged_move_to_first_wifi_client_data_ms_relay_clock"]=(min(t for t in tx("relay-wifi") if t>move)-move)/1000
    if trace:
        trace.write("after_fault_ms\tinterface\tsender\tfirst_byte\tend_exclusive\tack_next_byte\tsack_present\tflags\n")
        for p in sorted(wired+wifi,key=lambda r:r["t"]):
            if fault-150_000<=p["t"]<=ack["t"]:
                fields=[(p["t"]-fault)/1000,p["path"],p["sender"],p["first"],p["end"],p["ack"],p["sack"],p["flags"]]
                trace.write("\t".join("" if x is None else str(x) for x in fields)+"\n")
    return data


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture",type=Path)
    parser.add_argument("--timeline",type=argparse.FileType("w"))
    options=parser.parse_args()
    print(json.dumps(analyze(options.capture,options.timeline),indent=2))
