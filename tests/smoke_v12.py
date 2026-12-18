"""V1.2 authorization integration tests; use only an isolated demo DB."""
import json, os, time, urllib.request, urllib.error, http.cookiejar
BASE=os.getenv('TEST_BASE','http://127.0.0.1:8081')
PASSWORD=os.environ['TEST_PASSWORD']
class Client:
    def __init__(self):
        self.opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    def req(self,path,data=None,method=None,expect=200):
        r=urllib.request.Request(BASE+path,data=None if data is None else json.dumps(data).encode(),method=method,headers={'Content-Type':'application/json','X-Domain-Manager':'1'})
        try:
            with self.opener.open(r,timeout=35) as res:
                assert res.status==expect,(path,res.status,expect)
                return json.load(res)
        except urllib.error.HTTPError as e:
            assert e.code==expect,(path,e.code,expect,e.read())
            return None
    def login(self,user,pw=PASSWORD): self.req('/api/login',{'username':user,'password':pw})
a=Client();a.login(os.getenv('TEST_USER','admin'))
assert a.req('/api/me')['demo']
users=a.req('/api/users')
legacy=next((u for u in users if u['username']=='legacy-viewer'),None)
if legacy:
    assert legacy['role']=='viewer' and 'domains' in legacy['menus']
    old=Client();old.login('legacy-viewer')
    old.req('/api/domains')
    old.req('/api/users',expect=403)
def create(name,role,menus):
    a.req('/api/users',{'username':name,'password':PASSWORD,'role':role,'enabled':True,'menus':menus})
    return next(u for u in a.req('/api/users') if u['username']==name)
def edit(u,role,menus,enabled=True):
    a.req('/api/users/'+str(u['id']),{'username':u['username'],'password':'','role':role,'enabled':enabled,'menus':menus},'PUT')
op=create('operator-test','operator',['domains','purchase'])
viewer=create('viewer-test','viewer',['domains'])
empty=create('empty-test','operator',[])
a.req('/api/users',{'username':'bad-test','password':PASSWORD,'enabled':True,'role':'operator','menus':['users']},expect=400)
o=Client();o.login(op['username'])
assert o.req('/api/me')['user']['menus']==['domains','purchase']
d=o.req('/api/domains')['items'][0]
o.req('/api/domains/'+str(d['id']),{'usage_status':'active','remark':'operator test'},'PATCH')
o.req('/api/domains/account-options')
o.req('/api/purchase/account-options')
o.req('/api/purchase/rule-options')
o.req('/api/purchase/tasks')
for path in ['/api/accounts','/api/patterns','/api/history','/api/dashboard','/api/sync/config','/api/telegram','/api/audit','/api/users']:
    o.req(path,expect=403)
o.req('/api/users',{'username':'bad','role':'admin'},expect=403)
o.req('/api/accounts',{},expect=403)
v=Client();v.login(viewer['username'])
v.req('/api/domains')
v.req('/api/domains/'+str(d['id']),{'usage_status':'abandoned'},'PATCH',expect=403)
v.req('/api/purchase/tasks',expect=403)
e=Client();e.login(empty['username'])
assert e.req('/api/me')['user']['menus']==[]
e.req('/api/domains',expect=403)
e.req('/api/purchase/tasks',expect=403)
# Operator may buy through assigned menu but may not change account settings.
ac=o.req('/api/purchase/account-options')[0]
p={'name':'V12 authorization pause','mode':'batch','account_id':ac['id'],'domains':'qa12alpha.com\nqa12beta.com','target_count':2,'max_price_cents':2000,'budget_cents':4000,'auto_scan':True,'simulate':True,'dry_run':False,'confirm':True,'check_interval':1,'success_interval':30}
tid=o.req('/api/purchase/tasks',p,expect=201)['id']
edit(op,'operator',['domains'])
assert o.req('/api/me')['user']['menus']==['domains'] # same session, real-time permission
o.req('/api/purchase/tasks',expect=403)
o.req('/api/purchase/tasks',p,expect=403)
paused=a.req('/api/purchase/tasks/'+str(tid))
assert paused['task']['status']=='paused',paused
a.req('/api/purchase/tasks/'+str(tid)+'/resume',{},expect=403)
a.req('/api/purchase/tasks/'+str(tid)+'/cancel',{})
edit(op,'operator',['purchase'])
o.req('/api/domains',expect=403)
o.req('/api/purchase/account-options')
o.req('/api/purchase/rule-options')
o.req('/api/purchase/tasks')
# Grant account view, still cannot edit secrets or spending limits.
edit(op,'operator',['purchase','accounts'])
o.req('/api/accounts')
o.req('/api/accounts/'+str(ac['id']),{},'PUT',expect=403)
o.req('/api/accounts/'+str(ac['id']),{},'DELETE',expect=403)
edit(op,'operator',['domains','purchase'])
# viewer with purchase menu may read, never mutate
edit(viewer,'viewer',['domains','purchase'])
v.req('/api/purchase/tasks')
v.req('/api/purchase/tasks',p,expect=403)
# An admin cannot accidentally remove its own role.
admin=a.req('/api/me')['user']
a.req('/api/users/'+str(admin['id']),{'role':'viewer','enabled':True,'menus':[]},'PUT',expect=400)
# Disabled user loses existing session.
edit(empty,'operator',[],False)
e.req('/api/me',expect=401)
print('PASS V1.2: legacy viewer migration, operator/user menu grants, direct API rejection, read-only viewer, empty menu, live revoke, queued task pause, limited selectors, credential isolation, admin self-protection, disabled session.')
