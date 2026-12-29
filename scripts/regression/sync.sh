#!/usr/bin/env bash
# Octopus v0.8.48 behavior checks. Regression checks for fixed behavior.
# Run with bash on Linux. The production database is never opened.
# No real API keys are used. A temporary SQLite file is removed on exit.
set -eu
umask 077
binary="${1:?pass the path to an Octopus test binary}"
test -x "$binary"
binary="$(realpath "$binary")"
unshare -Urn bash -eu -c 'ip link set lo up; exec python3 -I - "$1"' _ "$binary" <<'PY'
import http.client, http.server, json, sqlite3, subprocess, sys, tempfile, threading, time
from pathlib import Path
import socket
if [name for _,name in socket.if_nameindex()] != ['lo']:
    raise RuntimeError("Expected loopback-only network namespace")
model='grok-4.7'
state={'allowed':['default'],'calls':0,'auth':True,'sent':[],'mode':'normal'}
class Mock(http.server.BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def reply(self,code,obj):
        data=json.dumps(obj).encode() if isinstance(obj,dict) else obj
        self.send_response(code)
        self.send_header('Content-Type','application/json' if isinstance(obj,dict) else 'text/html')
        self.send_header('Content-Length',str(len(data)))
        self.end_headers()
        self.wfile.write(data)
    def do_GET(self):
        if self.path=='/api/pricing':
            return self.reply(200,dict(success=True,data=[dict(model_name=model,enable_groups=state['allowed'],supported_endpoint_types=['openai'])]))
        if self.path.endswith('/models') and state['mode']=='business-error':
            return self.reply(200,dict(success=False,message='maintenance'))
        if self.path.endswith('/models') and state['mode']=='empty-body':
            return self.reply(204,b'')
        if self.path.endswith('/models') and state['mode']=='legitimate-empty':
            return self.reply(200,dict(data=[]))
        if self.path.endswith('/models') and state['mode']=='other-only':
            return self.reply(200,dict(data=[dict(id='other')]))
        if self.path=='/v1/models':
            if not state['auth']:
                return self.reply(403,dict(error=dict(message='No permission to access group grok')))
            return self.reply(200,dict(object='list',data=[dict(id=model,object='model',created=0,owned_by='mock',supported_endpoint_types=['openai'])]))
        self.reply(200,b'<!doctype html><title>New API</title>')
    def do_POST(self):
        body=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))) or b'{}')
        if self.path not in ['/v1/chat/completions','/chat/completions'] or body.get('model')!=model:
            return self.reply(404,dict(error=dict(message='unexpected endpoint or model')))
        state['sent'].append('original' if self.headers.get('Authorization','').endswith('isolatedtest') else 'replacement')
        state['calls']+=1
        self.reply(200,dict(id='chatcmpl-test',model=model,created=int(time.time()),object='chat.completion',choices=[dict(index=0,finish_reason='stop',message=dict(role='assistant',content='OK'))],usage=dict(prompt_tokens=1,completion_tokens=1,total_tokens=2)))
def req(path,body=None,auth=None,method=None):
    attrs={'Content-Type':'application/json'}
    if auth: attrs['Authorization']='Bearer '+auth
    c=http.client.HTTPConnection('127.0.0.1',18080,timeout=12)
    try:
        c.request(method or ('GET' if body is None else 'POST'),path,None if body is None else json.dumps(body),attrs)
        r=c.getresponse()
        data=r.read()
        return r.status,json.loads(data)
    finally: c.close()
jwt=''
def api(path,body=None):
    code,j=req('/api/v1/'+path,body,jwt)
    if code!=200 or 'data' not in j: raise RuntimeError((path,code,j.get('message'),j.get('code')))
    return j['data']
def relay(phase):
    before=state['calls']
    status,j=req('/v1/chat/completions',dict(model=model,messages=[dict(role='user',content='Reply only OK')],max_tokens=16,stream=False),key)
    print(phase, 'HTTP', status, 'upstream calls', state['calls'] - before, flush=True)
    return status,state['calls']-before
with tempfile.TemporaryDirectory(prefix='oct-isolated-') as wd, http.server.ThreadingHTTPServer(('127.0.0.1',18181),Mock) as serv:
    threading.Thread(target=serv.serve_forever,daemon=True).start()
    wd=Path(wd)
    (wd/'data').mkdir()
    config={'server':{'port':18080,'host':'127.0.0.1'},'database':{'type':'sqlite','path':str(wd/'data'/'sandbox.db')}}
    (wd/'data'/'config.json').write_text(json.dumps(config))
    with open(wd/'sandbox.log','w') as log:
        proc=subprocess.Popen([sys.argv[1],'start','--config',str(wd/'data'/'config.json')],cwd=wd,env={'HOME':str(wd),'PATH':'/usr/bin:/bin'},stdout=log,stderr=log)
        try:
            for _ in range(150):
                if proc.poll()!=None: raise RuntimeError('startup failed')
                try:
                    jwt=api('user/login',{'username':'admin','password':'admin','expire':60})['token']
                    break
                except ConnectionRefusedError: time.sleep(.08)
            assert jwt
            db=sqlite3.connect('file:'+str(wd/'data'/'sandbox.db')+'?mode=ro',uri=True)
            site=api('site/create',dict(id=701,name='sandbox',platform='new-api',base_url='http://127.0.0.1:18181',enabled=True))
            account=api('site/account/create',dict(id=802,site_id=701,name='grok',credential_type='api_key',api_key='sk-synthetictokenforisolatedtest',enabled=True,auto_sync=False,auto_checkin=False))
            assert (site['id'],account['id'])==(701,802)
            key=api('apikey/create',dict(name='sandbox',enabled=True))['api_key']
            def one(query, args=()):
                return db.execute(query, args).fetchone()[0]

            def sync():
                return api('site/account/sync/802', {})['status']

            root = 'site-channel/701/account/802/'
            def put(path, **attrs):
                body = [dict(group_key='default', model_name=model, **attrs)]
                status, _ = req('/api/v1/' + root + path, body, jwt, 'PUT')
                assert status == 200

            def bind():
                cid = one('select id from channels where enabled=1')
                api('group/create', dict(name=model, mode=1, items=[
                    dict(channel_id=cid, model_name=model, priority=4, weight=32)]))

            assert sync() == 'success'
            bind()
            assert relay('baseline') == (200, 1)

            # Account edit with auto-sync enabled, followed by four local relays.
            state['sent'].clear()
            before = one('select last_sync_at from site_accounts')
            api('site/account/update', dict(id=802, api_key='sk-replacement-test-key', auto_sync=True))
            for _ in range(80):
                if (one('select last_sync_at from site_accounts') != before and
                    one('select count(*) from channel_keys where enabled=1') == 1):
                    break
                time.sleep(.05)
            assert one('select last_sync_at from site_accounts') != before
            assert one('select sum(is_default) from site_tokens') == 1
            assert one('select count(*) from channel_keys where enabled=1') == 1
            for i in range(4):
                assert relay('key rotation') == (200, 1)
            assert sorted(state['sent']) == ['replacement']*4
            print('1. Only the new key was used:', state['sent'])

            api('site/account/update', dict(id=802, api_key='sk-third-key', auto_sync=False))
            assert one("select count(*) from channel_keys where enabled and channel_key='sk-third-key'")==1
            assert one("select count(*) from channel_keys")==1
            assert relay('rotation with sync off') == (200,1)
            assert sync()=='success'
            assert one('select count(*) from channel_keys')==1
            # Source distinction and persistence.
            api(root+'manual-models', dict(group_key='default', models=[
                dict(model_name='custom-extra', route_type='openai_chat')]))
            assert one("select count(*) from site_models where source='custom'") == 1
            assert sync() == 'success'
            assert one("select count(*) from site_models where model_name='custom-extra'") == 1
            assert one('select count(*) from group_items') == 1
            print('2. User-added model preserved.')
            api(root+'manual-models/delete',dict(group_key='default', model_name='custom-extra'))
            assert one('select count(*) from site_models') == 1

            # Real 403 at /v1/models, HTML at /models.
            state['auth'] = False
            assert sync() == 'failed'
            msg = one('select model_sync_message from site_user_groups')
            assert '403' in msg and '/v1/models' in msg
            state['auth'] = True
            assert sync() == 'success'
            print('3. The 403 was reported as', msg)

            # Manual toggle with automatic grouping disabled.
            old_id = one('select id from channels')
            put('model-disabled', disabled=True)
            assert one('select count(*) from group_items') == 0
            put('model-disabled', disabled=False)
            assert one('select id from channels where enabled=1') != old_id
            assert db.execute('select priority,weight from group_items').fetchall()==[(4,32)]
            assert relay('after enabling') == (200, 1)
            assert sync() == 'success'
            assert relay('after sync') == (200, 1)
            print('4. Re-enabling and syncing restored group membership.')

            state['mode']='other-only'
            assert sync()=='success'
            assert one('select count(*) from group_items')==0
            assert one('select count(*) from site_model_pauses')==1
            state['mode']='normal'
            assert sync()=='success'
            assert db.execute('select priority,weight from group_items').fetchall()==[(4,32)]
            assert one('select count(*) from site_model_pauses')==0
            assert relay('model returned to the catalog')==(200,1)
            # Manual endpoint changes should be independent of group metadata.
            assert one('select length(route_raw_payload) from site_models') > 0
            put('model-routes', route_type='anthropic')
            assert one('select length(route_raw_payload) from site_models') > 0
            assert sync() == 'success'
            assert one('select length(route_raw_payload) from site_models') > 0
            print('5. Manual endpoint change preserved upstream metadata across sync.')

            # Both invalid replies are tested separately after a good listing.
            for mode in ['business-error', 'empty-body']:
                put('model-routes', route_type='anthropic')
                put('model-disabled', disabled=True)
                assert sync() == 'success'
                assert one('select count(*) from site_models where manual_override and disabled') == 1
                state['mode'] = mode
                assert sync() == 'failed'
                assert one('select model_sync_status from site_user_groups') == 'failed'
                assert one('select count(*) from site_models where manual_override and disabled') == 1
                state['mode'] = 'normal'
                assert sync() == 'success'
                assert one('select count(*) from site_models where manual_override and disabled') == 1
                print('6.', mode, 'preserved settings on failure and recovery.')
            state['mode']='legitimate-empty'
            sync()
            assert one('select count(*) from site_models')==0
            state['mode']='normal'
            assert sync()=='success'
            assert one("select count(*) from site_models where manual_override and disabled and route_type='anthropic'")==1
            print('7. Settings survived a valid empty snapshot.')
            db.close()
        finally:
            if proc.poll()==None:
                proc.terminate()
                try: proc.wait(timeout=6)
                except subprocess.TimeoutExpired: proc.kill(); proc.wait()
            serv.shutdown()
PY
