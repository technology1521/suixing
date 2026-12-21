from pathlib import Path
import sys, tempfile, os, json, subprocess, threading, http.server

import fixture
from contextlib import ExitStack
class Fake(fixture.Responses):
    def do_POST(self):
        raw=self.rfile.read(int(self.headers['Content-Length']))
        req=json.loads(raw)
        messages=req['input']
        tools=[t for t in req.get('tools',[]) if t.get('name')=='exec_command']
        if not tools or not any('当前为随行 Windows 桌面会话' in str(m) for m in messages):
            return self.send_error(400)
        if any(m.get('call_id')=='call_desktop_test' and m.get('type','').endswith('output') for m in messages):
            import io
            self.rfile=io.BytesIO(raw)
            return super().do_POST()
        response={'id':'resp_test','status':'in_progress'}
        self.send_response(200)
        self.send_header('Content-Type','text/event-stream')
        self.end_headers()
        def emit(event,**kw):
            b=json.dumps({'type':event,**kw})
            self.wfile.write(f"event: {event}\ndata: {b}\n\n".encode())
            self.wfile.flush()
        emit('response.created',response=response)
        item={'id':'cmd_test','type':'function_call','name':'exec_command','call_id':'call_desktop_test','status':'completed','arguments':json.dumps({'cmd':"printf '%s' desktop-test-only > local-approval-proof.txt",'login':False,'sandbox_permissions':'require_escalated','justification':'Allow a temporary test file inside this test directory?'})}
        emit('response.output_item.added',output_index=0,item=item)
        emit('response.output_item.done',output_index=0,item=item)
        response.update(status='completed',output=[item])
        emit('response.completed',response=response)
with tempfile.TemporaryDirectory() as d,ExitStack() as stack:
    base=Path(d)
    model=stack.enter_context(http.server.ThreadingHTTPServer(('127.0.0.1',0),Fake))
    threading.Thread(target=model.serve_forever,daemon=True).start()
    stack.callback(model.shutdown)
    project,profile=fixture.configure(base,model.server_port)
    env={'PATH':os.environ['PATH'],'LANG':'C.UTF-8','HOME':d,'CODEX_HOME':str(profile),'NO_PROXY':'127.0.0.1,localhost','HTTP_PROXY':'http://127.0.0.1:1','HTTPS_PROXY':'http://127.0.0.1:1'}
    env.update(XDG_CACHE_HOME=str(base/'cache'),SUIXING_ISOLATED_DESKTOP_TEST='yes')
    subprocess.run([Path(sys.argv[1]).resolve(strict=True),'-test.run','^TestDesktopOnLocalServer$','-test.v'],env=env,cwd=base,timeout=40,check=True)
