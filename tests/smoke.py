"""Run against a NEW DEMO_MODE=true deployment. Does not make real purchases."""
import json, os, time, urllib.request, http.cookiejar, urllib.error
BASE=os.getenv('TEST_BASE','http://127.0.0.1:8081')
jar=http.cookiejar.CookieJar()
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(jar))
def req(path,data=None,method=None):
    body=None if data is None else json.dumps(data).encode()
    r=urllib.request.Request(BASE+path,data=body,method=method,headers={'Content-Type':'application/json','X-Domain-Manager':'1'})
    try:
        with opener.open(r,timeout=40) as res:return json.load(res)
    except urllib.error.HTTPError as e:
        raise RuntimeError(f'{path}: HTTP {e.code} {e.read().decode()}') from e
def wait(path,fn,seconds=45):
    until=time.monotonic()+seconds
    while time.monotonic()<until:
        v=req(path)
        if fn(v):return v
        time.sleep(1)
    raise AssertionError(f'timed out: {path} {v}')
assert req('/health')['ok']
req('/api/login',{'username':os.getenv('TEST_USER','admin'),'password':os.environ['TEST_PASSWORD']})
assert req('/api/me')['demo'], 'smoke requires demo mode'
domains=req('/api/domains')
assert domains['total']>0
a=domains['items'][0]
req('/api/domains/'+str(a['id']),{'usage_status':'abandoned','remark':'smoke test','abandoned_reason':'smoke test'},'PATCH')
assert req('/api/domains/'+str(a['id']))['usage_status']=='abandoned'
assert req('/api/domains?usage_status=abandoned')['total']>=1
ac=next(x for x in req('/api/accounts') if x['registrar']=='cloudflare')
req('/api/accounts/'+str(ac['id'])+'/test',{})
sync=req('/api/sync/run',{'account_id':a['account_id']})
runs=wait('/api/sync/runs',lambda r:r['items'] and all(x['status'] not in ['queued','running'] for x in r['items']))
assert any(x['status']=='success' for x in runs['items'])
assert req('/api/domains/'+str(a['id']))['usage_status']=='abandoned'
assert req('/api/domains?size=200')['total']==domains['total']
p=req('/api/patterns')[0]
data={'name':'smoke check','mode':'batch','account_id':ac['id'],'domains':'smoke1.com\nsmoke9.com','target_count':2,'max_price_cents':1500,'budget_cents':3000,'dry_run':True}
preview=req('/api/purchase/preview',data)['items']
assert any(x['status']=='available' for x in preview)
assert any(x['status']=='unavailable' for x in preview)
preview2=req('/api/purchase/preview',data)['items']
assert any(x['name']=='smoke9.com' and x['status']=='skipped' for x in preview2)
task=req('/api/purchase/tasks',data)['id']
v=wait('/api/purchase/tasks/'+str(task),lambda r:r['task']['status'] not in ['queued','running'])
assert v['task']['status']=='completed',v
assert any(x['status']=='skipped' for x in v['items'])
for endpoint in ['/api/dashboard','/api/purchase/tasks','/api/purchase/records','/api/history','/api/sync/config','/api/telegram','/api/telegram/logs','/api/users','/api/audit']:
    req(endpoint)
try:
    req('/api/purchase/tasks',{**data,'dry_run':False,'confirm':True,'approved':[{'name':'smoke1.com','price_cents':950}]})
    raise AssertionError('real purchase must be disabled')
except RuntimeError as e:
    assert 'HTTP 403' in str(e)
print('PASS: login, domain list/filter/edit, sync/retention, history dedup, dry-run job, API pages, real purchase gate.')
