import pathlib, subprocess, time, json, re, os
d=pathlib.Path(__file__).resolve().parent
sync=d/'sync'
stage=(d/'stage').read_text().strip()
assert re.fullmatch(r'/tmp/camesh-roam-root\.\w{6}',stage)
for i in range(1,11):
    key=f'{i:02}'
    ready=sync/f'ready.{key}'
    until=time.monotonic()+75
    while not ready.exists() and time.monotonic()<until:
        time.sleep(.05)
    if not ready.exists(): break
    side=ready.read_text().strip()
    assert side in ('a','b'),repr(side)
    start=time.time()
    cmd=f'cd {stage} && date +%s && sh campaign {stage} {side}'
    proc=subprocess.Popen(['ssh','-S','/tmp/ca-roam10-38','root@10.255.255.38',cmd],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
    (sync/f'sent.{key}').write_text(f'{start:.6f} {side}\n')
    out=proc.communicate(timeout=18)[0]
    (d/f'receipt.{key}').write_text(out)
    result=dict(attempt=i,side=side,rc=proc.returncode,authorized='target_authorized uptime=' in out,start=start,end=time.time())
    (sync/f'result.{key}').write_text(json.dumps(result)+'\n')
    print(result,flush=True)
