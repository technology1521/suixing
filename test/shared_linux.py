#!/usr/bin/env python3
"""Run python3 -B test/shared_linux.py /absolute/path/to/connector-test-helper.

The helper exchanges one JSON rpc.Request and rpc.Response per line. A second
client keeps the original conversation open in a real Linux Codex app-server.
All profiles, projects, model traffic and sockets are local to this test.
"""
import base64
import hashlib
import json
import os
from pathlib import Path
import select
import socket
import stat
import subprocess
import sys
import threading
import time
from contextlib import ExitStack
from http.server import ThreadingHTTPServer
from tempfile import TemporaryDirectory

import fixture


class PausableModel(fixture.Responses):
    """Hold the desktop turn until the test has checked both mobile actions."""

    def do_POST(self):
        if not self.server.release.is_set():
            self.server.entered.set()
            if not self.server.release.wait(30):
                return self.send_error(504)
        super().do_POST()


class Desktop:
    """Small text-frame WebSocket client for the private Unix test socket."""

    def __init__(self, stack, path):
        self.sock = stack.enter_context(socket.socket(socket.AF_UNIX))
        self.sock.settimeout(20)
        self.sock.connect(str(path))
        self.reader = stack.enter_context(self.sock.makefile("rb"))
        key = base64.b64encode(os.urandom(16))
        self.sock.sendall(b"GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\n"
                          b"Connection: Upgrade\r\nSec-WebSocket-Version: 13\r\n"
                          b"Sec-WebSocket-Key: " + key + b"\r\n\r\n")
        assert self.reader.readline().startswith(b"HTTP/1.1 101 ")
        expected = base64.b64encode(hashlib.sha1(
            key + b"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest())
        headers = {}
        while (line := self.reader.readline()) != b"\r\n":
            name, value = line.split(b":", 1)
            headers[name.lower()] = value.strip()
        assert headers[b"sec-websocket-accept"] == expected
        self.serial = 0
        self.completed = []
        self.call("initialize", clientInfo={"name": "suixing_desktop_test", "version": "1"},
                  capabilities={"experimentalApi": True})
        self.send(json.dumps({"method": "initialized"}).encode())

    def send(self, body, opcode=1):
        size = len(body)
        length = bytes([128 + size]) if size < 126 else b"\xfe" + size.to_bytes(2, "big")
        mask = os.urandom(4)
        masked = bytes(b ^ mask[i % 4] for i, b in enumerate(body))
        self.sock.sendall(bytes([128 + opcode]) + length + mask + masked)

    def receive(self):
        body = bytearray()
        while True:
            first, size = self.reader.read(2)
            opcode = first & 15
            assert size < 128 and opcode in (0, 1, 9, 10), (opcode, size)
            if size >= 126:
                size = int.from_bytes(self.reader.read(2 if size == 126 else 8), "big")
            assert size <= 16 << 20
            part = self.reader.read(size)
            if opcode == 9:
                self.send(part, 10)
            elif opcode != 10:
                body.extend(part)
                if first & 128:
                    break
        msg = json.loads(body)
        if msg.get("method") == "turn/completed":
            self.completed.append(msg["params"])
        return msg

    def call(self, method, **params):
        self.serial += 1
        self.send(json.dumps({"method": method, "params": params, "id": self.serial}).encode())
        while True:
            event = self.receive()
            if "method" not in event and event.get("id") == self.serial:
                assert "error" not in event, (method, event.get("error"))
                return event["result"]

    def wait_turn(self, thread_id, turn_id):
        while not self.completed:
            self.receive()
        event = self.completed.pop(0)
        assert event["threadId"] == thread_id
        turn = event["turn"]
        assert turn["status"] == "completed", turn.get("error")
        if turn_id:
            assert turn["id"] == turn_id
        return turn["id"]


def child(stack, cmd, project, env, interactive=False):
    def finish(proc):
        if proc.stdin:
            proc.stdin.close()
        if proc.poll() is None:
            proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        if proc.stdout:
            proc.stdout.close()

    stream = subprocess.PIPE if interactive else subprocess.DEVNULL
    proc = subprocess.Popen(cmd, cwd=project, env=env, stdin=stream, stdout=stream,
                            text=True, encoding="utf-8")
    stack.callback(finish, proc)
    return proc


def verify(helper, base, stack):
    model = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), PausableModel))
    model.release = threading.Event()
    model.entered = threading.Event()
    model.release.set()
    threading.Thread(target=model.serve_forever, daemon=True).start()
    stack.callback(model.shutdown)
    project, profile = fixture.configure(base, model.server_port)
    other = base / "untrusted"
    other.mkdir()
    env = {
        "PATH": os.environ["PATH"], "LANG": "C.UTF-8", "HOME": str(base),
        "CODEX_HOME": str(profile), "XDG_CONFIG_HOME": str(base / "settings"),
        "NO_PROXY": "127.0.0.1,localhost", "HTTP_PROXY": "http://127.0.0.1:1",
        "HTTPS_PROXY": "http://127.0.0.1:1",
    }
    path = profile / "app-server-control" / "app-server-control.sock"
    path.parent.mkdir(mode=0o700)
    server = child(stack, ["codex", "app-server", "--listen", "unix://" + str(path)], project, env)
    for _ in range(200):
        if path.is_socket() and stat.S_IMODE(path.stat().st_mode) == 0o600:
            break
        assert server.poll() is None, "test app-server exited"
        time.sleep(.05)
    else:
        raise RuntimeError("no private test socket")

    pc = Desktop(stack, path)
    start = pc.call("thread/start", cwd=str(project), runtimeWorkspaceRoots=[str(project), str(other)],
                    sandbox="workspace-write", approvalPolicy="on-request", approvalsReviewer="auto_review")
    assert start["approvalsReviewer"] == "auto_review"
    assert str(other) in start["runtimeWorkspaceRoots"]
    tid = start["thread"]["id"]

    def desktop_turn(text):
        return pc.call("turn/start", threadId=tid, input=[{"type": "text", "text": text}])["turn"]["id"]

    pc.wait_turn(tid, desktop_turn(fixture.SEED))
    app = child(stack, [helper], project, env, interactive=True)

    def phone(op, **fields):
        if op not in ("projects", "create"):
            fields.setdefault("thread", tid)
        app.stdin.write(json.dumps(dict(op=op, **fields)) + "\n")
        app.stdin.flush()
        assert select.select([app.stdout], [], [], 30)[0], "test helper timed out"
        line = app.stdout.readline()
        assert line, "test helper exited"
        return json.loads(line)

    def check_idle():
        for _ in range(80):
            result = phone("read")
            assert not result.get("error"), result.get("error")
            assert result["thread"]["id"] == tid
            if result["canSend"] and not result["thread"]["running"]:
                return result
            time.sleep(.1)
        raise AssertionError("phone never saw an idle writable thread")

    def continue_from_phone(text):
        result = phone("send", text=text)
        assert not result.get("error"), result.get("error")
        turn_id = pc.wait_turn(tid, result.get("turn"))
        page = check_idle()
        assert sum(m.get("text") == text for m in page["messages"]) == 1
        assert any(m["id"].startswith(turn_id + "/") and m["text"] == fixture.REPLY
                   for m in page["messages"]), "mobile turn did not receive the original context"
        state = pc.call("thread/resume", threadId=tid, excludeTurns=True)
        assert state["thread"]["id"] == tid and state["cwd"] == str(project)
        assert state["approvalsReviewer"] == "auto_review" and state["approvalPolicy"] == "on-request"
        assert state["runtimeWorkspaceRoots"] == [str(project)]
        sandbox = state["sandbox"]
        assert sandbox["type"] == "workspaceWrite" and not sandbox.get("networkAccess")
        assert set(sandbox.get("writableRoots", [])) <= {str(project)}
        assert sandbox["excludeSlashTmp"] and sandbox["excludeTmpdirEnvVar"]

    check_idle()
    continue_from_phone("phone-after-desktop")
    print("PASS open desktop, original thread and context, same reviewer and one authorized project")
    model.release.clear()
    try:
        turn = desktop_turn("desktop-busy")
        assert model.entered.wait(12), "desktop turn never reached the model"
        busy = phone("read")
        assert busy["thread"]["running"] and not busy["canSend"] and not busy.get("turn")
        assert phone("send", text="must-never-run").get("error")
        assert phone("stop", turn=turn).get("error")
    finally:
        model.release.set()
    pc.wait_turn(tid, turn)
    check_idle()
    continue_from_phone("phone-after-busy")
    history = pc.call("thread/read", threadId=tid, includeTurns=True)["thread"]
    assert history["id"] == tid
    prompts = [part.get("text") for entry in history["turns"] for item in entry["items"]
               if item["type"] == "userMessage" for part in item["content"] if part["type"] == "text"]
    assert prompts == [fixture.SEED, "phone-after-desktop", "desktop-busy", "phone-after-busy"], prompts
    print("PASS desktop received both messages once, running task protected and continuation restored")

    choices = phone("projects")
    project_id = next(p["id"] for p in choices["projects"] if p["path"] == str(project))
    for label, options in [("direct", {}), ("project", {"project":project_id})]:
        result = phone("create", text="create-" + label, **options)
        assert not result.get("error"), (label, result.get("error"))
        created = result["thread"]["id"]
        assert created != tid
        for turn in range(2):
            for _ in range(80):
                page = phone("read", thread=created)
                if page.get("canSend") and not page["thread"]["running"]:
                    break
                time.sleep(.1)
            else:
                raise AssertionError((label, page.get("error"), "unavailable"))
            expected = fixture.FIRST if turn == 0 else fixture.REPLY
            assert any(m["text"] == expected for m in page["messages"]), label
            if turn == 0:
                follow = phone("send", thread=created, text="continue-" + label)
                assert not follow.get("error"), (label, follow.get("error"))
        print("PASS create and continue", label)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: python3 -B test/shared_linux.py path/to/test-helper")
    with TemporaryDirectory(prefix="sx-shared-") as temp, ExitStack() as stack:
        verify(Path(sys.argv[1]).resolve(strict=True), Path(temp).resolve(), stack)
