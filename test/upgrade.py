#!/usr/bin/env python3
"""Exercise a legacy paired read-only connector upgrade with an isolated fixture."""
from pathlib import Path
from contextlib import ExitStack
from tempfile import TemporaryDirectory
import sys, time, os, subprocess, json, base64, secrets, socket, http.client, hmac, hashlib
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.serialization import Encoding,PublicFormat
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
sys.path.insert(0, str(Path(__file__).resolve().parent/'android'))
from run import child,HERE

def verify(old,new,stack,base,previous=None):
    assert old.exists() and new.exists()
    env={'PATH':os.environ['PATH'],'LANG':'C.UTF-8','HOME':str(base),'XDG_CONFIG_HOME':str(base/'settings'),'NO_PROXY':'127.0.0.1,localhost','HTTP_PROXY':'http://127.0.0.1:1','HTTPS_PROXY':'http://127.0.0.1:1'}
    fixture=[sys.executable,HERE.parent/'fixture.py',base/'fixture']
    if previous:fixture.append('--multi-root')
    _,fx=child(stack,fixture,env,base)
    info=json.loads(fx())
    env['CODEX_HOME']=info['home']
    project=Path(info['project'])
    cfg=Path(info['home'])/'config.toml'
    original=cfg.read_text()
    with socket.socket() as bound:
        bound.bind(('127.0.0.1',0))
        port=bound.getsockname()[1]
    address='127.0.0.1:'+str(port)
    origin='http://'+address
    _,relay=child(stack,[new/'relay','-listen',address,'-site',origin,'-store',base/'devices.json'],env,base,stderr=subprocess.STDOUT)
    assert '服务启动' in relay()
    token='sx2_'+secrets.token_hex(32)
    def post(endpoint,data):
        c=http.client.HTTPConnection(address,timeout=38)
        try:
            c.request('POST','/mobile/api/'+endpoint,json.dumps(data),{'Content-Type':'application/json','Origin':origin,'Authorization':'Bearer '+token})
            r=c.getresponse()
            assert r.status==200,(endpoint,r.status)
            return json.loads(r.read())
        finally:c.close()
    def pc(dist,*options):
        return child(stack,[dist/'downloads/companion-linux-amd64',*options],env,base)
    def ready(line):
        for _ in range(15):
            text=line(18)
            assert not any(word in text for word in ['项目路径（','配对码 ','请输入自己手机'])
            if text.startswith('已连接。'): return
        raise AssertionError('not connected')
    prev,lines=pc(old,'-server',origin)
    for i in range(15):
        text=lines(10)
        if text.startswith(origin+'#code='):break
    else:raise RuntimeError('old version failed to issue an invitation')
    private=ec.generate_private_key(ec.SECP256R1())
    pub=base64.b64encode(private.public_key().public_bytes(Encoding.X962,PublicFormat.UncompressedPoint)).decode()
    claim=post('claim',{'code':text.split('=')[-1],'public':pub})
    did=claim['id']
    peer=ec.EllipticCurvePublicKey.from_encoded_point(ec.SECP256R1(),base64.b64decode(claim['public']))
    shared=private.exchange(ec.ECDH(),peer)
    salt=f"mobile-v1|{claim['owner']}|{did}".encode()
    extract=hmac.digest(salt,shared,'sha256')
    derive=lambda tag:hmac.digest(extract,tag.encode()+b'\x01','sha256')
    check=int.from_bytes(derive('check')[:4],'big')%1000000
    prev.stdin.write(f"{check:06d}\n")
    prev.stdin.flush()
    for i in range(15):
        if lines(12).startswith('已连接。'):break
    else:raise RuntimeError('old version not ready')
    def call(op,**kwargs):
        device,=post('devices',{})
        assert device['id']==did and device['online']
        sid=device['session']
        rid=secrets.token_hex(16)
        at=int(time.time())
        def aad(kind):return f"v1|{kind}|{did}|{sid}|{rid}|{at}".encode()
        nonce=secrets.token_bytes(12)
        payload={'op':op,**kwargs}
        if op not in ['list','projects','create','upload','cancelUpload']:payload.setdefault('thread',info['thread'])
        data=nonce+AESGCM(derive('up')).encrypt(nonce,json.dumps(payload).encode(),aad('request'))
        r=post('call',dict(type='request',id=did,rid=rid,at=at,session=sid,box=base64.b64encode(data).decode()))
        assert r['id']==did and r['rid']==rid and r['at']==at and r['session']==sid
        data=base64.b64decode(r['box'])
        return json.loads(AESGCM(derive('down')).decrypt(data[:12],data[12:],aad('response')))
    assert not call('read')['canSend']
    prev.terminate()
    prev.wait(7)
    print('PASS 1.2.0 read-only pairing',flush=True)
    app,lines=pc(previous or new)
    for _ in range(8):
        label=lines(15)
        if '只允许已配对的手机浏览' in label:break
        assert '已连接。' not in label
    else:raise AssertionError('missing local upgrade decision')
    assert '处理审批' in lines(10)
    assert not post('devices',{})[0]['online']
    app.stdin.write('1\n')
    app.stdin.flush()
    ready(lines)
    print('PASS explicit local opt-in before enabling existing pairing',flush=True)
    if previous:
        assert call('read')['canSend']
        error=call('send',text='continue').get('error','')
        assert '无法确认项目目录或工作区权限' in error,error
        print('PASS reproduced 1.2.1 rejection on send after successful read of multi-root thread',flush=True)
    app.terminate()
    app.wait(7)
    app,lines=pc(new)
    ready(lines)
    assert call('list')['threads'][0]['id']==info['thread']
    result=call('read')
    assert result['canSend'],result.get('error','missing permission')
    print('PASS old pairing retained, open without arguments from another directory, trusted conversation writable',flush=True)
    for text,expected in [('continue',info['reply']),('write-proof','已处理手机发起的文件任务')]:
        result=call('send',text=text)
        assert not result.get('error'),result.get('error')
        for _ in range(46):
            time.sleep(.3)
            view=call('read')
            if view.get('canSend') and any(expected in x.get('text','') for x in view.get('messages',[])):break
        else:raise AssertionError('missing response')
        print('PASS original conversation',text,flush=True)
    assert (project/'mobile-proof.txt').read_text().strip()=='phone-to-computer'
    if previous:
        assert not (project.parent/'other-project'/'mobile-proof.txt').exists()
    choice,=call('projects')['projects']
    assert choice['path']==str(project)
    assert call('create',project=str(project),text='rejected')['error']
    assert call('create',project='0'*64,text='rejected')['error']
    assert call('create',text=' ')['error']
    cfg.write_text(original.replace('trust_level = "trusted"','trust_level = "untrusted"'))
    assert not call('read')['canSend']
    assert call('send',text='must not run').get('error')
    assert not call('projects').get('projects')
    assert call('create',project=choice['id'],text='must not run')['error']
    direct=call('create',text='no-folder chat')['thread']
    assert direct['project']=='直接聊天'
    def wait_reply(thread,answer):
        for _ in range(60):
            time.sleep(.2)
            v=call('read',thread=thread)
            if v.get('canSend') and any(answer in m['text'] for m in v.get('messages',[])):return v
        raise AssertionError('expected new conversation response missing')
    page=wait_reply(direct['id'],'电脑端已就绪')
    assert sum(m['text']=='no-folder chat' for m in page['messages'])==1
    app.terminate()
    app.wait(7)
    app,lines=pc(new)
    ready(lines)
    assert call('read',thread=direct['id'])['canSend']
    assert not call('send',thread=direct['id'],text='continue').get('error')
    wait_reply(direct['id'],info['reply'])
    print('PASS direct chat without a trusted folder, no duplicate, restart and resume with context',flush=True)
    cfg.write_text(original)
    assert call('read')['canSend']
    new_project=call('create',project=choice['id'],text='write-proof')['thread']
    assert new_project['project']==str(project) and new_project['id']!=info['thread']
    wait_reply(new_project['id'],'已处理手机发起的文件任务')
    threads=call('list')['threads']
    assert len(threads)==3 and sum(t['project']==str(project) for t in threads)==2
    assert any(t['id']==direct['id'] and t['project']=='直接聊天' for t in threads)
    print('PASS project selection, new task, folder grouping metadata and stale project rejection',flush=True)
    def upload(name,content):
        uid=secrets.token_hex(16)
        for start in range(0,len(content),30720):
            chunk=content[start:start+30720]
            receipt=call('upload',upload=uid,name=name,offset=start,size=len(content),
                        sha256=hashlib.sha256(content).hexdigest(),data=base64.b64encode(chunk).decode())
            assert receipt.get('received')==start+len(chunk),receipt.get('error')
        return uid
    uid=upload('note.txt',b'suixing-file-fixture'+b'x'*64000)
    newchat=call('create',text='attachment-test',attachment=uid)['thread']
    page=wait_reply(newchat['id'],'收到附件内容')
    assert any('note.txt' in m['text'] for m in page['messages'])
    assert not any('suixing-file-fixture' in m['text'] for m in page['messages'])
    assert call('send',thread=newchat['id'],attachment=uid)['error']
    image=base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=')
    uid=upload('图片.png',image)
    assert not call('send',thread=newchat['id'],text='image-test',attachment=uid).get('error')
    wait_reply(newchat['id'],'收到手机图片')
    uid=upload('文件.pdf',b'%PDF-1.7\n\x00suixing-file-fixture')
    assert not call('send',thread=new_project['id'],attachment=uid).get('error')
    wait_reply(new_project['id'],'电脑端已就绪')
    cache=base/'.cache'/'suixing'
    files=list(cache.glob('attachments-*/*.pdf'))
    assert len(files)==1 and files[0].read_bytes()==b'%PDF-1.7\n\x00suixing-file-fixture'
    print('PASS encrypted uploads on new chat and follow-up, verified image input and binary project copy',flush=True)
    print('PASS file contents and live revocation/restoration of Codex trust',flush=True)
    app.terminate()
    app.wait(7)
    for opts,allowed in [(['-read-only'],False),([],False),(['-follow-codex'],True)]:
        app,lines=pc(new,*opts)
        ready(lines)
        assert call('read')['canSend']==allowed
        if not allowed:
            assert call('create',text='must not run')['error']
            assert call('projects')['error']
            assert not call('read',thread=direct['id'])['canSend']
            app.terminate()
            app.wait(7)
    post('forget',{'id':did})
    app.wait(9)
    assert post('devices',{})==[]
    print('PASS persistent explicit read-only, re-enable and revoke',flush=True)
    fresh,lines=pc(new)
    for _ in range(12):
        text=lines(8)
        if text.startswith('已连接。'):raise AssertionError('unexpected reconnect')
        if '配对已失效' in text:break
    assert fresh.wait(8)!=0
    print('PASS revoked pairing no longer connects',flush=True)
if __name__=='__main__':
    with TemporaryDirectory(prefix="suixing-upgrade-") as tmp,ExitStack() as stack:
        previous=Path(sys.argv[3]).resolve() if len(sys.argv)>3 else None
        verify(Path(sys.argv[1]).resolve(),Path(sys.argv[2]).resolve(),stack,Path(tmp),previous)
