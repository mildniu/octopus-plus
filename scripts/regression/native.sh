#!/usr/bin/env bash
# Octopus integration test with localhost-only networking.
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
model='gpt-6.2-sol'
state={'allowed':['default'],'calls':0,'auth':True,'endpoints':['openai'],'paths':[], 'reject':False}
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
            return self.reply(200,dict(success=True,data=[dict(model_name=model,enable_groups=state['allowed'],supported_endpoint_types=state['endpoints'])]))
        if self.path=='/v1/models':
            if not state['auth']:
                return self.reply(403,dict(error=dict(message='No permission to access group grok')))
            return self.reply(200,dict(object='list',data=[dict(id=model,object='model',created=0,owned_by='mock',supported_endpoint_types=state['endpoints'])]))
        self.reply(200,b'<!doctype html><title>New API</title>')
    def do_POST(self):
        body=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))) or b'{}')
        state['paths'].append(self.path)
        if self.path=='/v1/responses/compact':
            return self.reply(200,dict(id="cmp_1",object="response.compaction",created_at=2,output=[]))
        if self.path=='/v1/responses':
            extras=[i for i,it in enumerate(body.get('input',[])) if isinstance(it,dict) and it.get('type')=='function_call_output' and it.get('item_reference')]
            if extras:
                return self.reply(400,dict(error=dict(code='unknown_parameter',param='input[%d].item_reference'%extras[0],type='invalid_request_error',message='Unknown parameter')))
            if state['reject']: return self.reply(404,dict(error=dict(message='/v1/responses unsupported')))
            if body.get('tools') and body['tools'][0]['type']=='namespace':
                assert body['tools'][0]['name']=='coding'
            return self.reply(200,dict(id='resp_a',object='response',model=model,created_at=2,status='completed',output=[dict(type='message',role='assistant',content=[dict(type='output_text',text='OK')])],usage=dict(input_tokens=2,output_tokens=1,total_tokens=3)))
        if self.path not in ['/v1/chat/completions','/chat/completions'] or body.get('model')!=model:
            return self.reply(404,dict(error=dict(message='unexpected endpoint or model')))
        state['calls']+=1
        self.reply(200,dict(id='chatcmpl-test',model=model,created=int(time.time()),object='chat.completion',choices=[dict(index=0,finish_reason='stop',message=dict(role='assistant',content='OK'))],usage=dict(prompt_tokens=1,completion_tokens=1,total_tokens=2)))
def req(path,body=None,auth=None):
    attrs={'Content-Type':'application/json'}
    if auth: attrs['Authorization']='Bearer '+auth
    c=http.client.HTTPConnection('127.0.0.1',18080,timeout=12)
    try:
        c.request('GET' if body is None else 'POST',path,None if body is None else json.dumps(body),attrs)
        r=c.getresponse()
        data=r.read()
        return r.status,json.loads(data)
    finally: c.close()
jwt=''
def api(path,body=None):
    code,j=req('/api/v1/'+path,body,jwt)
    if code!=200 or 'data' not in j: raise RuntimeError((path,code,j.get('message'),j.get('code')))
    return j['data']
def test(phase):
    result=api('site/account/sync/802',{})
    info=api('site-channel/701/account/802')
    rows=db.execute("select m.model_name,m.group_key,json_extract(m.route_raw_payload,'$.enable_groups'),g.model_sync_status from site_models m join site_user_groups g on m.site_account_id=g.site_account_id and m.group_key=g.group_key where m.site_account_id=802").fetchall()
    n=info['model_count']
    ch=[r[0] for r in db.execute('select channel_id from site_channel_bindings where site_account_id=802')]
    print(phase,'saved=',rows,'listed=',n,'channel_ids=',ch,'group_items=',db.execute('select count(*) from group_items').fetchone()[0],flush=True)
    return rows,n,ch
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
            ids=test('setup')[2]
            api('group/create',dict(name=model,mode=1,items=[dict(channel_id=ids[0],model_name=model,priority=1,weight=1)]))
            native=dict(model=model,input='Hello',tools=[dict(type='namespace',name='coding',tools=[]),dict(type='web_search')],stream=False)
            plain=dict(model=model,input='Hello',stream=False)
            chat=dict(model=model,messages=[dict(role='user',content='Hello')],stream=False)
            toolresult=dict(model=model,messages=[dict(role='user',content='Hello'),dict(role='assistant',content=None,tool_calls=[{'type':'function','id':'call_x','function':{'name':'test','arguments':'{}'}}]),dict(role='tool',content='OK',tool_call_id='call_x')],stream=False)
            def run(label,path,payload):
                state['paths'].clear()
                code,j=req('/v1/'+path,payload,key)
                print(label,code,list(state['paths']),j.get('object',''),flush=True)
                expected={
                    'plain':(200,['/v1/chat/completions']),
                    'native':(200,['/v1/responses']),
                    'chat':(200,['/v1/chat/completions']),
                    'compact':(200,['/v1/responses/compact']),
                    'unsupported':(404,['/v1/responses']),
                    'chat-after-reject':(200,['/v1/chat/completions']),
                    'generated-reference':(200,['/v1/responses','/v1/responses']),
                }
                assert (code,state['paths'])==expected[label],label
                if label=='generated-reference':
                    assert j['choices'][0]['message']['content']=='OK'
                if label=='native':
                    assert j['output'][0]['content'][0]['text']=='OK'
            run('plain','responses',plain)
            run('native','responses',native)
            run('compact','responses/compact',plain)
            run('chat','chat/completions',chat)
            state['reject']=True
            run('unsupported','responses',native)
            time.sleep(.3)
            state['reject']=False
            run('chat-after-reject','chat/completions',chat)
            print('persistent route:',db.execute("select route_type,route_source from site_models").fetchall())
            assert db.execute('select route_type from site_models').fetchone()[0]=='openai_chat'
            state['endpoints']=['openai-response']
            test('alias')
            print('alias route:',db.execute("select route_type,route_source from site_models").fetchall())
            assert db.execute('select route_type from site_models').fetchone()[0]=='openai_response'
            state['endpoints']=['responses']
            test('native declaration')
            run('generated-reference','chat/completions',toolresult)
            db.close()
        finally:
            if proc.poll()==None:
                proc.terminate()
                try: proc.wait(timeout=6)
                except subprocess.TimeoutExpired: proc.kill(); proc.wait()
            serv.shutdown()
PY
