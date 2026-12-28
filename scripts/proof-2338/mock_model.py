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
#   - find the row marker in the newest user message that carries one,
#     skipping a later user note that has none (a clock line is appended
#     after the real prompt);
#   - answer with the NEXT tool call of that row's fixed sequence, or with
#     a plain final message once the sequence's calls all carry results.
#   - a hidden tool (the browser, the document preview) is loaded first:
#     ToolSearch with those names, then the tool. That is what the product
#     tells a model to do. The level is not preset.
#   - a request whose system text contains the worker sentence ("You are
#     General Purpose") and whose marked user text is the worker task, not
#     a parent-row marker, is the helper child: one write_file call, then
#     finish. A parent-row marker wins over that sentence.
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
PROOF_CWD_MARKER = "PROOF2338-CWD:"
PROOF_COMMAND_BG_MARKER = "PROOF2338-BGCOMMAND:"
PROOF_BROWSE_MARKER = "PROOF2338-BROWSE:"
PROOF_PREVIEW_MARKER = "PROOF2338-PREVIEW:"
PROOF_HELPER_MARKER = "PROOF2338-HELPER:"
PROOF_WORKER_TASK_MARKER = "PROOF2338-WORKERTASK:"
PROOF_SELF_CHECK_MARKER = "PROOF2338-SELFCHECK:"
PROOF_PLAIN_MARKER = "PROOF2338-PLAIN:"
PROOF_MCP_MARKER = "PROOF2338-MCP:"
PROOF_SERVE_MARKER = "PROOF2338-SERVE:"
PROOF_FILE_MARKER = "PROOF2338-FILE:"
FILE_TOOLS = ("write_file", "edit_file", "read_file")
SELF_CHECK_COMMAND = "echo proof-2338-selfcheck"
WORKER_SYSTEM_SNIPPET = "You are General Purpose"
PROOF_PAGE_PATH = "/proof2338.html"


def proof_page_request(path):
    """The proof page, with or without a query. The query is how a later read
    is a different address."""
    return (path or "").split("?", 1)[0] == PROOF_PAGE_PATH
PROOF_PAGE_TEXT = "BROWSER-OK-2338 the proof page served its fixed sentence"
_PAGE_WORDS = {}
_PAGE_WORD_LOCK = threading.Lock()


def arm_page_word(query, word):
    """After a restart, one query serves this word and no earlier sentence."""
    with _PAGE_WORD_LOCK:
        _PAGE_WORDS[query] = word


def clear_page_words():
    with _PAGE_WORD_LOCK:
        _PAGE_WORDS.clear()


def armed_page_word(path):
    raw = path or ""
    query = raw.split("?", 1)[1] if "?" in raw else ""
    with _PAGE_WORD_LOCK:
        return _PAGE_WORDS.get(query, "")


def page_sentence(path):
    """The fixed sentence until a restart arms a new word for that query."""
    word = armed_page_word(path)
    if word:
        return word
    return PROOF_PAGE_TEXT
BROWSER_SELECTOR = "#proof-line"
TOOL_CALL_ID_PREFIX = "call_proof2338_"
DONE_TEXT = "done"
_SERVER = None
_COUNTER_LOCK = threading.Lock()
_COUNTER = [0]
_OFFERED_MCP_CALLS = set()
_MCP_REQUESTS = [0]
_MCP_NOT_OFFERED = [0]
_PARENT_MARKERS = (
    PROOF_COMMAND_MARKER,
    PROOF_COMMAND_BG_MARKER,
    PROOF_BROWSE_MARKER,
    PROOF_PREVIEW_MARKER,
    PROOF_HELPER_MARKER,
    PROOF_SELF_CHECK_MARKER,
    PROOF_MCP_MARKER,
    PROOF_SERVE_MARKER,
    PROOF_FILE_MARKER,
)
_PROOF_MARKERS = _PARENT_MARKERS + (PROOF_WORKER_TASK_MARKER,)
_LAST_DECISION = {
    "code": "none",
    "marker": "no",
    "trailing_note": "no",
    "system_worker": "no",
}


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


def _user_texts(messages):
    return [
        _message_text(msg.get("content"))
        for msg in messages or []
        if isinstance(msg, dict) and msg.get("role") == "user"
    ]


def _has_marker(text, markers):
    return any(marker in text for marker in markers)


def _marked_user_text(messages):
    """Newest user message that carries a proof marker.

    A later user note with no marker (the clock line appended after the
    real prompt) is skipped, the same way the earlier proof walks back.
    """
    for text in reversed(_user_texts(messages)):
        if _has_marker(text, _PROOF_MARKERS):
            return text
    return ""


def _note_decision(code, messages, system):
    texts = _user_texts(messages)
    marked_any = any(_has_marker(text, _PROOF_MARKERS) for text in texts)
    newest_marked = bool(texts) and _has_marker(texts[-1], _PROOF_MARKERS)
    fields = {
        "code": code,
        "marker": "yes" if marked_any else "no",
        "trailing_note": "yes" if marked_any and not newest_marked else "no",
        "system_worker": "yes" if WORKER_SYSTEM_SNIPPET in (system or "") else "no",
    }
    with _COUNTER_LOCK:
        _LAST_DECISION.clear()
        _LAST_DECISION.update(fields)


def last_decision():
    """Fixed fields from the latest reply decision. No message text."""
    with _COUNTER_LOCK:
        return dict(_LAST_DECISION)


def _search_loaded(calls, results, names):
    """True once ToolSearch has returned for every one of these names."""
    needed = set(names)
    for call in calls:
        if call.get("name") != "ToolSearch" or call.get("id") not in results:
            continue
        got = set((call.get("args") or {}).get("names") or [])
        if needed <= got:
            return True
    return False


def current_turn_messages(messages):
    """Only the newest marked request and its calls; trailing clock notes stay."""
    start = 0
    for index, message in enumerate(messages or []):
        if (isinstance(message, dict) and message.get("role") == "user"
                and _has_marker(_message_text(message.get("content")), _PROOF_MARKERS)):
            start = index
    return (messages or [])[start:]


def offered_names(tools):
    if not isinstance(tools, list):
        return set()
    return {entry["function"]["name"] for entry in tools
            if isinstance(entry, dict) and entry.get("type") == "function"
            and isinstance(entry.get("function"), dict)
            and isinstance(entry["function"].get("name"), str)}


def mcp_call_offered(call_id):
    """Only a boolean escapes; no request, schema or name is logged."""
    with _COUNTER_LOCK:
        return isinstance(call_id, str) and call_id in _OFFERED_MCP_CALLS


def mcp_snapshot():
    with _COUNTER_LOCK:
        return {"requests": _MCP_REQUESTS[0], "not_offered": _MCP_NOT_OFFERED[0]}


def _decide_reply(messages, request_tools=None):
    """Return (tool_name, args) for the next call, or None to finish."""
    system = _system_text(messages)
    messages = current_turn_messages(messages)
    calls = _tool_calls(messages)
    results = _result_ids(messages)
    marked = _marked_user_text(messages)

    def finish(code, value):
        _note_decision(code, messages, system)
        return value

    # Helper child: the worker sentence, and the marked user text is the
    # task rather than a parent-row marker. A parent marker wins, so a
    # system line that merely quotes the sentence cannot swallow it.
    # The task is read from that user message alone, not from a later note.
    if WORKER_SYSTEM_SNIPPET in system and not _has_marker(marked, _PARENT_MARKERS):
        match = re.search(
            re.escape(PROOF_WORKER_TASK_MARKER) + r"\s*(\S+)\s+([\s\S]+)$", marked)
        if not match:
            return finish("finish-worker-no-task", None)
        path, content = match.group(1), match.group(2).strip()
        if _call_with_result(calls, results, lambda c: c["name"] == "write_file" and c["args"].get("path") == path):
            return finish("finish-already-done", None)
        return finish("tool-write-file", ("write_file", {"path": path, "content": content}))

    last_user = marked
    if PROOF_FILE_MARKER in last_user:
        raw = last_user.split(PROOF_FILE_MARKER, 1)[1].strip()
        try:
            name, args = json.loads(raw)
        except (ValueError, TypeError):
            return finish("finish-invalid-file-fixture", None)
        if name not in FILE_TOOLS or not isinstance(args, dict):
            return finish("finish-invalid-file-fixture", None)
        if _call_with_result(calls, results, lambda c: c["name"] == name and c["args"] == args):
            return finish("finish-already-done", None)
        if request_tools is not None and name not in offered_names(request_tools):
            if not _search_loaded(calls, results, (name,)) and "ToolSearch" in offered_names(request_tools):
                return finish("tool-search-file", ("ToolSearch", {"names": [name]}))
            return finish("finish-file-not-offered", None)
        return finish("tool-file", (name, args))

    command_text = last_user
    plain_command = ""
    if PROOF_PLAIN_MARKER in command_text:
        command_text, _, plain_tail = command_text.partition(PROOF_PLAIN_MARKER)
        plain_command = plain_tail.strip()
    match = re.search(re.escape(PROOF_COMMAND_MARKER) + r"\s*([\s\S]+)$", command_text)
    if match:
        command = match.group(1).strip()
        primary = _call_with_result(
            calls, results, lambda c: c["name"] == "bash" and c["args"].get("command") == command)
        if primary is not None and plain_command:
            primary_text = ""
            for msg in messages or []:
                if isinstance(msg, dict) and msg.get("role") == "tool" and msg.get("tool_call_id") == primary.get("id"):
                    primary_text = _message_text(msg.get("content"))
            if ("Command blocked by safety guard" in primary_text
                    and "command substitution" in primary_text
                    and _call_with_result(
                        calls, results,
                        lambda c: c["name"] == "bash"
                        and c["args"].get("command") == plain_command) is None):
                return finish("tool-bash-plain", ("bash", {"command": plain_command}))
        args = {"command": command}
        cwd_match = re.search(re.escape(PROOF_CWD_MARKER) + r"\s*(\S+)", last_user)
        if cwd_match:
            args["cwd"] = cwd_match.group(1)
        if _call_with_result(calls, results,
                             lambda c: c["name"] == "bash" and c["args"].get("command") == command):
            return finish("finish-already-done", None)
        return finish("tool-bash", ("bash", args))

    match = re.search(re.escape(PROOF_COMMAND_BG_MARKER) + r"\s*([\s\S]+)$", last_user)
    if match:
        command = match.group(1).strip()
        # The background START is the event this row drives; its tool result
        # (a session id) may lag, and re-emitting would open a second session
        # for the same command. Key on call existence, not on the result.
        if any(c["name"] == "bash" and c["args"].get("command") == command for c in calls):
            return finish("finish-already-done", None)
        return finish("tool-bash-bg",
                      ("bash", {"command": command, "run_in_background": True}))

    match = re.search(re.escape(PROOF_BROWSE_MARKER) + r"\s*(\S+)", last_user)
    if match:
        url = match.group(1)
        # Hidden tools are loaded on demand. The refusal says to call
        # ToolSearch with the name, then the tool. A real model does that.
        if not _search_loaded(calls, results, ("browser_navigate", "browser_get_text")):
            return finish("tool-search-browser",
                          ("ToolSearch",
                           {"names": ["browser_navigate", "browser_get_text"]}))
        navigated = _call_with_result(
            calls, results, lambda c: c["name"] == "browser_navigate" and c["args"].get("url") == url)
        if navigated is None:
            return finish("tool-browser-navigate", ("browser_navigate", {"url": url}))
        after_navigate = calls[calls.index(navigated) + 1:]
        if _call_with_result(after_navigate, results, lambda c: c["name"] == "browser_get_text") is None:
            return finish("tool-browser-get-text",
                          ("browser_get_text", {"selector": BROWSER_SELECTOR}))
        return finish("finish-already-done", None)

    match = re.search(
        re.escape(PROOF_MCP_MARKER) + r"\s+(\S+)\s+(\S+)\s+(\S+)", last_user)
    if match:
        tool, arg, value = match.group(1), match.group(2), match.group(3)
        if _call_with_result(
                calls, results,
                lambda c: c["name"] == tool and c["args"].get(arg) == value):
            return finish("finish-already-done", None)
        offered = offered_names(request_tools)
        if not _search_loaded(calls, results, (tool,)):
            if request_tools is None or "ToolSearch" in offered:
                return finish("tool-search-mcp", ("ToolSearch", {"names": [tool]}))
        # A returned search is not a grant. The next actual request must offer it.
        if request_tools is not None and tool not in offered:
            with _COUNTER_LOCK:
                _MCP_NOT_OFFERED[0] += 1
            return finish("finish-mcp-not-offered", None)
        return finish("tool-mcp", (tool, {arg: value}))

    match = re.search(
        re.escape(PROOF_SERVE_MARKER) + r"\s+(\S+)\s+([\s\S]+)$", last_user)
    if match:
        serve_path, command = match.group(1), match.group(2).strip()
        if not _search_loaded(calls, results, ("serve_web",)):
            return finish("tool-search-serve", ("ToolSearch", {"names": ["serve_web"]}))
        if _call_with_result(
                calls, results,
                lambda c: c["name"] == "serve_web" and c["args"].get("command") == command):
            return finish("finish-already-done", None)
        return finish("tool-serve",
                      ("serve_web", {"path": serve_path, "command": command}))

    match = re.search(re.escape(PROOF_PREVIEW_MARKER) + r"\s*(\S+)", last_user)
    if match:
        file_path = match.group(1)
        if not _search_loaded(calls, results, ("preview_document",)):
            return finish("tool-search-preview",
                          ("ToolSearch", {"names": ["preview_document"]}))
        if _call_with_result(
                calls, results,
                lambda c: c["name"] == "preview_document" and c["args"].get("file") == file_path):
            return finish("finish-already-done", None)
        return finish("tool-preview", ("preview_document", {"file": file_path}))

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
            return finish("finish-already-done", None)
        return finish("tool-delegate",
                      ("delegate", {"action": "run", "agent_id": "worker",
                                    "label": "proof-2338-helper", "task": task}))

    if PROOF_SELF_CHECK_MARKER in last_user:
        if _call_with_result(calls, results,
                             lambda c: c["name"] == "bash"
                             and c["args"].get("command") == SELF_CHECK_COMMAND):
            return finish("finish-already-done", None)
        return finish("tool-bash", ("bash", {"command": SELF_CHECK_COMMAND}))

    return finish("finish-no-marker", None)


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


def _completion_payload(model, messages, stream, request_tools=None):
    if request_tools is not None and PROOF_MCP_MARKER in _marked_user_text(messages):
        with _COUNTER_LOCK:
            _MCP_REQUESTS[0] += 1
    decided = _decide_reply(messages, request_tools)
    if decided is None:
        message = {"role": "assistant", "content": DONE_TEXT}
        finish = "stop"
    else:
        name, args = decided
        message = {"role": "assistant", "content": "", "tool_calls": _tool_call(name, args)}
        if name.startswith("mcp_") and name in offered_names(request_tools):
            with _COUNTER_LOCK:
                _OFFERED_MCP_CALLS.add(message["tool_calls"][0]["id"])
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
        if proof_page_request(self.path):
            sentence = page_sentence(self.path)
            self._send(200, f"<!doctype html><title>proof2338</title>"
                            f"<p id=\"proof-line\">{sentence}</p>",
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
        request_tools = request.get("tools") or []
        with _COUNTER_LOCK:
            _COUNTER[0] += 1
        if request.get("stream"):
            body = _completion_payload(model, messages, stream=True, request_tools=request_tools)
            self._send(200, body, "text/event-stream")
        else:
            self._send(200, _completion_payload(model, messages, stream=False, request_tools=request_tools),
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
