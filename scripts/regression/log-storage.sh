#!/usr/bin/env bash
# Exercise the shipped binary, CLI and authenticated log API on synthetic data.
set -eu
umask 077
binary="$(realpath "${1:?expected an Octopus binary}")"
test -x "$binary"
unshare -Urn bash -eu -c 'ip link set lo up; exec python3 -I - "$1"' _ "$binary" <<'PY'
import base64, contextlib, gzip, http.client, io, json, socket, sqlite3
import subprocess, sys, tempfile, time, urllib.parse, zipfile
from pathlib import Path

assert [name for _, name in socket.if_nameindex()] == ['lo']
app = sys.argv[1]
def request(path, token='', payload=None):
    c = http.client.HTTPConnection('127.0.0.1', 18080, timeout=15)
    try:
        headers = {'Content-Type': 'application/json'}
        if token:
            headers['Authorization'] = 'Bearer ' + token
        c.request('GET' if payload is None else 'POST', '/api/v1/' + path,
                  None if payload is None else json.dumps(payload), headers)
        result = c.getresponse()
        raw = result.read()
        assert result.status == 200, (path, result.status)
        if result.getheader('Content-Type', '').startswith('application/zip'):
            return raw
        return json.loads(raw)['data']
    finally:
        c.close()

@contextlib.contextmanager
def server(root):
    proc = subprocess.Popen([app, 'start'], cwd=root, env={'HOME': str(root), 'PATH': '/usr/bin:/bin'},
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        for _ in range(150):
            assert proc.poll() is None
            try:
                token = request('user/login', payload={'username':'admin','password':'admin','expire':60})['token']
                break
            except ConnectionRefusedError:
                time.sleep(.08)
        else:
            raise RuntimeError('startup timeout')
        yield token
    finally:
        proc.terminate()
        proc.wait(10)

def run(mode):
    subprocess.run([app, 'log-storage', mode, str(db)], check=True, timeout=30, cwd=root)

with tempfile.TemporaryDirectory(prefix='log-storage-') as directory:
    root = Path(directory)
    (root/'data').mkdir()
    db = root/'data'/'test.db'
    (root/'data'/'config.json').write_text(json.dumps({
        'server': {'port':18080,'host':'127.0.0.1'},
        'database': {'type':'sqlite','path':str(db)}}))
    with server(root) as token:
        request('setting/set', token, {'key':'relay_log_keep_period','value':'0'})
    part = json.dumps({'text': '示例' * 1500 + 'needle'}, ensure_ascii=False, separators=(',',':'))
    body = '[' + ','.join([part] * 4) + ']'
    packed = 'octopus:gzip:v1:' + base64.b64encode(gzip.compress(body.encode())).decode()
    with contextlib.closing(sqlite3.connect(db)) as cx:
        cx.executemany('insert into relay_logs(id,time,request_content,response_content,success) values(?,?,?,?,1)',
                       [(i, int(time.time()), text, 'output') for i,text in enumerate([body,packed],1)])
        cx.commit()
    run('migrate')
    run('migrate')
    run('verify')
    with server(root) as token:
        logs = request('log/list', token)
        assert logs['total']==2 and all(not x['request_content'] for x in logs['logs'])
        keyword = urllib.parse.urlencode({'keyword_scope':'content','keyword':'needle"},{"text'})
        assert request('log/list?'+keyword, token)['total']==2
        assert request('log/1', token)['request_content']==body
        assert request('log/2', token)['response_content']=='output'
        data = request('setting/export?format=zip&include_logs=true&include_stats=false', token)
        with zipfile.ZipFile(io.BytesIO(data)) as z:
            records = [json.loads(s) for s in z.read('relay_logs.ndjson').splitlines()]
            assert len(records)==2 and all(r['request_content']==body for r in records)
    run('restore')
    with contextlib.closing(sqlite3.connect(db)) as cx:
        assert cx.execute('select count(*) from relay_log_blocks').fetchone()[0]==0
        for text, in cx.execute('select request_content from relay_logs'):
            assert gzip.decompress(base64.b64decode(text.split(':')[-1])).decode()==body
    print('Legacy migration, restart, list, cross-block search, detail, ZIP and downgrade passed')
PY
