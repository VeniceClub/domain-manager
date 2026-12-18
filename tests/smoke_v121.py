"""Isolated demo database diagnostic test. A test fixture must prepare the
overlapping domain and (for partial mode) the forced SQL error first."""
import json,os,time,urllib.request,http.cookiejar
base=os.getenv('TEST_BASE','http://127.0.0.1:8081')
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def req(path,body=None):
    r=urllib.request.Request(base+path,None if body is None else json.dumps(body).encode(),headers={'X-Domain-Manager':'1','Content-Type':'application/json'})
    return json.load(opener.open(r,timeout=30))
req('/api/login',{'username':'admin','password':os.environ['TEST_PASSWORD']})
assert req('/api/me')['demo']
ac=next(x for x in req('/api/accounts') if x['registrar']=='godaddy')
assert req('/api/sync/run',{'account_id':ac['id']})['queued']==1
for _ in range(45):
    runs=req('/api/sync/runs')['items']
    row=next(x for x in runs if x['account_id']==ac['id'])
    if row['status'] not in ('queued','running'):break
    time.sleep(1)
else:raise AssertionError('sync timeout')
detail=req('/api/sync/runs/'+str(row['id']))
issues=req('/api/sync/runs/'+str(row['id'])+'/issues')
assert detail['skipped_count']==1,detail
assert any(x['code']=='ownership_conflict' and x['domain_name']==f"demo-{ac['id']}-01.example" and x['skipped']==1 for x in issues['items']),issues
mode=os.getenv('TEST_SYNC_MODE','skip')
if mode=='skip':
    assert detail['status']=='success' and detail['failed_count']==0 and detail['unchanged']==5,detail
    assert issues['total']==1
else:
    assert detail['status']=='partial' and detail['failed_count']==1 and detail['unchanged']==4,detail
    assert issues['total']==2
    assert any(x['code']=='db_too_long' and x['skipped']==0 for x in issues['items']),issues
    assert req('/api/sync/runs/'+str(row['id'])+'/issues?size=1&page=2')['total']==2
    assert len(req('/api/sync/runs/'+str(row['id'])+'/issues?size=1&page=2')['items'])==1
print('PASS sync diagnostics',mode,detail['id'],detail['status'],detail['unchanged'],detail['skipped_count'],detail['failed_count'])
