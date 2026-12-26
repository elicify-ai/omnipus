# Scripted OpenAI-compatible chat server for the #2338 docker proof.
#
# Adapted from scripts/proof-2292/mock_model.py (the #2292 docker proof,
# branch teama/2292-docker-proof): same wire subset the product's
# OpenAI-compatible provider client already consumes (streamed and
# non-streamed chat completions, a models list, OpenAI tool calls), so no
# model key and no retries are needed. Extended from one bash marker to the
# row set #2338 must drive: foreground and background bash, the browser
# (navigate + read text), an office preview, and a helper agent that writes
# a file (delegate to the seeded General Purpose worker).
#
# Behaviour, per chat request:
#   - find the row marker in the most recent user message (or, for the
#     helper's child session, anywhere in the conversation);
#   - answer with the NEXT tool call of that row's fixed sequence, or with
#     a plain final message once the sequence's calls all carry results.
#   - a request whose system prompt starts the worker prompt ("You are
#     General Purpose") is the helper child: it answers with one write_file
#     call carrying the task's file and content, then finishes.
#
# The server also serves one fixed proof page on GET /proof2338.html so the
# browser row reads known text without any outside site.
#
# It binds 0.0.0.0 so the container can reach it through Docker's
# host-gateway address; it logs nothing and keeps no state on disk.

import json
import re
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROOF_COMMAND_MARKER = "PROOF2338-COMMAND:"
PROOF_COMMAND_BG_MARKER = "PROOF2338-BGCOMMAND:"
PROOF_BROWSE_MARKER = "PROOF2338-BROWSE:"
PROOF_PREVIEW_MARKER = "PROOF2338-PREVIEW:"
PROOF_HELPER_MARKER = "PROOF2338-HELPER:"
PROOF_WORKER_TASK_MARKER = "PROOF2338-WORKERTASK:"
PROOF_SELF_CHECK_MARKER = "PROOF2338-SELFCHECK:"
SELF_CHECK_COMMAND = "echo proof-2338-selfcheck"
WORKER_SYSTEM_SNIPPET = "You are General Purpose"
PROOF_PAGE_PATH = "/proof2338.html"
PROOF_PAGE_TEXT = "BROWSER-OK-2338 the proof page served its fixed sentence"
TOOL_CALL_ID_PREFIX = "call_proof2338_"
DONE_TEXT = "done"
_SERVER = None
_COUNTER_LOCK = threading.Lock()
_COUNTER = [0]


def _next_call_id():
    with _COUNTER_LOCK:
        _COUNTER[0] += 1
        return f"{TOOL_CALL_ID_PREFIX}{_COUNTER[0]}"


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


def _all_text(messages):
    return "\n".join(
        _message_text(msg.get("content"))
        for msg in messages or []
        if isinstance(msg, dict)
    )


def _system_text(messages):
    for msg in messages or []:
        if isinstance(msg, dict) and msg.get("role") == "system":
            return _message_text(msg.get("content"))
    return ""


def _tool_calls(messages):
    """Return [{id, name, args}] for every tool call in the history."""
    calls = []
    for msg in messages or []:
        if not isinstance(msg, dict) or msg.get("role") != "assistant":
            continue
        for tc in msg.get("tool_calls") or []:
            if not isinstance(tc, dict):
                continue
            fn = tc.get("function") or {}
            try:
                args = json.loads(fn.get("arguments") or "{}")
            except ValueError:
                args = {}
            calls.append({"id": tc.get("id"), "name": fn.get("name"),
                          "args": args if isinstance(args, dict) else {}})
    return calls


def _result_ids(messages):
    return {
        msg.get("tool_call_id")
        for msg in messages or []
        if isinstance(msg, dict) and msg.get("role") == "tool"
    }


def _call_with_result(calls, result_ids, predicate):
    """The last call matching predicate that already carries a tool result."""
    found = None
    for call in calls:
        if predicate(call) and call.get("id") in result_ids:
            found = call
    return found


def _tool_call(name, args):
    return [{
        "id": _next_call_id(),
        "type": "function",
        "function": {"name": name, "arguments": json.dumps(args)},
    }]


def _decide_reply(messages):
    """Return (tool_name, args) for the next call, or None to finish."""
    calls = _tool_calls(messages)
    results = _result_ids(messages)
    system = _system_text(messages)
    text = _all_text(messages)

    # The helper child (seeded General Purpose worker): write the file, done.
    if WORKER_SYSTEM_SNIPPET in system:
        match = re.search(
            re.escape(PROOF_WORKER_TASK_MARKER) + r"\s*(\S+)\s+([\s\S]+)$", text)
        if not match:
            return None
        path, content = match.group(1), match.group(2).strip()
        if _call_with_result(calls, results, lambda c: c["name"] == "write_file" and c["args"].get("path") == path):
            return None
        return "write_file", {"path": path, "content": content}

    # Main agent rows, keyed on the newest user message's marker.
    last_user = ""
    for msg in reversed(messages or []):
        if isinstance(msg, dict) and msg.get("role") == "user":
            last_user = _message_text(msg.get("content"))
            break

    match = re.search(re.escape(PROOF_COMMAND_MARKER) + r"\s*(.+)$", last_user)
    if match:
        command = match.group(1).strip()
        if _call_with_result(calls, results,
                             lambda c: c["name"] == "bash" and c["args"].get("command") == command):
            return None
        return "bash", {"command": command}

    match = re.search(re.escape(PROOF_COMMAND_BG_MARKER) + r"\s*(.+)$", last_user)
    if match:
        command = match.group(1).strip()
        # The background START is the event this row drives; its tool result
        # (a session id) may lag, and re-emitting would open a second session
        # for the same command. Key on call existence, not on the result.
        if any(c["name"] == "bash" and c["args"].get("command") == command for c in calls):
            return None
        return "bash", {"command": command, "run_in_background": True}

    match = re.search(re.escape(PROOF_BROWSE_MARKER) + r"\s*(\S+)", last_user)
    if match:
        url = match.group(1)
        navigated = _call_with_result(
            calls, results, lambda c: c["name"] == "browser_navigate" and c["args"].get("url") == url)
        if navigated is None:
            return "browser_navigate", {"url": url}
        if _call_with_result(calls, results, lambda c: c["name"] == "browser_get_text") is None:
            return "browser_get_text", {}
        return None

    match = re.search(re.escape(PROOF_PREVIEW_MARKER) + r"\s*(\S+)", last_user)
    if match:
        file_path = match.group(1)
        if _call_with_result(
                calls, results,
                lambda c: c["name"] == "preview_document" and c["args"].get("file") == file_path):
            return None
        return "preview_document", {"file": file_path}

    match = re.search(
        re.escape(PROOF_HELPER_MARKER) + r"\s*(\S+)\s+([\s\S]+)$", last_user)
    if match:
        path, content = match.group(1), match.group(2).strip()
        task = (f"Write the file {path} in your workspace with exactly this "
                f"content: {PROOF_WORKER_TASK_MARKER} {path} {content}")
        # The launch is the event; the child then runs in its own session and
        # its completion reaches the parent out of band. Key on existence.
        if any(c["name"] == "delegate"
               and c["args"].get("action", "run") in ("run", None)
               and c["args"].get("agent_id") == "worker"
               and task in (c["args"].get("task") or "") for c in calls):
            return None
        return "delegate", {"action": "run", "agent_id": "worker",
                            "label": "proof-2338-helper", "task": task}

    if PROOF_SELF_CHECK_MARKER in last_user:
        if _call_with_result(calls, results,
                             lambda c: c["name"] == "bash"
                             and c["args"].get("command") == SELF_CHECK_COMMAND):
            return None
        return "bash", {"command": SELF_CHECK_COMMAND}

    return None


# ---------------------------------------------------------------------------
# Wire plumbing (same subset as the #2292 mock: non-streamed and streamed
# chat completions, a models list, the fixed proof page).
# ---------------------------------------------------------------------------

def _sse_chunk(model, delta, finish_reason):
    payload = {
        "id": "proof2338",
        "object": "chat.completion.chunk",
        "model": model,
        "choices": [{"index": 0, "delta": delta, "finish_reason": finish_reason}],
    }
    return f"data: {json.dumps(payload)}\n\n"


def _completion_payload(model, messages, stream):
    decided = _decide_reply(messages)
    if decided is None:
        message = {"role": "assistant", "content": DONE_TEXT}
        finish = "stop"
    else:
        name, args = decided
        message = {"role": "assistant", "content": "", "tool_calls": _tool_call(name, args)}
        finish = "tool_calls"
    if stream:
        parts = [_sse_chunk(model, {"role": "assistant"}, None)]
        if message.get("tool_calls"):
            for tc in message["tool_calls"]:
                parts.append(_sse_chunk(model, {"tool_calls": [tc]}, None))
        else:
            parts.append(_sse_chunk(model, {"content": message.get("content", "")}, None))
        parts.append(_sse_chunk(model, {}, finish))
        parts.append("data: [DONE]\n\n")
        return "".join(parts)
    return json.dumps({
        "id": "proof2338",
        "object": "chat.completion",
        "model": model,
        "choices": [{"index": 0, "message": message, "finish_reason": finish}],
    })


class _Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):  # noqa: A003 - keep stdout clean
        return

    def _send(self, status, body, ctype):
        data = body.encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == PROOF_PAGE_PATH:
            self._send(200, f"<!doctype html><title>proof2338</title>"
                            f"<p id=\"proof-line\">{PROOF_PAGE_TEXT}</p>",
                       "text/html; charset=utf-8")
            return
        if self.path in ("/v1/models", "/models"):
            self._send(200, json.dumps({"object": "list", "data": [{"id": "proof2338"}]}),
                       "application/json")
            return
        self._send(404, "not found", "text/plain")

    def do_POST(self):
        try:
            length = int(self.headers.get("Content-Length") or 0)
            request = json.loads(self.rfile.read(length).decode("utf-8"))
        except (ValueError, OSError):
            self._send(400, "{\"error\": {\"message\": \"bad request\"}}", "application/json")
            return
        model = request.get("model") or "proof2338"
        messages = request.get("messages") or []
        with _COUNTER_LOCK:
            _COUNTER[0] += 1
        if request.get("stream"):
            body = _completion_payload(model, messages, stream=True)
            self._send(200, body, "text/event-stream")
        else:
            self._send(200, _completion_payload(model, messages, stream=False),
                       "application/json")

    def do_DELETE(self):
        # Some clients disconnect the stream this way; answer and move on.
        self._send(200, "{}", "application/json")


class MockServer:
    """Threading server wrapper with request counters for the self-check."""

    def __init__(self, port):
        self.port = port
        self.requests = 0
        self.commands = 0
        self._lock = threading.Lock()
        self._httpd = ThreadingHTTPServer(("0.0.0.0", port), _Handler)
        self._thread = threading.Thread(target=self._httpd.serve_forever, daemon=True)
        self._thread.start()

    def snapshot(self):
        with _COUNTER_LOCK:
            return {"requests": _COUNTER[0]}

    def stop(self):
        self._httpd.shutdown()
        self._httpd.server_close()


def start_mock(port):
    """Start the scripted server; returns the wrapper used by run.py."""
    return MockServer(port)
