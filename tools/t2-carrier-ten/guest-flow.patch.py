"""Extend the ba6c2ca9 guest lab's carrier branch with its bidirectional stream."""
import sys
from pathlib import Path
src = Path(sys.argv[1]).read_text()
assert src.count('echo WAIT_FOR_HOST_CARRIER_DOWN') == 1
src = src.replace('1) test -z "$stream"', '1) test -x "$stream"')
src = src.replace('    echo WAIT_FOR_HOST_CARRIER_DOWN', '''    port=${WMESH_LAB_STREAM_PORT:?}
    p "$stream" -listen -endpoint 198.18.88.1:8081 -count 220 > "$d/server.csv" 2> "$d/server.err" &
    server_pid=$!
    sleep .3
    c "$stream" -endpoint 198.18.88.1:8081 -source "198.18.80.2:$port" -count 220 > "$d/client.csv" 2> "$d/client.err" &
    client_pid=$!
    n=0
    until grep -q '^rx,12,' "$d/server.csv" && grep -q '^rx,12,' "$d/client.csv"; do
        n=$((n+1)); [ "$n" -lt 70 ]; sleep .1
    done
    echo WAIT_FOR_HOST_CARRIER_DOWN''')
src = src.replace("    echo 'PASS carrier recovery", '''    wait "$client_pid"; wait "$server_pid"
    for f in client.csv server.csv; do
        awk -F, '$1=="socket" && $2=="start"{starts++; id=$4; a=$5; b=$6} $1=="rx"{if($2!=++rx)bad=1} $1=="socket" && $2=="end"{ends++; if($4!=id||$5!=a||$6!=b)bad=1} END{exit (bad||rx!=220||starts!=1||ends!=1)}' "$d/$f"
        grep '^socket,' "$d/$f"
    done
    echo 'PASS 220 ordered bidirectional frames on original sockets'
    echo 'PASS carrier recovery''')
sys.stdout.write(src)
