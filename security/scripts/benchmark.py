#!/usr/bin/env python3
"""Fresh child process per measurement; wait4 supplies its own peak RSS."""
import argparse
import json
import os
from pathlib import Path
import platform
import statistics
import subprocess
import sys
import time

p=argparse.ArgumentParser()
p.add_argument('--small',type=int,default=100000)
p.add_argument('--large',type=int,default=1000000)
p.add_argument('--repeats',type=int,default=3)
a=p.parse_args()
if a.large<a.small*10 or a.large>1000000 or a.repeats<1:p.error('use two sizes differing by >=10, large<=1000000')
base=Path(__file__).resolve().parents[1];os.chdir(base)
out=base/'artifacts/benchmark';out.mkdir(parents=True,exist_ok=True)
binary=base/'bin/erp-security';rows=[]
for n in [a.small,a.large]:
    data=out/str(n)
    subprocess.run([sys.executable,'scripts/generate.py','--out',str(data),'--count',str(n)],check=True)
    canonical=None
    for workers in [1,4]:
        samples=[]
        for repeat in range(a.repeats):
            target=data/f'report-w{workers}-{repeat}.json'
            start=time.perf_counter()
            child=subprocess.Popen([str(binary),'analyze','--root',str(data),'--input',str(data/'benchmark.jsonl'),'--workers',str(workers),'--max-seen','1000000','--timeout','60s','--output',str(target)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            _,status,usage=os.wait4(child.pid,0);child.returncode=os.waitstatus_to_exitcode(status)
            elapsed=time.perf_counter()-start
            if child.returncode:raise RuntimeError('benchmark analyzer failed')
            report=json.loads(target.read_text())
            if canonical is None:canonical=report
            assert report==canonical
            samples.append(dict(seconds=elapsed,events_per_second=n/elapsed,peak_rss_kib=usage.ru_maxrss))
        row=dict(events=n,workers=workers,queue=32,max_state=4096,max_seen=1000000,seconds=statistics.median(s['seconds'] for s in samples),events_per_second=statistics.median(s['events_per_second'] for s in samples),peak_rss_kib=max(s['peak_rss_kib'] for s in samples),samples=samples)
        rows.append(row)
        print(f'{n:>7} events  workers={workers}  {row["events_per_second"]:>10.0f} events/s  peak RSS={row["peak_rss_kib"]/1024:.1f} MiB',flush=True)
info=dict(system=platform.platform(),cpu_count=os.cpu_count(),go=subprocess.check_output(['go','version'],text=True).strip(),sizes_ratio=a.large/a.small,repeats=a.repeats,results=rows)
(out/'measurements.json').write_text(json.dumps(info,indent=2)+'\n')
print('Saved artifacts/benchmark/measurements.json')
