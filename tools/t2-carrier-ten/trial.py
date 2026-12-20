import subprocess, pathlib, sys, time, concurrent.futures, shlex
from datetime import datetime, timezone
import json
import bundle
import reset_witness
diagnostic = "--diagnostic" in sys.argv[3:]
lab=pathlib.Path(sys.argv[1]).resolve()
port=int(sys.argv[2])
if not 53118 <= port <= 53127:
    raise SystemExit("trial source port out of range")
expected_digest = bundle.ELF_SHA
if "--wake-abba" in sys.argv[3:]:
    if not diagnostic or port not in bundle.WAKE_ARMS:
        raise SystemExit("unassigned wake diagnostic slot")
    expected_digest = bundle.WAKE_ARMS[port]
out=lab/'hardware'
out.mkdir(exist_ok=False)
hosts=dict(bundle.HOSTS)
staged={}
def now():return datetime.now(timezone.utc).isoformat(timespec='milliseconds')
def run(n, tag, command, binary=None, timeout=30):
    mux,host=hosts[n]
    p=subprocess.run(['ssh','-o','BatchMode=yes','-o','ConnectTimeout=4','-S',mux,host,command],input=binary,capture_output=True,timeout=timeout)
    txt=(p.stdout+p.stderr).decode(errors='replace')
    (out/(n+'-'+tag)).write_text(f'{now()} rc={p.returncode}\n'+txt)
    print(n,tag,p.returncode,txt[-400:],flush=True)
    if p.returncode: raise RuntimeError(f'{n}/{tag} rc={p.returncode}')
    return txt
def d(n):return '/tmp/ca-service-wired-'+n
def guard(n, tag, action, timeout=30):
    return run(n,tag,'sh '+d(n)+'/guard '+action,timeout=timeout)
def stage(n):
    entry=json.loads((lab.parent/("cache-"+n+".json")).read_text())
    bundle.materialize(n,entry)
    (out/(n+"-stage")).write_text("pinned bundle copied to fresh private state directory\n")
    staged[n]=True
    guard(n,'preflight','check')
def relay_clock(tag):
    expr='local n=require("nixio"); local function t() local s,u=n.gettimeofday(); return s+u/1000000 end; local a=t(); local f=assert(io.open("/proc/uptime")); local v=f:read("*n"); f:close(); local b=t(); print(string.format("%.6f %.2f %.6f",a,v,b))'
    run('39',tag,'lua -e '+shlex.quote(expr))
def root_clock(tag):
    expr='local n=require("nixio"); local function t() local s,u=n.gettimeofday(); return s+u/1000000 end; local a=t(); local f=assert(io.open("/proc/uptime")); local v=f:read("*n"); f:close(); local b=t(); print(string.format("%.6f %.2f %.6f",a,v,b))'
    run('38',tag,'lua -e '+shlex.quote(expr))
pd='/tmp/ca-eth-rc7-flow-guard'
phyarmed=False
phystaged=False
active={}
try:
    with concurrent.futures.ThreadPoolExecutor() as pool:
        for task in [pool.submit(stage,n) for n in hosts]:task.result()
    hosts['39']=('/tmp/ca-rc7-carrier-wifi39','root@10.98.98.2')
    run('39','management','set -eu; set -- $SSH_CONNECTION; test "$1" = 10.98.98.1; test "$3" = 10.98.98.2; test "$4" = 22; echo wifi_authenticated; ip route get 10.98.98.1 from 10.98.98.2; iw dev wmbhsta0 link | head -1')
    run('39','stage-phy','umask 077; mkdir -m 700 '+pd+' && cd '+pd+' && cat >guard && chmod 700 guard && sh -n guard && sha256sum guard',binary=(bundle.TOOLS/'phy.sh').read_bytes());phystaged=True
    run('39','executable','cd '+d('39')+' && sha256sum cameshd && test "$(sha256sum cameshd | cut -d\' \' -f1)" = '+expected_digest+' && ./cameshd version')
    active['38']=True
    guard('38','start','start',45)
    active['39']=True
    guard('39','start','start',45)
    guard('39','wired','test')
    run('39','arm-phy','sh '+pd+'/guard start');phyarmed=True
    run('39','approve-phy','sh '+pd+'/guard approve; test -s '+pd+'/ready && kill -0 "$(cat '+pd+'/ready)" && echo local_watchdog_live')
    if diagnostic:
        for n in hosts:
            run(n,'diag-arm',reset_witness.start(n,port))
            run(n,'diag-before',reset_witness.counters(n,port))
    guard('38','start-stream','flow')
    guard('39','start-stream',f'flow {port}')
    run('39','pre-flow','for i in $(seq 1 35); do grep -q "^rx,12," '+d('39')+'/client.csv && exit 0; usleep 100000; done; exit 1')
    run('38','established','grep -q "^rx,12," '+d('38')+'/server.csv && grep "^socket,start" '+d('38')+'/server.csv')
    if diagnostic:
        for n in hosts:
            run(n,'diag-admitted',reset_witness.admission(n,port))
            run(n,'diag-established',reset_witness.counters(n,port))
    root_clock('sync-first'); relay_clock('clock-before-fault')
    with concurrent.futures.ThreadPoolExecutor() as pool:
        fault=pool.submit(run,'39','physical-fault','sh '+pd+'/guard fault',timeout=27)
        run('39','wifi-during-carrier','set -eu; for i in $(seq 1 40); do test "$(cat /sys/class/net/eth0/carrier)" = 0 && break; usleep 100000; done; test "$(cat /sys/class/net/eth0/carrier)" = 0; set -- $SSH_CONNECTION; test "$1" = 10.98.98.1; test "$3" = 10.98.98.2; echo wifi_ssh_during_carrier_0; cut -d" " -f1 /proc/uptime; cat /sys/class/net/eth0/carrier; ip route get 10.98.98.1 from 10.98.98.2')
        run('38','root-during-fault','cut -d" " -f1 /proc/uptime; echo root_eth_carrier=$(cat /sys/class/net/eth0/carrier); echo root_controller_pid=$(pidof cameshd); wm=$(cat /sys/class/net/wmbh0/ifindex); echo root_ap_ifindex=$wm')
        run('39','wireless-selected','i=0; until grep -q service_verified_on_wireless_fallback '+d('39')+'/agent.log; do i=$((i+1)); [ "$i" -lt 60 ] || { echo fallback_not_verified; break; }; usleep 100000; done; ip route get 198.18.213.1 from 198.18.210.2; cut -d" " -f1 /proc/uptime; cat /sys/class/net/eth0/carrier')
        guard('38','counter-fault','stats')
        fault.result()
    relay_clock('clock-after-recover')
    run('39','wired-selected','i=0; until grep -q primary_service_verified_after_return '+d('39')+'/agent.log; do i=$((i+1)); [ "$i" -lt 140 ] || { echo return_not_verified; break; }; usleep 100000; done')
    run('39','return-path-receipt','date -u; cut -d" " -f1 /proc/uptime; ip -4 rule show; ip -4 route show table 2417; ip -4 route get 198.18.213.1 from 198.18.210.2; for n in eth0 wr3v; do cat /sys/class/net/$n/carrier; done; tail -16 '+d('39')+'/agent.log')
    root_clock('sync-last')
    guard('39','returned','test')
    guard('38','counter-return','stats')
    run('39','fin','for i in $(seq 1 150); do grep -q "^socket,end" '+d('39')+'/client.csv && exit 0; usleep 200000; done; exit 1',timeout=35)
    run('38','fin','grep "^socket,end" '+d('38')+'/server.csv')
    run('38','backend-routes','ip netns exec wr3svc ip -4 rule show; ip netns exec wr3svc iptables -t mangle -nvxL PREROUTING; ip netns exec wr3svc iptables -t mangle -nvxL OUTPUT; for n in wr3gw wr3air wr3svc; do ip netns exec "$n" iptables -t nat -S; done')

finally:
    if phystaged:
        if phyarmed:
            run('39','phy-restore','sh '+pd+'/guard restore && cat /sys/class/net/eth0/carrier && ssdk_sh port linkstatus get 1')
            run('39','carrier-series','cd '+pd+'; test ! -e carrier-1.csv || cat carrier-1.csv')
            run('39','route-on-carrier','cd '+pd+'; test ! -f route-state || cat route-state')
        run('39','phy-stop','cd '+pd+'; test ! -e owner || { test -e restored && test "$(cat /sys/class/net/eth0/carrier)" = 1; }; sleep 1; cd '+pd+' && rm -f guard identity owner deadline ready management.ok route-state fault.started cycle.number carrier-1.csv action-1.log poweron-1.log poweron.log watch.log restored && cd / && rmdir '+pd+' && echo phy_stage_removed')
    for n in ['39','38']:
        if n not in staged:continue
        name=d(n)
        cleaned=n not in active
        if n in active:
            selected=['client.csv','client.err','wr3v.frames','wmbhsta0.frames','wr3v.capture','wmbhsta0.capture'] if n=='39' else ['server.csv','server.err','wr3air.frames','wr3gw.frames','wr3air.capture','wr3gw.capture']
            if diagnostic:
                run(n,'diag-final',reset_witness.counters(n,port))
                selected += [f for f in reset_witness.paths(n) if not f.endswith('.pid')]
            for filename in selected:
                run(n,filename,'if test -f '+name+'/'+filename+'; then cat '+name+'/'+filename+'; fi')

        if n in active:
            try:
                if n=='39':run(n,'agent-log','test ! -f '+name+'/agent.log || cat '+name+'/agent.log')
                guard(n,'restored','stop')
                run(n,'local-rollback','cmp '+name+'/before '+name+'/after && test -e '+name+'/clean && echo baseline-restored')
                cleaned=True
            except Exception as e:print(e,flush=True)
        if n=='38' and n in active:
            run(n,'rf-witness','test ! -e '+name+'/air.packets || { wc -l '+name+'/air.packets; tail -8 '+name+'/air.packets; }; test ! -f '+name+'/edge.packets || { wc -l '+name+'/edge.packets; tail -8 '+name+'/edge.packets; }')
        if cleaned:
            files={'38':'stream server.csv server.err wr3air.frames wr3gw.frames wr3air.capture wr3gw.capture edge.capture edge.packets guard after before clean watch.log watch.pid wr3v.owned wr3a.owned wr3svc.owned wr3gw.owned wr3air.owned observer.pid air.packets air.capture http.log www/index.html','39':'wr3v.frames wmbhsta0.frames wr3v.pid wmbhsta0.pid wr3v.capture wmbhsta0.capture stream client.csv client.err stream.pid guard cameshd SHA256SUMS key before after clean agent.log agent.pid status.json watch.log watch.pid vlan.owned ctrl.owned'}[n].split()
            if diagnostic: files += reset_witness.paths(n)
            cmd='cd '+name+' && '
            if n in active:cmd+='if [ -s watch.pid ]; then for i in 1 2 3 4; do [ ! -e /proc/$(cat watch.pid)/cmdline ] && break; usleep 400000; done; fi; '
            cmd+='rm -f '+' '.join(files)
            if n=='38':cmd+='; [ ! -d www ] || rmdir www'
            cmd+='; cd / && rmdir '+name+' && test ! -e '+name+' && echo owned-stage-removed'
            run(n,'stage-removed',cmd)
