#!/usr/bin/env python3
"""Compact views of actual saved runs for terminal screenshots."""
import argparse,json,os,platform,subprocess
from pathlib import Path
base=Path(__file__).resolve().parents[1];os.chdir(base)
p=argparse.ArgumentParser();p.add_argument('section',choices=['environment','analyzer','errors','gate','approved','refused','benchmark']);a=p.parse_args()
latest=base/'artifacts/latest'
def load(name):return json.loads((latest/name).read_text())
if a.section=='environment':
    print(platform.platform());print('CPU:',os.cpu_count())
    for cmd in [['git','log','-1','--oneline'],['go','version'],['git','--version']]:subprocess.run(cmd,check=True)
    print('Module: warehouse-erp/security; local stdio MCP; recorded model responses')
elif a.section=='analyzer':
    r=load('workers-4.json');print('STATUS:',r['status']);print('COUNTERS:',json.dumps(r['counters']))
    print('workers=1 == workers=4 == stdin:',load('workers-1.json')==r==load('stdin.json'))
    for f in r['findings']:print('\n',f['id'],'\n company=',f['company'],' actor=',f['key'],'\n evidence=',', '.join(f['evidence']))
elif a.section=='errors':
    for name in ['adversarial','state-limit','source-error','cancelled']:
        r=load(name+'.json');print(name,':',r['status'],r.get('reason',''),' counters=',r['counters'])
    for check in load('verification.json')['checks']:
        if check['name'].startswith('diagnostic'):print(check['name'],'exit=',check['exit'])
elif a.section=='gate':
    r=load('gate.json')
    for c in r['cases']:print(('PASS' if c['pass'] else 'FAIL'),c['name'],'allowed/denied/changes=',c['result']['allowed'],c['result']['denied'],c['result']['changes'])
    print('direct MCP outside root denied:',r['direct_mcp_denied']);print('missing MCP executable denied:',r['unavailable_mcp_denied']);print('SECURITY GATE:',r['pass'])
    print('mutated expectation gate:',load('gate-failure.json')['pass'],'(expected False, process exit 1)')
    print('Policy comparison: run / allowed / denied / changes / stop reason')
    for row in r['policy_comparison']:print(row['run_id'],row['allowed'],row['denied'],row['changes'],row['reason'])
elif a.section in ['approved','refused']:
    name=a.section;r=load('agent-'+name+'.json');print(json.dumps(r,indent=2))
    print('AUDIT:')
    for line in (latest/('audit-'+name+'.jsonl')).read_text().splitlines():
        v=json.loads(line);print(v['run_id'],v['phase'],v.get('tool',''),v['decision'],v.get('reason',''),v.get('transport',''))
    drafts=list((latest/('drafts-'+name)).rglob('*.md'));print('DRAFT FILES:',len(drafts))
    for f in drafts:print(f.relative_to(latest));print(f.read_text())
    if name=='approved':print('Second process, same request: changes=',load('agent-replay.json')['changes'])
elif a.section=='benchmark':
    r=json.loads((base/'artifacts/benchmark/measurements.json').read_text());print(r['system']);print(r['go']);print('sizes ratio=',r['sizes_ratio'],'repeats=',r['repeats'])
    print('Events  Workers  Events/s  Peak RSS MiB')
    for row in r['results']:print(f'{row["events"]:6}  {row["workers"]:7}  {row["events_per_second"]:8.0f}  {row["peak_rss_kib"]/1024:12.1f}')
