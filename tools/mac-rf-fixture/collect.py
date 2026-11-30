"""Read the associated Mac radio and probe its directly connected IPv4 gateway."""
import concurrent.futures
import datetime
import ipaddress
import json
import re
import secrets
import socket
import struct
import subprocess
import sys
import time
from pathlib import Path

DURATION = 140
INTERVAL = 0.1
DEADLINE = 0.080
IP_BOUND_IF = 25  # Darwin netinet/in.h
T2_MANAGEMENT = ('10.255.255.38', '10.255.255.39')
JXA = """
ObjC.import("CoreWLAN");
const w=$.CWWiFiClient.sharedWiFiClient.interface;
JSON.stringify([ObjC.unwrap(w.interfaceName),Number(w.rssiValue),Number(w.transmitRate),
 Boolean(w.powerOn),Number(w.wlanChannel.channelNumber)])
"""


def read(*args):
    try:
        return subprocess.check_output(args, text=True, stderr=subprocess.DEVNULL, timeout=3)
    except (subprocess.SubprocessError, OSError):
        raise ValueError(f'{args[0]} diagnostic unavailable') from None


def route_interface(target):
    info = read('route', '-n', 'get', target)
    return re.search(r'^\s*interface: (\S+)$', info, re.M).group(1)


def rf():
    return json.loads(read('osascript', '-l', 'JavaScript', '-e', JXA))


def route_state(name):
    src = read('ipconfig', 'getifaddr', name).strip()
    gw = read('ipconfig', 'getoption', name, 'router').strip()
    mask = read('ipconfig', 'getoption', name, 'subnet_mask').strip()
    if ipaddress.ip_address(gw) not in ipaddress.ip_network(f'{src}/{mask}', strict=False):
        raise ValueError('gateway outside WLAN subnet')
    if gw in T2_MANAGEMENT or route_interface(gw) != name or any(route_interface(a) == name for a in T2_MANAGEMENT):
        raise ValueError('gateway and T2 management path separation unverified')
    direct = read('route', '-n', 'get', '-ifscope', name, gw)
    flags = set(re.search(r'flags: <([^>]*)>', direct).group(1).split(','))
    if not {'HOST','LLINFO','ROUTER'} <= flags or 'GATEWAY' in flags:
        raise ValueError('direct WLAN router neighbor unverified')
    return src, gw


def checksum(data):
    s = sum(struct.unpack(f'!{len(data)//2}H', data))
    s = (s & 65535) + (s >> 16)
    return ~((s & 65535) + (s >> 16)) & 65535


def wait_at(t):
    time.sleep(max(0.0, t - time.monotonic()))


def probes(start, name, src, gw):
    rows = []
    token, ident = secrets.token_bytes(16), secrets.randbits(16)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM, socket.IPPROTO_ICMP) as sock:
        index = socket.if_nametoindex(name)
        sock.setsockopt(socket.IPPROTO_IP, IP_BOUND_IF, index)
        sock.bind((src, 0))
        sock.connect((gw, 0))
        if sock.getsockopt(socket.IPPROTO_IP, IP_BOUND_IF) != index or sock.getsockname()[0] != src:
            raise ValueError('ICMP device/source binding failed')
        for i in range(DURATION*10):
            when = start + i*INTERVAL
            wait_at(when)
            payload = token + struct.pack('!I', i)
            header = struct.pack('!BBHHH', 8, 0, 0, ident, i)
            packet = struct.pack('!BBHHH', 8, 0, checksum(header+payload), ident, i) + payload
            before = time.monotonic()
            sock.send(packet)
            after = time.monotonic()
            row = {'seq': i, 'send_ms': round((before-start)*1000,3), 'send_done_ms': round((after-start)*1000,3), 'rtt_ms': None}
            while (remaining := before + DEADLINE - time.monotonic()) > 0:
                sock.settimeout(remaining)
                try:
                    data, address = sock.recvfrom(1024)
                except TimeoutError:
                    break
                received = time.monotonic()
                offset = (data[0] & 15)*4 if data and data[0] >> 4 == 4 else 0
                if address[0] == gw and data[offset:offset+2] == b'\x00\x00' and data[offset+8:] == payload and received <= before+DEADLINE:
                    row['rtt_ms'] = round((received-before)*1000,3)
                    break
            rows.append(row)
    return rows


def capture(dest):
    name, _, _, power, associated = rf()
    if not (name and power and associated):
        raise ValueError('active WLAN unavailable')
    src, gw = route_state(name)
    channel = associated
    observations = []
    utc = datetime.datetime.now(datetime.timezone.utc).isoformat()
    start = time.monotonic() + 0.2
    with concurrent.futures.ThreadPoolExecutor(1) as pool:
        future = pool.submit(probes, start, name, src, gw)
        for i in range(DURATION//2):
            wait_at(start + 2*i)
            if future.done():
                future.result()
            before = time.monotonic()
            n, rssi, rate, on, associated = rf()
            valid = n == name and on and associated == channel and route_interface(gw) == name
            if not valid or not -127 <= rssi < 0 or rate <= 0:
                raise ValueError('Wi-Fi association or measured RF invalid')
            after = time.monotonic()
            observations.append({'start_ms':round((before-start)*1000,3),'end_ms':round((after-start)*1000,3),'rssi_dbm':rssi,'tx_phy_mbps':rate})
        pings = future.result()
    if route_state(name) != (src, gw):
        raise ValueError('WLAN source or gateway changed')
    record = {'utc_at_start_minus_200ms':utc,'seconds':DURATION,'probe_interval_ms':100,'probe_deadline_ms':80,'source_and_interface_bound':True,'local_gateway_route_verified_start_end':True,'same_channel_and_gateway_route_each_rf_read':True,'ap_association_identity_verified':False,'t2_management_routes_distinct':True,'rf':observations,'icmp':pings}
    with dest.open('x') as f:
        json.dump(record,f,separators=(',',':'))
        f.write('\n')


if __name__ == '__main__':
    capture(Path(sys.argv[1]))
