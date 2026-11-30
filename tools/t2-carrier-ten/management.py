"""Exchange numbered round trips on the Wi-Fi management master and save host time."""
import time,datetime as dt,selectors,subprocess,json,sys
from pathlib import Path
dest=Path(sys.argv[1]); count=int(sys.argv[2]);dest.mkdir(mode=0o700,exist_ok=True)
cmd='''set -eu; set -- $SSH_CONNECTION; test "$1,$3,$4" = 10.98.98.1,10.98.98.2,22; ip route get "$1" from "$3" | grep -q 'dev wmbhsta0'; echo READY; while IFS= read -r token; do echo "$token"; done'''
proc=subprocess.Popen(['ssh','-S','/tmp/ca-rc7-carrier-wifi39','-o','BatchMode=yes','root@10.98.98.2',cmd],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,bufsize=0)
sel=selectors.DefaultSelector();sel.register(proc.stdout,selectors.EVENT_READ)
try:
 assert sel.select(7) and proc.stdout.readline().strip()==b'READY'
 with (dest/'wifi-ssh.jsonl').open('w') as f:
  nonce=str(time.monotonic_ns())
  for i in range(count):
   if (dest/'stop-probes').exists():break
   t=time.monotonic_ns(); token=f'{nonce}-{i}'.encode();ut=dt.datetime.now(dt.timezone.utc).isoformat(timespec='milliseconds')
   proc.stdin.write(token+b'\n'); proc.stdin.flush()
   msg=proc.stdout.readline().strip() if sel.select(.95) else b''
   f.write(json.dumps(dict(utc_send=ut,seq=i,rc=int(msg!=token),host_rtt_ms=round((time.monotonic_ns()-t)/1e6,3)))+'\n');f.flush()
   remaining=1-(time.monotonic_ns()-t)/1e9
   if remaining>0:time.sleep(remaining)
finally:
 proc.stdin.close()
 try:proc.wait(timeout=3)
 except subprocess.TimeoutExpired:proc.terminate(); proc.wait(timeout=3)
