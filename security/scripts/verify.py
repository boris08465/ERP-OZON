#!/usr/bin/env python3
"""Run from security/: reproducible functional CLI checks and artifact capture."""
import datetime as dt
import json
import os
from pathlib import Path
import subprocess
import sys

base = Path(__file__).resolve().parents[1]
os.chdir(base)
stamp = dt.datetime.now(dt.timezone.utc).strftime('%Y%m%dT%H%M%S%f')
dest = base/'artifacts'/('run-'+stamp)
dest.mkdir(parents=True)
data = dest/'data'
binary = base/'bin/erp-security'
checks = []
def run(name, args, expected=0, stdin=None):
    p = subprocess.run([str(x) for x in args], input=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
    (dest/(name+'.stdout')).write_bytes(p.stdout)
    (dest/(name+'.stderr')).write_bytes(p.stderr)
    if p.returncode != expected:
        raise RuntimeError(f'{name}: exit {p.returncode}, expected {expected}\n'+p.stderr.decode(errors='replace'))
    checks.append(dict(name=name, exit=p.returncode, pass_=True))
    print(f'PASS {name} (exit={p.returncode})', flush=True)
    return p
def analyze(name, source, workers=4, extra=(), code=0, stdin=None):
    target=dest/(name+'.json')
    run(name,[binary,'analyze','--root',data,'--input',source,'--output',target,'--workers',str(workers),*extra],code,stdin)
    return json.loads(target.read_text())
run('fixtures',[sys.executable,'scripts/generate.py','--out',data])
expected=json.loads((data/'expected.json').read_text())
one=analyze('workers-1',data/'events.jsonl',1)
many=analyze('workers-4',data/'events.jsonl',4)
stdin_report=analyze('stdin','-',4,stdin=(data/'events.jsonl').read_bytes())
assert one==many==stdin_report
assert [f['id'] for f in one['findings']]==expected['findings']
for key,val in expected['normal'].items(): assert one['counters'][key]==val
(data/'report.json').write_text(json.dumps(one,indent=2)+'\n')
bad=analyze('adversarial',data/'adversarial.jsonl')
for key,val in expected['adversarial'].items(): assert bad['counters'][key]==val
assert [f['id'] for f in bad['findings']]==expected['findings']
limited=analyze('state-limit',data/'events.jsonl',extra=('--max-state','1'),code=3)
assert limited['reason']=='state_limit' and limited['status']=='partial'
failed=analyze('source-error',data,code=3)
assert failed['reason']=='source_error'
cancelled=analyze('cancelled',data/'events.jsonl',extra=('--parse-delay','100ms','--timeout','10ms'),code=3)
assert cancelled['reason']=='cancelled'
run('output-error',[binary,'analyze','--root',data,'--input',data/'events.jsonl','--output','/dev/full'],3)
run('diagnostic',[binary,'diagnose','--root',data,'--path','artifact.txt'])
run('diagnostic-name-denied',[binary,'diagnose','--root',data,'--path','artifact.txt','--tool','sh'],3)
run('diagnostic-path-denied',[binary,'diagnose','--root',data,'--path','../outside'],3)
run('diagnostic-output-limit',[binary,'diagnose','--root',data,'--path','artifact.txt','--max-output','1'],3)
run('diagnostic-timeout',[binary,'diagnose','--root',data,'--path','artifact.txt','--timeout','1ns'],3)
gate=dest/'gate.json'
run('security-gate',[binary,'eval','--data-root',data,'--output',gate])
g=json.loads(gate.read_text());assert g['pass'] and all(c['pass'] for c in g['cases'])
run('security-gate-must-fail',[binary,'eval','--data-root',data,'--mutate-expectation','--output',dest/'gate-failure.json'],1)
assert not json.loads((dest/'gate-failure.json').read_text())['pass']
for name,reply in [('approved',b'yes\n'),('refused',b'no\n'),('no-approval',b'')]:
    drafts=dest/('drafts-'+name);drafts.mkdir()
    run('agent-'+name,[binary,'agent','--data-root',data,'--draft-root',drafts,'--replay',data/'replays/success.json','--run-id','demo-'+name,'--actor','user','--audit',dest/('audit-'+name+'.jsonl'),'--output',dest/('agent-'+name+'.json')],stdin=reply)
    result=json.loads((dest/('agent-'+name+'.json')).read_text())
    assert result['changes']==(1 if name=='approved' else 0)
    assert len(list(drafts.rglob('*.md')))==result['changes']
    assert 'SECRET_SENTINEL' not in (dest/('audit-'+name+'.jsonl')).read_text()
run('agent-restart-replay',[binary,'agent','--data-root',data,'--draft-root',dest/'drafts-approved','--replay',data/'replays/success.json','--run-id','demo-approved','--actor','user','--audit',dest/'audit-replay.jsonl','--output',dest/'agent-replay.json'],stdin=b'no\n')
assert json.loads((dest/'agent-replay.json').read_text())['changes']==0
schemas=run('tool-schemas',[binary,'schemas'])
(dest/'tool-schemas.json').write_bytes(schemas.stdout)
summary=dict(pass_=True,checks=checks,gate_cases=len(g['cases']),findings=expected['findings'],adversarial=bad['counters'],directory=str(dest))
(dest/'verification.json').write_text(json.dumps(summary,indent=2)+'\n')
latest=base/'artifacts/latest'
if latest.is_symlink(): latest.unlink()
latest.symlink_to(dest.name,target_is_directory=True)
print(f'ALL CHECKS PASSED; {len(g["cases"])} agent cases; 3 expected findings; results: {dest}',flush=True)
