#!/usr/bin/env python3
"""Fake Responses-API model for the #1979 row 18 test. No real model, no cost.

Usage: python3 -I isolation1979_fake_responses.py <request-log.jsonl>
Binds a free port on 127.0.0.1 and prints it as its first output line.

FAKE_SCRIPT names a JSON list of shell command strings; it is read again on
every request, so a test can change it between runs. The server answers with
the next command as one tool call, then a final message. The step is the
number of tool outputs sent after the last user message.
"""
import json, os, sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG = sys.argv[1]
def load_script():
    with open(os.environ["FAKE_SCRIPT"]) as f:
        script = json.load(f)
    if not isinstance(script, list) or not all(isinstance(c, str) for c in script):
        sys.exit("FAKE_SCRIPT must be a JSON list of strings")
    return script


n = [0]
OUTPUT_TYPES = ("function_call_output", "custom_tool_call_output", "local_shell_call_output")


def log(obj):
    with open(LOG, "a") as f:
        f.write(json.dumps(obj) + "\n")


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        log({"t": time.time(), "method": "GET", "path": self.path})
        body = json.dumps({"data": [], "models": []}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        try:
            req = json.loads(raw)
        except Exception:
            req = {}
        n[0] += 1
        script = load_script()
        tools = [t.get("name") or t.get("type") for t in req.get("tools", []) if isinstance(t, dict)]
        items = req.get("input", []) if isinstance(req.get("input"), list) else []
        last_user = max([k for k, i in enumerate(items) if isinstance(i, dict) and i.get("role") == "user"] or [-1])
        outputs = [i for k, i in enumerate(items) if k > last_user and isinstance(i, dict) and i.get("type") in OUTPUT_TYPES]
        step = len(outputs)
        log({"t": time.time(), "n": n[0], "path": self.path, "tools": tools, "step": step,
             "outputs_after_last_user": [o.get("output") for o in outputs]})
        rid = "resp_%d" % n[0]
        if step >= len(script):
            item = {"type": "message", "role": "assistant", "id": "msg_%d" % n[0],
                    "content": [{"type": "output_text", "text": "fake model: done"}]}
        elif "exec_command" in tools:
            item = {"type": "function_call", "id": "fc_%d" % n[0], "call_id": "call_%d" % n[0],
                    "name": "exec_command", "arguments": json.dumps({"cmd": script[step]})}
        elif "shell" in tools:
            item = {"type": "function_call", "id": "fc_%d" % n[0], "call_id": "call_%d" % n[0],
                    "name": "shell", "arguments": json.dumps({"command": ["bash", "-c", script[step]]})}
        else:
            item = {"type": "message", "role": "assistant", "id": "msg_%d" % n[0],
                    "content": [{"type": "output_text", "text": "fake model: no shell tool offered: %s" % tools}]}
        log({"n": n[0], "reply_item": item})
        events = [
            ("response.created", {"type": "response.created", "response": {"id": rid}}),
            ("response.output_item.done", {"type": "response.output_item.done", "output_index": 0, "item": item}),
            ("response.completed", {"type": "response.completed", "response": {"id": rid, "usage": {
                "input_tokens": 1, "input_tokens_details": None, "output_tokens": 1,
                "output_tokens_details": None, "total_tokens": 2}}}),
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for name, data in events:
            self.wfile.write(("event: %s\ndata: %s\n\n" % (name, json.dumps(data))).encode())
            self.wfile.flush()


server = ThreadingHTTPServer(("127.0.0.1", 0), H)
print(server.server_address[1], flush=True)
server.serve_forever()
