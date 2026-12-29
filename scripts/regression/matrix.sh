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
    def events(self,items):
        self.send_response(200)
        self.send_header("Content-Type","text/event-stream")
        self.end_headers()
        for it in items:
            event='event: '+it['type']+'\n' if isinstance(it,dict) and 'type' in it else ''
            data=json.dumps(it) if isinstance(it,dict) else it
            self.wfile.write((event+'data: '+data+'\n\n').encode())
    def emit_stream(self):
        if self.path.startswith('/v1/chat/'):
            def chunk(delta,stop):
                return dict(id='chatcmpl-x',object='chat.completion.chunk',model=model,created=2,choices=[dict(index=0,delta=delta,finish_reason=stop)])
            return self.events([chunk(dict(role='assistant',content='OK'),None),chunk({},'stop'),'[DONE]'])
        if self.path.startswith('/v1/messages'):
            return self.events([
              dict(type='message_start',message=dict(id='msg_1',type='message',role='assistant',model=model,content=[],usage=dict(input_tokens=1,output_tokens=0))),
              dict(type='content_block_start',index=0,content_block=dict(type='text',text='')),
              dict(type='content_block_delta',index=0,delta=dict(type='text_delta',text='OK')),
              dict(type='content_block_stop',index=0),
              dict(type='message_delta',delta=dict(stop_reason='end_turn'),usage=dict(output_tokens=1)),
              dict(type='message_stop')])
        if self.path.startswith('/v1/responses') and state.get('partial'):
            return self.events([dict(type='response.created',response=dict(id='resp_p',object='response',model=model,created_at=2,status='in_progress',output=[])),dict(type='response.output_text.delta',item_id='msg_1',output_index=0,content_index=0,delta='PARTIAL')])
        if self.path.startswith('/v1/responses'):
            item=dict(id='msg_1',type='message',role='assistant',status='completed',content=[dict(type='output_text',text='OK',annotations=[])])
            def resp(done):
                return dict(id='resp_1',object='response',model=model,created_at=2,status='completed' if done else 'in_progress',output=[item] if done else [],usage=dict(input_tokens=1,output_tokens=1,total_tokens=2))
            return self.events([dict(type='response.created',response=resp(False)),dict(type='response.output_item.added',output_index=0,item=dict(id='msg_1',type='message',role='assistant',content=[])),dict(type='response.output_text.delta',item_id='msg_1',output_index=0,content_index=0,delta='OK'),dict(type='response.output_item.done',output_index=0,item=item),dict(type='response.completed',response=resp(True))])
        if ':streamGenerateContent' in self.path:
            return self.events([dict(responseId='gen_1',modelVersion=model,candidates=[dict(content=dict(role='model',parts=[dict(text='OK')]),finishReason='STOP',index=0)],usageMetadata=dict(promptTokenCount=2,candidatesTokenCount=1,totalTokenCount=3))])
        return self.reply(400,dict(error='unexpected'))
    def do_POST(self):
        body=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))) or b'{}')
        state['paths'].append(self.path)
        if self.path in state['reject_paths']:
            code=state['status']
            return self.reply(code,dict(error=dict(code=state['err'],message=state['message'])))
        if body.get('stream') or ':streamGenerateContent' in self.path:
            return self.emit_stream()
        if body.get('model', model)!=model:
            return self.reply(400,dict(error=dict(message='model mismatch')))
        if self.path=='/v1/messages':
            assert 'messages' in body
            return self.reply(200,dict(id='msg_1',model=model,type='message',role='assistant',content=[dict(type='text',text='OK')],stop_reason='end_turn',usage=dict(input_tokens=2,output_tokens=1)))
        if self.path.endswith(':generateContent'):
            assert body.get('contents')
            return self.reply(200,dict(responseId='gen_1',modelVersion=model,candidates=[dict(content=dict(role='model',parts=[dict(text='OK')]),finishReason='STOP',index=0)],usageMetadata=dict(promptTokenCount=2,candidatesTokenCount=1,totalTokenCount=3)))
        if self.path=='/v1/responses':
            assert body.get('input')
            return self.reply(200,dict(id='resp_a',object='response',model=model,created_at=2,status='completed',output=[dict(type='message',role='assistant',content=[dict(type='output_text',text='OK')])],usage=dict(input_tokens=2,output_tokens=1,total_tokens=3)))
        assert self.path=='/v1/chat/completions' and body.get('messages')
        self.reply(200,dict(id='chatcmpl-test',model=model,created=int(time.time()),object='chat.completion',choices=[dict(index=0,finish_reason='stop',message=dict(role='assistant',content='OK'))],usage=dict(prompt_tokens=1,completion_tokens=1,total_tokens=2)))
def req(path,body=None,auth=None):
    attrs={'Content-Type':'application/json'}
    if auth: attrs['Authorization']='Bearer '+auth
    c=http.client.HTTPConnection('127.0.0.1',18080,timeout=12)
    try:
        c.request('GET' if body is None else 'POST',path,None if body is None else json.dumps(body),attrs)
        r=c.getresponse()
        data=r.read()
        return r.status,(data.decode() if 'text/event-stream' in r.getheader('Content-Type','') else json.loads(data))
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
            endpoints={'openai':'/v1/chat/completions','responses':'/v1/responses','anthropic':'/v1/messages','gemini':'/v1/models/'+model+':generateContent','volcengine':'/v1/responses'}
            bodies={'chat/completions':dict(model=model,messages=[dict(role='user',content='hello')],stream=False),'responses':dict(model=model,input='hello',stream=False),'messages':dict(model=model,messages=[dict(role='user',content='hello')],max_tokens=32,stream=False)}
            def select(endpoint):
                state.update(endpoints=[endpoint],reject_paths=[],status=400,err='unsupported_endpoint',message='unsupported endpoint')
                res=api('site/account/sync/802',{})
                assert res['status']=='success',res['status']
                assert db.execute("select count(*) from group_items").fetchone()[0]==1
            def check(inc,paths,status=200):
                state['paths'].clear()
                code,j=req('/v1/'+inc,bodies[inc],key)
                print(inc,'->',state['paths'],code,flush=True)
                assert code==status and paths==state['paths'], (code,paths,j)
                if code==200:
                    if inc=='messages': assert j['content'][0]['text']=='OK',j
                    if inc=='chat/completions': assert j['choices'][0]['message']['content']=='OK',j
                    if inc=='responses': assert any(c.get('text')=='OK' for item in j['output'] for c in item.get('content',[])),j
            for ep,path in endpoints.items():
                print('upstream:',ep)
                select(ep)
                for inc in bodies: check(inc,[path])
            def streamcheck(inc,paths):
                state['paths'].clear()
                code,j=req('/v1/'+inc,dict(bodies[inc],stream=True),key)
                terminal={'responses':'response.completed','chat/completions':'[DONE]','messages':'message_stop'}[inc]
                print('SSE',inc, state['paths'],code,flush=True)
                assert code==200 and paths==state['paths'] and 'OK' in j and terminal in j and (terminal!='[DONE]' or j.count(terminal)==1),(inc,str(j)[:350],str(j)[-130:])
            for ep,path in endpoints.items():
                select(ep)
                for inc in bodies: streamcheck(inc,[path.replace(':generateContent',':streamGenerateContent')+('?alt=sse' if ep=='gemini' else '')])
            print('fallback')
            for ep,inc,next_ep in [('responses','chat/completions','openai'),('openai','responses','responses'),('anthropic','chat/completions','openai'),('gemini','messages','anthropic'),('volcengine','chat/completions','openai'),('openai','messages','anthropic')]:
                select(ep)
                state['reject_paths']=[endpoints[ep]]
                check(inc,[endpoints[ep],endpoints[next_ep]])
                state['reject_paths']=[]
                check(inc,[endpoints[ep]])
            print('explicit rejection')
            select('openai')
            state['reject_paths']=[endpoints['openai']]
            state['message']='Use /v1/responses instead'
            check('chat/completions',[endpoints['openai'],endpoints['responses']])
            select('responses')
            state['reject_paths']=[endpoints['responses']]
            state['message']='Use /v1/chat/completions instead'
            check('responses',[endpoints['responses'],endpoints['openai']])
            print('stream retries')
            for ep,inc,next_ep in [('openai','responses','responses'),('responses','chat/completions','openai')]:
                select(ep)
                state['reject_paths']=[endpoints[ep]]
                streamcheck(inc,[endpoints[ep],endpoints[next_ep]])
            select('responses')
            state['partial']=True
            state['paths'].clear()
            code,j=req('/v1/chat/completions',dict(bodies['chat/completions'],stream=True),key)
            assert code==200 and 'PARTIAL' in j and '[DONE]' not in j and state['paths']==['/v1/responses'], (code,j,state['paths'])
            print('partial stream: no retry or synthetic completion')
            state['partial']=False
            select('openai')
            state.update(reject_paths=[endpoints['openai'],endpoints['responses']],status=400)
            check('responses',[endpoints['openai'],endpoints['responses']],400)
            print('double rejection: one retry')
            for status in [401,403,500,429]:
                select('openai')
                state.update(reject_paths=[endpoints['openai']],status=status)
                check('responses',[endpoints['openai']],status)
            print('all conversions passed')
            db.close()
        finally:
            if proc.poll()==None:
                proc.terminate()
                try: proc.wait(timeout=6)
                except subprocess.TimeoutExpired: proc.kill(); proc.wait()
            serv.shutdown()
PY
