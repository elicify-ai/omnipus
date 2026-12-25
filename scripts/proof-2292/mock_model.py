# Scripted OpenAI-compatible chat server for the #2292 docker proof.
#
# Speaks the same wire subset the product's OpenAI-compatible provider
# client already consumes (streamed and non-streamed chat completions, a
# models list, and OpenAI tool calls), so the agent under test calls its
# bash tool with exactly the command the proof step asks for. No model key
# and no retries are needed in this mode.
#
# Behaviour, per request:
#   - find the proof command marker in the most recent user message;
#   - if a bash tool call for that exact command is already present in the
#     conversation history AND a tool result for it followed, answer with a
#     plain final message (the turn is complete);
#   - otherwise answer with one bash tool call carrying that exact command.
#
# The server binds 0.0.0.0 so the container can reach it through Docker's
# host-gateway address; it logs nothing and keeps no state on disk.

import json
import re
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROOF_COMMAND_MARKER = "PROOF2292-COMMAND:"
PROOF_SELF_CHECK_MARKER = "PROOF2292-SELFCHECK:"
SELF_CHECK_COMMAND = "echo proof-2292-selfcheck"
SHELL_TOOL_NAME = "bash"
TOOL_CALL_ID = "call_proof2292"
DONE_TEXT = "done"
_SERVER = None


def _message_text(content):
    """Flatten a message's content to plain text (string or content parts)."""
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        parts = []
        for part in content:
            if isinstance(part, dict) and isinstance(part.get("text"), str):
                parts.append(part["text"])
        return "".join(parts)
    return ""


def _tool_call_commands(messages):
    """Return {tool_call_id: command} for every bash call in the history."""
    calls = {}
    for msg in messages or []:
        if not isinstance(msg, dict) or msg.get("role") != "assistant":
            continue
        for tc in msg.get("tool_calls") or []:
            if not isinstance(tc, dict):
                continue
            fn = tc.get("function") or {}
            if fn.get("name") != SHELL_TOOL_NAME:
                continue
            try:
                args = json.loads(fn.get("arguments") or "{}")
            except ValueError:
                continue
            if isinstance(args, dict) and isinstance(args.get("command"), str):
                calls[tc.get("id")] = args["command"]
    return calls


def _decide_reply(messages):
    """Return the bash command to call next, or None when it already ran."""
    command = None
    for msg in reversed(messages or []):
        if not isinstance(msg, dict) or msg.get("role") != "user":
            continue
        text = _message_text(msg.get("content"))
        if PROOF_SELF_CHECK_MARKER in text:
            command = SELF_CHECK_COMMAND
            break
        match = re.search(re.escape(PROOF_COMMAND_MARKER) + r"\s*(.+)$", text)
        if match:
            command = match.group(1).strip()
            break
    if command is None:
        return None
    ran = {tc_id for tc_id, cmd in _tool_call_commands(messages).items() if cmd == command}
    if not ran:
        return command
    result_ids = {
        msg.get("tool_call_id")
        for msg in messages or []
        if isinstance(msg, dict) and msg.get("role") == "tool"
    }
    if ran & result_ids:
        return None
    return command


def _sse_chunk(model, delta, finish_reason):
    payload = {
        "id": "proof2292",
        "object": "chat.completion.chunk",
        "model": model,
        "choices": [{"index": 0, "delta": delta, "finish_reason": finish_reason}],
    }
    return "data: " + json.dumps(payload) + "\n\n"


class _Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "proof2292"
    sys_version = ""

    def log_message(self, fmt, *args):  # noqa: A003 - deliberate silence
        return

    def _reject(self, status, message):
        body = json.dumps({"error": {"message": message}}).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path in ("/models", "/v1/models"):
            body = json.dumps({
                "object": "list",
                "data": [{"id": self.server.proof_model_id, "object": "model"}],
            }).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self._reject(404, "unexpected route")

    def do_POST(self):
        path = self.path.split("?", 1)[0]
        if path not in ("/chat/completions", "/v1/chat/completions"):
            self._reject(404, "unexpected route")
            return
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b""
        try:
            body = json.loads(raw.decode("utf-8"))
        except (ValueError, UnicodeDecodeError):
            self._reject(400, "invalid request body")
            return
        if not isinstance(body, dict):
            self._reject(400, "invalid request body")
            return
        model = body.get("model") or self.server.proof_model_id
        command = _decide_reply(body.get("messages"))
        counters = getattr(self.server, "proof_counters", None)
        if counters is not None:
            with counters["lock"]:
                counters["requests"] += 1
                if command is not None:
                    counters["commands"] += 1
        if body.get("stream") is True:
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.end_headers()
            if command is None:
                self.wfile.write(_sse_chunk(model, {"role": "assistant", "content": DONE_TEXT}, None).encode())
                self.wfile.write(_sse_chunk(model, {}, "stop").encode())
            else:
                arguments = json.dumps({"command": command})
                delta = {
                    "role": "assistant",
                    "tool_calls": [{
                        "index": 0,
                        "id": TOOL_CALL_ID,
                        "type": "function",
                        "function": {"name": SHELL_TOOL_NAME, "arguments": arguments},
                    }],
                }
                self.wfile.write(_sse_chunk(model, delta, None).encode())
                self.wfile.write(_sse_chunk(model, {}, "tool_calls").encode())
            self.wfile.write(b"data: [DONE]\n\n")
            return
        payload = {
            "id": "proof2292",
            "object": "chat.completion",
            "model": model,
            "choices": [{
                "index": 0,
                "finish_reason": "stop" if command is None else "tool_calls",
            }],
        }
        if command is None:
            payload["choices"][0]["message"] = {"role": "assistant", "content": DONE_TEXT}
        else:
            payload["choices"][0]["message"] = {
                "role": "assistant",
                "content": "",
                "tool_calls": [{
                    "id": TOOL_CALL_ID,
                    "type": "function",
                    "function": {"name": SHELL_TOOL_NAME, "arguments": json.dumps({"command": command})},
                }],
            }
        body_bytes = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body_bytes)))
        self.end_headers()
        self.wfile.write(body_bytes)


class ProofModelServer:
    """The scripted model. start() returns the bound port; stop() shuts down.

    snapshot() exposes only counters: how many chat requests arrived and how
    many of them carried a recognisable proof command. The proof's self-check
    turn reads them to tell a dead run apart from an unrecognised prompt.
    """

    def __init__(self, model_id):
        self.model_id = model_id
        self._httpd = None
        self._thread = None
        self._counters = {"requests": 0, "commands": 0, "lock": threading.Lock()}

    def start(self):
        self._httpd = ThreadingHTTPServer(("0.0.0.0", 0), _Handler)
        self._httpd.proof_model_id = self.model_id
        self._httpd.proof_counters = self._counters
        self._thread = threading.Thread(target=self._httpd.serve_forever, daemon=True)
        self._thread.start()
        return self._httpd.server_address[1]

    def snapshot(self):
        """Fixed counter dict: requests received, commands recognised."""
        with self._counters["lock"]:
            return {"requests": self._counters["requests"],
                    "commands": self._counters["commands"]}

    def stop(self):
        if self._httpd is not None:
            self._httpd.shutdown()
            self._httpd.server_close()
            self._httpd = None
