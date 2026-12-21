#!/usr/bin/env python3
"""JDK 17 integration test using the Android sources, Go binaries and isolated CLI.

Set JAVA_HOME and ANDROID_SDK_ROOT (including cmdline-tools) and run
python3 test/android/run.py dist. Requires OpenSSL, Python 3 and codex on PATH.
No emulator, credentials, public network or downloaded dependencies are needed.
"""

from contextlib import ExitStack
import hashlib
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
from queue import Queue, Empty
import re
import socket
import ssl
import subprocess
import sys
from tempfile import TemporaryDirectory
from threading import Thread

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
SOURCES = ROOT / "native/android/src/com/codex666ai/suixing"
LOOPBACK = "127.0.0.1"


class Quiet(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, payload):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)


class Forward(Quiet):
    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        expected = f"https://{LOOPBACK}:{self.server.server_port}"
        header = self.headers.get("Authorization", "")
        if not re.fullmatch("/mobile/api/(devices|claim|call|forget)", self.path) or not 0 < length < 70000 or \
                self.headers.get("Origin") != expected or not re.fullmatch(r"Bearer sx2_[0-9a-f]{64}", header):
            self.server.bad_frame = True
            self.reply(400, b"{}")
            return
        self.server.identities.add(hashlib.sha256(header.encode()).digest())
        body = self.rfile.read(length)
        if self.path != "/mobile/api/claim" and b'"code"' in body:
            self.server.bad_frame = True
        headers = {name: self.headers[name] for name in ("Authorization", "Origin", "Content-Type")
                   if name in self.headers}
        conn = HTTPConnection(LOOPBACK, self.server.port, timeout=50)
        try:
            conn.request("POST", self.path, body, headers)
            response = conn.getresponse()
            payload = response.read()
            self.server.events.append((self.path.removeprefix("/mobile/api/"), response.status))
            if self.path == "/mobile/api/call":
                # The HTTPS terminator sees only routing metadata and ciphertext.
                for data in (body, payload):
                    if b'"box"' not in data or self.server.thread_id in data:
                        self.server.bad_frame = True
            self.reply(response.status, payload)
        finally:
            conn.close()


def server(stack, handler, tls=None):
    srv = stack.enter_context(ThreadingHTTPServer((LOOPBACK, 0), handler))
    if tls:
        srv.socket = tls.wrap_socket(srv.socket, server_side=True)
    thread = Thread(target=srv.serve_forever, daemon=True)
    thread.start()
    stack.callback(srv.shutdown)
    return srv


def child(stack, command, env, cwd, stderr=subprocess.DEVNULL):
    proc = subprocess.Popen(command, cwd=cwd, env=env, text=True, encoding="utf-8",
                            stdout=subprocess.PIPE, stdin=subprocess.PIPE, stderr=stderr)

    def stop():
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(6)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
        proc.stdin.close()
        proc.stdout.close()

    stack.callback(stop)
    queue = Queue()

    def read():
        for line in proc.stdout:
            queue.put(line.strip())
        queue.put(None)

    Thread(target=read, daemon=True).start()

    def line(timeout=60):
        try:
            value = queue.get(timeout=timeout)
        except Empty:
            raise RuntimeError(f"Timeout waiting for {Path(command[0]).name}") from None
        if value is None:
            raise RuntimeError(f"{Path(command[0]).name} exited before completion")
        return value

    return proc, line


def run(dist, base, stack):
    java = Path(os.environ["JAVA_HOME"]) / "bin"
    sdk = Path(os.environ["ANDROID_SDK_ROOT"])
    jars = sorted((sdk / "cmdline-tools").rglob("gson-*.jar"))
    if not jars:
        raise SystemExit("Android SDK cmdline-tools with its Gson JAR is required")
    jar = jars[-1].resolve()
    classes = base / "classes"
    classes.mkdir()
    prod = ["MobileClient.java", "Wire.java", "WireHttp.java", "PairLink.java", "DemoData.java"]
    subprocess.run([java / "javac", "-encoding", "UTF-8", "--release", "8",
                    "-d", classes, "-cp", jar, HERE / "NativeTest.java",
                    *sorted((HERE / "stubs").glob("*.java")), *(SOURCES / f for f in prod)],
                   check=True, cwd=base)
    print("PASS compiled production MobileClient, Wire, WireHttp, PairLink and DemoData", flush=True)
    pin, info, proxy, origin, pc, code, env = start_fixture(dist, base, stack)
    run_jvm(base, stack, java, jar, classes, pin, info, proxy, origin, pc, code, env)


def start_fixture(dist, base, stack, prepare=None):
    cert, key = base / "local.crt", base / "local.key"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-keyout", key, "-out", cert, "-subj", "/CN=localhost",
                    "-addext", "subjectAltName=DNS:localhost"], cwd=base,
                   stderr=subprocess.DEVNULL, check=True)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(cert, key)
    pin = hashlib.sha256(ssl.PEM_cert_to_DER_cert(cert.read_text())).hexdigest()
    if prepare is not None:
        prepare()

    # Start the CLI only in the test's home. fixture.py also strips inherited CLI
    # configuration and configures a local fake Responses endpoint for the model.
    env = {"PATH": os.environ["PATH"], "LANG": "C.UTF-8",
           "HOME": str(base), "NO_PROXY": "127.0.0.1,localhost",
           "HTTP_PROXY": "http://127.0.0.1:1", "HTTPS_PROXY": "http://127.0.0.1:1"}
    _, fx = child(stack, [sys.executable, HERE.parent / "fixture.py", base / "fixture"], env, base)
    info = json.loads(fx())
    proxy = server(stack, Forward, tls)
    proxy.events, proxy.bad_frame, proxy.identities = [], False, set()
    proxy.thread_id = info["thread"].encode()
    origin = f"https://{LOOPBACK}:{proxy.server_port}"
    with socket.socket() as reservation:
        reservation.bind((LOOPBACK, 0))
        proxy.port = reservation.getsockname()[1]
    address = f"{LOOPBACK}:{proxy.port}"
    _, hub = child(stack, [dist / "relay", "-site", origin, "-listen", address,
                         "-store", base / "devices.json"],
                   env, base, stderr=subprocess.STDOUT)
    if "服务启动" not in hub():
        raise AssertionError("relay unavailable")

    pc, pc_line = child(stack, [dist / "downloads/companion-linux-amd64", "-server",
                               "http://" + address,
                               "-state", base / "pc.state"],
                        dict(env, CODEX_HOME=info["home"]), info["project"])
    code = None
    while not code:
        code = re.search(r"配对码 (\d{4} \d{4} \d{4})", pc_line())

    return pin, info, proxy, origin, pc, code[1].replace(" ", ""), env


def run_jvm(base, stack, java, jar, classes, pin, info, proxy, origin, pc, code, env):
    # OpenJDK treats Origin as a restricted request header. Android sets it
    # directly. Do not install the self-signed leaf in the system trust store.
    app, line = child(stack, [java / "java", "-Dsun.net.http.allowRestrictedHeaders=true",
                             "-cp", os.pathsep.join(map(str, [jar, classes])),
                             "com.codex666ai.suixing.NativeTest", origin, pin,
                             info["thread"], info["reply"]], env, base, stderr=None)
    app.stdin.write(code + "\n")
    app.stdin.flush()
    while True:
        status = line()
        if re.fullmatch(r"confirm \d{6}", status):
            pc.stdin.write(status.split()[1] + "\n")
            pc.stdin.flush()
        elif status.startswith("PASS "):
            print(status, flush=True)
            if status.endswith("and local removal"):
                break
        else:
            raise RuntimeError("Unexpected test control frame")
    if app.wait(10) != 0:
        raise AssertionError("JVM client failed")
    pc.wait(10)
    for step in ("devices", "claim", "call", "forget"):
        if (step, 200) not in proxy.events:
            raise AssertionError("Missing successful " + step + " request")
    if len(proxy.identities) != 1:
        raise AssertionError("Unexpected traffic for an untrusted certificate or changed identity")
    if proxy.bad_frame or json.loads((base / "devices.json").read_text()) != {}:
        raise AssertionError("Invalid envelope or stale device")
    print("PASS native HTTP transitions, encrypted envelopes and empty device registry")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("Usage: python3 test/android/run.py DIST_DIRECTORY")
    with TemporaryDirectory(prefix="suixing-test-") as tmp, ExitStack() as cleanup:
        run(Path(sys.argv[1]).resolve(), Path(tmp), cleanup)
