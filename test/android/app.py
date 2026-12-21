#!/usr/bin/env python3
"""Drive the signed Android APK through a direct connection with a local test project.

Run on a disposable Android emulator only. Takes a distribution directory, the
emulator serial and an optional directory for screenshots of fixture data.
"""
from contextlib import ExitStack
from pathlib import Path
import base64
import json
import os
import re
import socket
import subprocess
import sys
from tempfile import TemporaryDirectory
import time
import xml.etree.ElementTree as ET

from run import HERE, child

PACKAGE = 'com.codex666ai.suixing'


class Device:
    def __init__(self, serial, screens):
        if not re.fullmatch(r'emulator-[0-9]+', serial):
            raise ValueError('Use a dedicated test emulator')
        self.adb = [str(Path(os.environ['ANDROID_SDK_ROOT']) / 'platform-tools/adb'), '-s', serial]
        self.screens = screens
        if self.shell('getprop', 'ro.kernel.qemu') != '1':
            raise ValueError('This test requires an emulator')

    def invoke(self, *args):
        proc = subprocess.run(self.adb + list(args), capture_output=True, timeout=160)
        if proc.returncode:
            raise RuntimeError('failed emulator command ' + args[0])
        return proc.stdout

    def shell(self, *args):
        return self.invoke('shell', *args).decode(errors='replace').strip()

    def photo(self, name):
        if self.screens:
            self.screens.mkdir(parents=True, exist_ok=True)
            data = self.invoke('exec-out', 'screencap', '-p')
            if not data.startswith(b'\x89PNG'):
                raise RuntimeError('Emulator screenshot missing')
            (self.screens / (name + '.png')).write_bytes(data)

    def nodes(self):
        raw = self.invoke('exec-out','uiautomator','dump','/dev/tty').decode(errors='ignore')
        if '</hierarchy>' not in raw:
            return []
        root = ET.fromstring(raw[raw.index('<?xml'):raw.index('</hierarchy>') + 12])
        result = []
        for element in root.iter('node'):
            x, y, xx, yy = map(int, re.findall(r'-?\d+', element.get('bounds')))
            title = element.get('text') or element.get('content-desc') or ''
            result.append((title, (x+xx)//2, (y+yy)//2, element.get('class')))
        # On slow, non-accelerated AVDs Android sometimes pauses System UI.
        if any("System UI isn't responding" in n[0] for n in result):
            for title, x, y, _ in result:
                if title == 'Wait':
                    self.shell('input','tap',str(x),str(y))
                    return []
        return result

    def wait(self, label, *, tap=False):
        for _ in range(5):
            for title, x, y, cls in self.nodes():
                if ((label == '@code' and re.fullmatch(r'[0-9]{6}', title))
                        or (label == '@input' and cls.endswith('EditText'))
                        or label in title):
                    if tap:
                        self.shell('input','tap',str(x),str(y))
                        time.sleep(1)
                    return title
            time.sleep(1)
        raise RuntimeError('Missing UI element: ' + label)

    def submit(self, message, reply):
        self.wait('@input',tap=True)
        self.shell('input','text',message)
        self.wait('发送',tap=True)
        self.wait(reply)


def run(dist, device, folder, stack):
    apk = dist / 'downloads/Suixing.apk'
    if b'Success' not in device.invoke('install','-r',str(apk)):
        raise RuntimeError('Installation failed')
    print('PASS installed signed APK')
    device.shell('am','force-stop',PACKAGE)
    env = {'PATH':os.environ['PATH'], 'LANG':'C.UTF-8', 'HOME':str(folder),
           'NO_PROXY':'127.0.0.1,localhost','HTTP_PROXY':'http://127.0.0.1:1',
           'HTTPS_PROXY':'http://127.0.0.1:1'}
    _, fx = child(stack,[sys.executable,HERE.parent/'fixture.py',folder/'fixture'],env,folder)
    info = json.loads(fx())
    with socket.socket() as reserve:
        reserve.bind(('127.0.0.1',0))
        port = str(reserve.getsockname()[1])
    tcp = 'tcp:' + port
    device.invoke('reverse','--no-rebind',tcp,tcp)
    stack.callback(device.invoke,'reverse','--remove',tcp)
    pc, line = child(stack,[dist/'downloads/companion-linux-amd64','-direct','127.0.0.1:'+port,
                             '-state', folder/'pc.state', '-name','Linux 验收工作机', '-project',info['project']],
                     dict(env,CODEX_HOME=info['home']),info['project'])
    while True:
        conn = line()
        if conn.startswith('https://127.0.0.1:'):
            break
    payload = base64.urlsafe_b64encode(conn.encode()).decode().rstrip('=')
    result = device.shell('am','start','-W','-a','android.intent.action.VIEW','-c',
                          'android.intent.category.BROWSABLE','-d','suixing://pair/'+payload, PACKAGE)
    if 'Status: ok' not in result:
        raise RuntimeError('Android did not resolve the pairing scheme')
    device.wait('请核对电脑地址')
    print('PASS system link prefilled the address without submitting')
    device.wait('配对电脑',tap=True)
    number = device.wait('@code')
    if (folder/'pc.state').exists():
        raise RuntimeError('Unexpected binding before confirmation')
    pc.stdin.write(number + '\n')
    pc.stdin.flush()
    device.wait('检查移动端')
    device.photo('direct-list')
    print('PASS paired with the direct connector and listed an isolated CLI conversation')
    device.wait('检查移动端',tap=True)
    device.wait('电脑端已就绪')
    device.submit('continue',info['reply'])
    device.photo('direct-chat')
    print('PASS original conversation continued with context')
    device.submit('write-proof','已处理手机发起的文件任务')
    proof = Path(info['project'])/'mobile-proof.txt'
    if proof.read_text().strip() != 'phone-to-computer':
        raise AssertionError('Unexpected content')
    device.photo('direct-file')
    print('PASS actual project file written through signed APK and CLI')
    device.shell('am','force-stop',PACKAGE)
    device.shell('am','start','-W','-n',PACKAGE+'/.MainActivity')
    device.wait('检查移动端')
    device.wait('电脑与服务',tap=True)
    device.wait('已连接的电脑')
    device.photo('direct-device')
    device.wait('解绑',tap=True)
    device.wait('解绑',tap=False)
    for title,x,y,cls in device.nodes():
        if title == '解绑' and cls.endswith('Button'):
            device.shell('input','tap',str(x),str(y))
            break
    pc.wait(25)
    if json.loads((folder/'pc.state.devices.json').read_text()) != {}:
        raise AssertionError('Device remained bound')
    device.wait('离线体验')
    device.shell('am','force-stop',PACKAGE)
    device.shell('am','start','-W','-n',PACKAGE+'/.MainActivity')
    device.wait('离线体验')
    device.photo('direct-unpaired')
    print('PASS app restart, restored pairing, revocation and return to home after restart')


if __name__=='__main__':
    screens = Path(sys.argv[3]).resolve() if len(sys.argv)>3 else None
    phone = Device(sys.argv[2],screens)
    with TemporaryDirectory(prefix='suixing-ui-') as tmp, ExitStack() as stack:
        run(Path(sys.argv[1]).resolve(), phone, Path(tmp), stack)
