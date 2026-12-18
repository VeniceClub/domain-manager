"""Run on an isolated demo database. Simulates purchases, never charges externally."""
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
assert req('/api/me')['demo']
rules=req('/api/patterns')
preset=next(x for x in rules if x['rule_type']=='combine' and x['name']=='双数字 + 指定字母')
pv=req('/api/patterns/preview',{**preset,'enabled':bool(preset['enabled']),'prefix':'sy'})
assert pv['total']==143 and pv['items'][0]=='sy11w.com' and pv['items'][11]=='sy22w.com',pv
assert any(x['rule_type']=='regex' for x in rules),'V1.0 rules retained'
rule={'name':'V11 smoke combo','rule_type':'combine','numbers':'99,11,22,11','letters':'w,a,w','suffix':'.com','remark':'smoke','enabled':True}
req('/api/patterns',rule)
rid=next(x['id'] for x in req('/api/patterns') if x['name']==rule['name'])
req('/api/patterns/'+str(rid),{**rule,'remark':'edited'},'PUT')
pv=req('/api/patterns/preview',{**rule,'prefix':'qa'})
assert pv['items']==['qa99w.com','qa99a.com','qa11w.com','qa11a.com','qa22w.com','qa22a.com'],pv
ac=next(x for x in req('/api/accounts') if x['registrar']=='cloudflare')
p={'name':'V11 target test','mode':'regex','account_id':ac['id'],'pattern_id':rid,'prefix':'qa','candidate_limit':100,'target_count':2,'max_price_cents':2000,'budget_cents':4000,'dry_run':False,'auto_scan':True,'simulate':True,'confirm':True,'auto_renew':True,'check_interval':1,'success_interval':1}
local=req('/api/purchase/candidates',p)
assert local['total']==6,local
tid=req('/api/purchase/tasks',p)['id']
# Snapshot preserves generated candidates if the underlying saved rule is deleted.
req('/api/patterns/'+str(rid),{},'DELETE')
v=wait('/api/purchase/tasks/'+str(tid),lambda x:x['task']['status'] not in ['queued','running'],60)
assert v['task']['status']=='completed' and v['task']['success_count']==2 and v['task']['spent_cents']==1900 and v['task']['simulate']==1,v
assert [x['status'] for x in v['items']]==['unavailable','unavailable','purchased','purchased','not_run','not_run'],v
assert '已达目标' in v['task']['message']
snapshot=v['task']['rule_snapshot']
if isinstance(snapshot,str):snapshot=json.loads(snapshot)
assert snapshot['name']==rule['name']
owned=req('/api/domains?q=qa11')['items']
assert len(owned)==2 and all(x['auto_renew']==1 for x in owned),owned
req('/api/patterns',{**rule,'name':'V11 budget rule'})
rid2=next(x['id'] for x in req('/api/patterns') if x['name']=='V11 budget rule')
p={**p,'name':'V11 budget test','pattern_id':rid2,'target_count':5,'budget_cents':950,'auto_renew':False}
local=req('/api/purchase/candidates',p)
assert local['items']==['qa22w.com','qa22a.com'],local
tid2=req('/api/purchase/tasks',p)['id']
v2=wait('/api/purchase/tasks/'+str(tid2),lambda x:x['task']['status'] not in ['queued','running'],60)
assert v2['task']['status']=='completed' and v2['task']['success_count']==1 and v2['task']['spent_cents']==950,v2
assert [x['status'] for x in v2['items']]==['purchased','not_run'],v2
assert '预算' in v2['task']['message']
owned=req('/api/domains?q=qa22')['items'];assert len(owned)==1 and owned[0]['auto_renew']==0,owned
assert req('/api/purchase/candidates',p)['items']==['qa22a.com']
try:
 req('/api/purchase/tasks',{**p,'simulate':False})
 raise AssertionError('live purchase gate bypassed')
except RuntimeError as e:assert 'HTTP 403' in str(e)
assert any(x['simulate']==1 for x in req('/api/purchase/records')['items'])
print('PASS V1.1: original 143 rule + ordered/deduped rule preview + CRUD + historical skip + saved rule snapshot + target stop + budget stop + renewal flags + no real purchase.')
