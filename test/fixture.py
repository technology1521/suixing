#!/usr/bin/env python3
"""Start a loopback Responses fixture and seed one real, isolated Codex thread.

Run with python3 test/fixture.py <empty-directory>. Read one JSON line from
stdout, start the connector using "home" for CODEX_HOME and "project" as its
allowed root, and terminate this process when done. No model credentials needed.
"""

import json
import os
from pathlib import Path
import queue
import signal
import subprocess
import sys
import threading
import time
import uuid
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

SEED = "请帮我检查移动端的会话续接。"
FIRST = "电脑端已就绪，可以接着聊。"
REPLY = "已在原会话收到手机消息。"


class Responses(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/v1/responses":
            return self.send_error(404)
        size = int(self.headers.get("Content-Length", "0"))
        if not 0 < size <= 4 * 1024 * 1024:
            return self.send_error(413)
        request = json.loads(self.rfile.read(size))
        messages = request.get("input", [])
        # A continuation must include the previous assistant answer. A fresh
        # thread with the same latest prompt cannot pass the integration test.
        resumed = any(
            message.get("role") == "assistant"
            and any(part.get("text") == FIRST for part in message.get("content", []))
            for message in messages
        )
        answer = REPLY if resumed else FIRST
        # Exercise Codex's own workspace tool. Only this fixed relative filename
        # and deterministic content are used in the temporary project.
        command = "printf '%s\\n' phone-to-computer > mobile-proof.txt"
        latest = next((str(m.get("content", "")) for m in reversed(messages)
                       if m.get("role") == "user"), "")
        if "attachment-test" in latest and "suixing-file-fixture" in latest and "note.txt" in latest:
            answer = "收到附件内容"
        if "image-test" in latest and "input_image" in latest and "data:image/png;base64," in latest:
            answer = "收到手机图片"
        written = any(m.get("call_id") == "call_mobile_proof"
                      and m.get("type") in ("custom_tool_call_output", "function_call_output")
                      for m in messages)
        proof_requested = "写入验收文件" in latest or "write-proof" in latest
        if proof_requested and written:
            answer = "已处理手机发起的文件任务。"
            output = next((m.get("output", "") for m in reversed(messages)
                           if m.get("call_id") == "call_mobile_proof"), "")
            print(str(output)[:390], file=sys.stderr, flush=True)
        tool = next((t for t in request.get("tools", []) if t.get("name") == "exec_command"), None)
        write_request = proof_requested and not written
        if "等待停止测试" in latest:
            time.sleep(10)
        response = {"id": "resp_" + uuid.uuid4().hex, "status": "in_progress"}
        item = {"id": "msg_" + uuid.uuid4().hex, "type": "message",
                "role": "assistant", "status": "in_progress", "content": []}
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def emit(event, **fields):
            payload = json.dumps({"type": event, **fields})
            self.wfile.write(f"event: {event}\ndata: {payload}\n\n".encode())
            self.wfile.flush()

        emit("response.created", response=response)
        if write_request:
            if not tool:
                raise RuntimeError("Available workspace tools: " + ", ".join(
                    t.get("name", t.get("type", "")) for t in request.get("tools", [])))
            item = {"id": "tool_mobile", "name": "exec_command", "call_id": "call_mobile_proof",
                    "status": "completed", "type": "function_call",
                    "arguments": json.dumps({"cmd": command, "login": False})}
            emit("response.output_item.added", output_index=0, item=item)
            emit("response.output_item.done", output_index=0, item=item)
            response.update(status="completed", output=[item])
            emit("response.completed", response=response)
            return
        emit("response.output_item.added", output_index=0, item=item)
        emit("response.output_text.delta", output_index=0, content_index=0,
             item_id=item["id"], delta=answer)
        item.update(status="completed", content=[{"type": "output_text", "text": answer}])
        emit("response.output_item.done", output_index=0, item=item)
        response.update(status="completed", output=[item],
                        usage={"input_tokens": 20, "output_tokens": 10, "total_tokens": 30})
        emit("response.completed", response=response)


def configure(base, port):
    base.mkdir(mode=0o700, exist_ok=True)
    if any(base.iterdir()):
        raise ValueError("use a fresh, empty test directory")
    project, home = base / "project", base / "codex-home"
    project.mkdir(mode=0o700)
    home.mkdir(mode=0o700)
    (home / "config.toml").write_text(f'''
model = "gpt-5.4"
model_provider = "fixture"
approval_policy = "on-request"
sandbox_mode = "workspace-write"
check_for_update_on_startup = false
web_search = "disabled"

[analytics]
enabled = false

[feedback]
enabled = false

[model_providers.fixture]
name = "Loopback test"
base_url = "http://127.0.0.1:{port}/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0

[projects.{json.dumps(str(project), ensure_ascii=False)}]
trust_level = "trusted"
''', encoding="utf-8")
    return project, home


@contextmanager
def app_server(project, home):
    # Allow only the loopback mock through the child's network configuration.
    env = {
        "PATH": os.environ["PATH"], "HOME": str(project.parent), "CODEX_HOME": str(home),
        "NO_PROXY": "127.0.0.1,localhost", "HTTP_PROXY": "http://127.0.0.1:1",
        "HTTPS_PROXY": "http://127.0.0.1:1", "LANG": "C.UTF-8",
    }
    process = subprocess.Popen(["codex", "app-server", "--stdio"], cwd=project,
                               env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               text=True, encoding="utf-8")
    events = queue.Queue()

    def pump():
        for line in process.stdout:
            events.put(json.loads(line))
        events.put(None)

    threading.Thread(target=pump, daemon=True).start()

    def receive(key, expected):
        deadline = time.monotonic() + 25
        while True:
            msg = events.get(timeout=max(0, deadline - time.monotonic()))
            if msg is None:
                raise RuntimeError("app-server closed before sending " + str(expected))
            if msg.get(key) == expected:
                if "error" in msg:
                    raise RuntimeError(msg["error"])
                return msg["result"] if key == "id" else msg["params"]

    def call(method, **params):
        rid = uuid.uuid4().hex
        msg = {"method": method, "params": params}
        if method != "initialized":
            msg["id"] = rid
        process.stdin.write(json.dumps(msg) + "\n")
        process.stdin.flush()
        if "id" in msg:
            return receive("id", rid)

    try:
        call("initialize", clientInfo={"name": "mobile_fixture", "version": "1.0"})
        call("initialized")
        yield call, receive
    finally:
        process.stdin.close()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.terminate()
            process.wait(timeout=5)
        process.stdout.close()


def seed(project, home, extra_root=None):
    if extra_root:
        extra_root.mkdir()
        # Older clients persist additional workspace roots in the thread.
        with (home / "config.toml").open("a") as config:
            config.write(f'\n[sandbox_workspace_write]\nwritable_roots = [{json.dumps(str(extra_root))}]\n')
    with app_server(project, home) as (call, receive):
        started = call("thread/start", cwd=str(project))
        if extra_root:
            assert str(extra_root) in started["sandbox"]["writableRoots"]
        thread = started["thread"]["id"]
        call("turn/start", threadId=thread, input=[{"type": "text", "text": SEED}])
        turn = receive("method", "turn/completed")["turn"]
        if turn["status"] != "completed":
            raise RuntimeError(turn.get("error") or turn["status"])
    with app_server(project, home) as (call, _):
        if not any(t["id"] == thread for t in call("thread/list")["data"]):
            raise RuntimeError("new app-server cannot list seeded thread")
        turns = call("thread/read", threadId=thread, includeTurns=True)["thread"]["turns"]
        if not any(item.get("text") == FIRST for t in turns for item in t["items"]):
            raise RuntimeError("new app-server cannot read seeded answer")
    return thread


def main(directory):
    stop = threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    with ThreadingHTTPServer(("127.0.0.1", 0), Responses) as server:
        project, home = configure(Path(directory).resolve(), server.server_port)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            extra = project.parent / "other-project" if "--multi-root" in sys.argv[2:] else None
            thread = seed(project, home, extra)
            print(json.dumps({"thread": thread, "project": str(project), "home": str(home),
                              "reply": REPLY}, ensure_ascii=False), flush=True)
            stop.wait()
        finally:
            server.shutdown()


if __name__ == "__main__":
    main(sys.argv[1])
