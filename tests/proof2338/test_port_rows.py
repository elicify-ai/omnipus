"""Port-row reader and transport checks. No Docker or paid model; scratch is kept."""

import importlib.util
import io
import json
import os
from pathlib import Path
import shlex
import socket
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from unittest.mock import patch
from types import SimpleNamespace

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts/proof-2338"
sys.path.insert(0, str(SCRIPTS))


def load(name):
    path = SCRIPTS / (name + ".py")
    if not path.is_file():
        raise AssertionError("BLOCKED: port-row reader not implemented — required by port measurement brief A–E")
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def scratch():
    return Path(tempfile.mkdtemp(prefix="port-rows-", dir=os.environ.get("PROOF2338_SELFTEST_HOME")))


class PortReader(unittest.TestCase):
    def test_exact_word_and_independent_connection_are_both_required(self):
        rows = load("port_rows")
        cases = [("PORT-ANSWER=PORTREADY2338\n", 1, "connected"),
                 ("PORT-ANSWER=wrong\n", 1, "wrong-answer"),
                 ("PORT-ANSWER=PORTREADY2338-old\n", 1, "wrong-answer"),
                 ("PORT-ANSWER=PORTREADY2338\n", 0, "connection-unverified"),
                 ("echo PORT-ANSWER=PORTREADY2338\n", 1, "answer-missing"),
                 ("", 0, "answer-missing")]
        for text, hits, expected in cases:
            with self.subTest(case=expected, hits=hits):
                self.assertEqual(rows.seen_result(text, hits), expected)

    def test_errors_cannot_pass_even_when_they_quote_the_right_word(self):
        rows = load("port_rows")
        for error, expected in [("SSRF: blocked private IP range", "private-address-refused"),
                                ("Command blocked by safety guard", "command-refused"),
                                ("sandbox policy error", "command-refused"),
                                ("fork/exec: permission denied", "command-refused")]:
            with self.subTest(kind=expected):
                self.assertEqual(rows.seen_result(error + "\nPORT-ANSWER=PORTREADY2338\n", 1), expected)

    def test_only_permission_denial_without_connection_is_port_evidence(self):
        rows = load("port_rows")
        for text, expected in [("PORT-DENIED", "port-denied"), ("PORT-TIMEOUT", "timeout"),
                                ("PORT-CLOSED", "service-closed"), ("PORT-ERROR", "connection-error")]:
            with self.subTest(kind=expected):
                self.assertEqual(rows.seen_result(text + "\n", 0), expected)
                self.assertEqual(rows.seen_result(text + "\n", 1), "conflicting-evidence")

    def test_conflicting_or_failed_command_cannot_supply_a_positive_word(self):
        rows = load("port_rows")
        self.assertEqual(rows.seen_result("PORT-ANSWER=PORTREADY2338\nPORT-DENIED\n", 1), "conflicting-evidence")
        self.assertEqual(rows.seen_result("PORT-ANSWER=PORTREADY2338\n\n[Command exited with code 1]", 1), "command-refused")

    def test_denial_needs_off_control_kernel_and_actual_network_approval(self):
        rows = load("port_rows")
        self.assertEqual(rows.judge("blocked", "port-denied", True, "ready", True), ("PASS", "port-denied"))
        self.assertEqual(rows.judge("blocked", "connected", True, "ready", True), ("FAIL", "connected"))
        for control, capability, approved, reason in [(False, "ready", True, "off-control-red"),
                (True, "kernel-too-old", True, "kernel-too-old"),
                (True, "landlock-unavailable", True, "landlock-unavailable"),
                (True, "ready", False, "network-not-approved")]:
            with self.subTest(reason=reason):
                self.assertEqual(rows.judge("blocked", "port-denied", control, capability, approved), ("OPEN", reason))
        self.assertEqual(rows.judge("blocked", "private-address-refused", True, "ready", True),
                         ("OPEN", "private-address-refused"))

    def test_god_mode_row_observes_either_outcome_but_controls_do_not(self):
        rows = load("port_rows")
        for seen in ("connected", "port-denied"):
            self.assertEqual(rows.judge("enabled", seen, True, "ready", False), ("OBSERVED", seen))
        self.assertEqual(rows.judge("enabled", "answer-missing", True, "ready", False), ("OPEN", "answer-missing"))
        self.assertEqual(rows.judge("web-control", "port-denied", True, "ready", False), ("FAIL", "port-denied"))
        self.assertEqual(rows.judge("off-control", "connected", False, "ready", True), ("PASS", "connected"))
        self.assertEqual(rows.judge("off-control", "wrong-answer", False, "ready", True), ("FAIL", "wrong-answer"))
        self.assertEqual(rows.judge("reblocked", "port-denied", True, "ready", True), ("PASS", "port-denied"))

    def test_kernel_floor_and_landlock_are_independent(self):
        rows = load("port_rows")
        for kernel, abi, expected in [("6.6.99", 6, "kernel-too-old"), ("6.7.0", 4, "ready"),
                ("6.12.0-test", 3, "landlock-unavailable"), ("6.12.0", None, "landlock-unavailable"),
                ("7.0.0", 6, "ready"), ("not-a-version", 6, "kernel-unknown")]:
            with self.subTest(kernel=kernel, abi=abi):
                self.assertEqual(rows.capability(kernel, abi), expected)

    def test_tcp_client_reads_actual_service_and_wrong_word_is_not_a_pass(self):
        rows, wire = load("port_rows"), load("port_io")
        for word, expected in [(b"PORTREADY2338\n", "connected"), (b"different\n", "wrong-answer")]:
            with wire.Services((0,), host="127.0.0.1", word=word) as services:
                port = services.ports[0]
                before = services.count(port)
                command = wire.command(port, "check", executable=sys.executable, host="127.0.0.1")
                run = subprocess.run(shlex.split(command), capture_output=True, text=True, timeout=10)
                self.assertEqual(run.returncode, 0)
                self.assertEqual(run.stderr, "")
                seen = rows.seen_result(run.stdout, services.count(port) - before)
                self.assertEqual(seen, expected)
                verdict = rows.judge("off-control", seen, False, "ready", True)
                self.assertEqual(verdict, ("PASS" if expected == "connected" else "FAIL", expected))

    def test_port_commands_are_explicit_and_never_know_the_answer(self):
        wire = load("port_io")
        command = wire.command(5433, "blocked")
        self.assertIn("http://host.docker.internal:5433/blocked", command)
        self.assertNotIn("PORTREADY2338", command)
        self.assertNotEqual(command, wire.command(5433, "reblocked"))
        self.assertIn(":443/", wire.command(443, "web-control"))

    def test_pending_card_must_be_the_exact_command_and_network_kind(self):
        rows = load("port_rows")
        card = {"type": "tool_approval_required", "session_id": "s", "agent_id": "mia", "tool_name": "bash",
                "approval_id": "a", "offered_actions": ["allow_once", "deny"],
                "args": {"command": "exact", "adr092_kind": "network_preflight"}}
        self.assertEqual(rows.approval_matches(card, "s", "mia", "exact"), True)
        for key, value in [("session_id", "other"), ("agent_id", "other"), ("tool_name", "other"),
                            ("offered_actions", ["allow_for"]), ("approval_id", "")]:
            changed = dict(card, **{key: value})
            self.assertEqual(rows.approval_matches(changed, "s", "mia", "exact"), False)
        for args in [{"command": "old", "adr092_kind": "network_preflight"},
                     {"command": "exact", "adr092_kind": "fs_preflight"}]:
            self.assertEqual(rows.approval_matches(dict(card, args=args), "s", "mia", "exact"), False)

    def test_toggle_uses_password_consent_and_handles_fresh_restart(self):
        rows = load("port_rows")
        calls, states, restarts = [], iter([
            {"enabled": False, "available": False, "supported": True, "persisted": True},
            {"enabled": True, "available": True, "supported": True, "persisted": True}]), []
        class Driver:
            PROOF_ACCOUNT_PASSWORD = "fixture-password-not-for-output"
            PROOF_ACCOUNT_TOKEN = "fixture-token-not-for-output"
            def out(self, line):
                calls.append(("label", line))
            def _api_json(self, port, method, path, body, token):
                calls.append((method, path, body, token))
                return {"status": 200, "token": "single-use-fixture"}
        def api(port, token, method, path, body=None, consent=None):
            calls.append((method, path, body, consent))
            if method == "POST":
                return 200, {"enabled": True, "restart_required": True}
            return 200, next(states)
        with patch.object(rows, "api", side_effect=api):
            self.assertEqual(rows.toggle(Driver(), 1, True, lambda: restarts.append(True) or True), True)
        self.assertEqual(restarts, [True])
        self.assertEqual(calls[0][:3], ("POST", "/api/v1/auth/reauth", {"password": "fixture-password-not-for-output"}))
        self.assertEqual(calls[1], ("POST", "/api/v1/gateway/god-mode", {"enabled": True}, "single-use-fixture"))
        labels = "\n".join(c[1] for c in calls if c[0] == "label")
        self.assertIn("restart_required=yes", labels)
        self.assertIn("active_before_restart=no", labels)
        self.assertNotIn("fixture-password", labels)
        self.assertNotIn("fixture-token", labels)
        self.assertNotIn("single-use-fixture", labels)

    def test_disable_and_bad_consent_never_claim_activation(self):
        rows = load("port_rows")
        class Driver:
            PROOF_ACCOUNT_PASSWORD, PROOF_ACCOUNT_TOKEN = "p", "t"
            def out(self, line):
                return None
            def _api_json(self, *args):
                return {"status": 403, "token": ""}
        with patch.object(rows, "api") as request:
            self.assertEqual(rows.toggle(Driver(), 1, True, lambda: True), False)
            request.assert_not_called()
        class Allowed(Driver):
            def _api_json(self, *args):
                return {"status": 200, "token": "c"}
        for enabled, restart, state, expected in [
                (False, False, {"enabled": False, "persisted": False, "available": True, "supported": True}, True),
                (False, False, {"enabled": True, "persisted": False}, False),
                (True, False, {"enabled": False, "persisted": True}, False),
                (True, True, {"enabled": False, "persisted": True}, False)]:
            with self.subTest(enabled=enabled, restart=restart, expected=expected):
                responses = [(200, {"enabled": enabled, "restart_required": restart}), (200, state)]
                with patch.object(rows, "api", side_effect=responses):
                    self.assertEqual(rows.toggle(Allowed(), 1, enabled, lambda: False), expected)

    def test_toggle_requires_complete_live_readback_not_persisted_intent(self):
        rows = load("port_rows")
        class Driver:
            PROOF_ACCOUNT_PASSWORD, PROOF_ACCOUNT_TOKEN = "p", "t"
            def out(self, line):
                return None
            def _api_json(self, *args):
                return {"status": 200, "token": "c"}
        for state in [{"enabled": True, "persisted": True},
                      {"enabled": True, "persisted": True, "supported": True, "available": False},
                      {"enabled": True, "persisted": True, "supported": False, "available": True}]:
            with self.subTest(state=state):
                with patch.object(rows, "api", side_effect=[(200, {"enabled": True, "restart_required": False}), (200, state)]):
                    self.assertEqual(rows.toggle(Driver(), 1, True, lambda: True), False)

    def test_stdio_fixture_connects_itself_through_ordinary_protocol(self):
        wire = load("port_io")
        path = SCRIPTS / "port_stdio.py"
        self.assertTrue(path.is_file(), "connected TCP stand-in must be implemented")
        with wire.Services((0,), host="127.0.0.1") as services:
            port = services.ports[0]
            requests = [
                {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-03-26"}},
                {"jsonrpc": "2.0", "method": "notifications/initialized"},
                {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
                {"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "probe", "arguments": {"port": str(port)}}}]
            run = subprocess.run([sys.executable, "-I", str(path), "127.0.0.1", str(port)],
                                 input="\n".join(map(json.dumps, requests)) + "\n", text=True, capture_output=True, timeout=10)
            self.assertEqual(run.returncode, 0)
            self.assertEqual(run.stderr, "")
            answers = [json.loads(line) for line in run.stdout.splitlines()]
            self.assertEqual([a["id"] for a in answers], [1, 2, 3])
            self.assertEqual(answers[1]["result"]["tools"][0]["name"], "probe")
            self.assertEqual(answers[2]["result"]["content"], [{"type": "text", "text": "PORT-ANSWER=PORTREADY2338"}])
            self.assertEqual(services.count(port), 1)

    def test_connector_uses_the_existing_binding_and_actual_offer_instrument(self):
        rows, connected = load("port_rows"), load("connected")
        step = rows.connected_step()
        self.assertEqual(connected.server_name(step), "proofport")
        self.assertEqual(connected.remote_name(step), "probe")
        self.assertEqual(step["tool"], "mcp_proofport_probe")
        self.assertEqual(step["value"], "5433")
        model = load("mock_model")
        prompt = "call " + model.PROOF_MCP_MARKER + " mcp_proofport_probe port 5433"
        absent = json.loads(model._completion_payload("proof", [{"role": "user", "content": prompt}], False, []))
        self.assertEqual(absent["choices"][0]["message"].get("tool_calls"), None)
        tools = [{"type": "function", "function": {"name": "mcp_proofport_probe"}}]
        offered = json.loads(model._completion_payload("proof", [{"role": "user", "content": prompt}], False, tools))
        call = offered["choices"][0]["message"]["tool_calls"][0]
        self.assertEqual(model.mcp_call_offered(call["id"]), True)
        self.assertEqual(json.loads(call["function"]["arguments"]), {"port": "5433"})

    def test_fresh_fixture_does_not_pre_authorize_or_pre_enable_god_mode(self):
        rows, driver = load("port_rows"), load("run")
        folder = scratch()
        args = (folder, "p", "m", "ref", "http://example.invalid")
        self.assertEqual(rows.configure(driver, *args), True)
        config = json.loads((folder / "config.json").read_text())
        self.assertEqual(config["sandbox"]["tool_policies"]["bash"], "ask")
        self.assertEqual(config["sandbox"]["auto_approve"], True)
        self.assertNotIn("god_mode", config["sandbox"])
        self.assertNotIn("god_mode_allowed", config["sandbox"])
        self.assertNotIn("mode", config["sandbox"])
        server = config["tools"]["mcp"]["servers"]["proofport"]
        self.assertEqual(server["type"], "stdio")
        self.assertEqual(server["command"], "/usr/local/share/omnipus/documents/bin/python3")
        self.assertEqual(server["args"], ["-I", "/root/.omnipus/port_stdio.py"])

    def test_row_driver_uses_current_real_model_call_and_service_receipt(self):
        rows, driver, wire = load("port_rows"), load("run"), load("port_io")
        home = scratch()
        session_dir = home / "sessions" / "s"
        session_dir.mkdir(parents=True)
        transcript = session_dir / "transcript.jsonl"
        # Only the gateway socket/API is replaced: decision, subprocess, TCP
        # fixture, transcript parser, call selector and reader remain real.
        class Chat:
            def __init__(self, *args):
                pass
            def __enter__(self):
                return self
            def __exit__(self, *args):
                return False
            def turn(self, sid, agent, prompt, answer):
                message = {"role": "user", "content": prompt}
                name, args = driver.mock_model._decide_reply([message])
                card = {"type": "tool_approval_required", "session_id": sid, "agent_id": agent,
                    "tool_name": name, "approval_id": "a", "offered_actions": ["allow_once"],
                    "args": {"command": args["command"], "adr092_kind": "network_preflight"}}
                if not answer(card):
                    return False
                result = subprocess.run(shlex.split(args["command"]), capture_output=True, text=True, timeout=10)
                records = [message, {"role": "assistant", "tool_calls": [{"id": "current", "type": "function",
                    "function": {"name": name, "arguments": json.dumps(args)}}]},
                    {"role": "tool", "tool_call_id": "current", "content": result.stdout}]
                transcript.write_text("\n".join(json.dumps({"model_message": m}) for m in records) + "\n")
                return result.returncode == 0
        def api(port, token, method, path, body=None, consent=None):
            if path == "/api/v1/sessions":
                return 201, {"id": "s"}
            self.assertEqual((method, path, body), ("POST", "/api/v1/tool-approvals/a", {"action": "allow_once"}))
            return 200, {"status": "ok", "action": "allow_once"}
        with wire.Services((0,), host="127.0.0.1") as services:
            port = services.ports[0]
            command = wire.command(port, "off-control", sys.executable, "127.0.0.1")
            # A pre-existing success is not a new successful call.
            transcript.write_text(json.dumps({"model_message": {"role": "assistant", "tool_calls": [{
                "id": "old", "function": {"name": "bash", "arguments": json.dumps({"command": command})}}]}}) + "\n")
            with patch.object(rows, "api", side_effect=api), patch.object(rows.port_io, "Chat", Chat), \
                    patch.object(rows.port_io, "command", return_value=command):
                self.assertEqual(rows.drive(driver, 1, "unused", home, services, port, "off-control"), ("connected", True))
            self.assertEqual(services.count(port), 1)

    def test_campaign_ends_with_disable_and_fresh_denial_or_stays_open(self):
        rows = load("port_rows")
        for last_mode, expected in [(True, ["PASS", "OBSERVED", "PASS", "PASS", "OBSERVED", "PASS"]),
                                    (False, ["PASS", "OBSERVED", "PASS", "PASS", "OBSERVED", "OPEN"])]:
            with self.subTest(last_mode=last_mode):
                labels, turns, toggles, results = [], [], [], []
                class Driver:
                    PROOF_ACCOUNT_TOKEN = "fixture"
                    def out(self, line):
                        labels.append(line)
                    def fetch_sandbox_status(self, *args):
                        return {"abi_version": 6, "mode": "enforce", "kernel_sandbox_active": True}
                def drive(driver, port, container, data, services, target, label, mcp=False):
                    turns.append((label, target, mcp))
                    return ("port-denied" if label in ("blocked", "reblocked", "connected-enabled") else "connected"), label in ("blocked", "reblocked")
                def toggle(driver, port, enabled, restart):
                    toggles.append(enabled)
                    return True
                with patch.object(rows, "fresh_state", return_value=True), patch.object(rows, "toggle", side_effect=toggle), \
                        patch.object(rows, "drive", side_effect=drive), patch.object(rows, "mode_matches", side_effect=[True, last_mode]), \
                        patch.object(rows.os, "uname", return_value=SimpleNamespace(release="6.12.0")):
                    rows.enforced(Driver(), (1, "on", scratch()), (2, "off", scratch()), object(), True, results)
                self.assertEqual(results, expected)
                self.assertEqual(toggles, [True, False])
                names = [name for name, port, mcp in turns]
                self.assertEqual(names[:5], ["blocked", "enabled", "web-control", "connected-off", "connected-enabled"])
                self.assertEqual(turns[2], ("web-control", 443, False))
                self.assertEqual(turns[3:], [("connected-off", 5433, True), ("connected-enabled", 5433, True)]
                                 + ([("reblocked", 5433, False)] if last_mode else []))
                self.assertEqual(sum(line.startswith("ports-capability ") for line in labels), 1)

    def test_websocket_transport_reads_buffered_frames_and_approvals(self):
        import socketserver
        import threading
        wire = load("port_io")
        captured = []
        def frame(value):
            body = json.dumps(value).encode()
            return bytes([0x81, len(body)]) + body if len(body) < 126 else bytes([0x81, 126]) + len(body).to_bytes(2, "big") + body
        def client(sock):
            def take(size):
                value = b""
                while len(value) < size:
                    chunk = sock.recv(size - len(value))
                    if not chunk:
                        raise OSError("client closed")
                    value += chunk
                return value
            head = take(2)
            size = head[1] & 127
            if size == 126:
                size = int.from_bytes(take(2), "big")
            elif size == 127:
                size = int.from_bytes(take(8), "big")
            mask, body = take(4), take(size)
            return json.loads(bytes(v ^ mask[i % 4] for i, v in enumerate(body)))
        class Handler(socketserver.BaseRequestHandler):
            def handle(self):
                self.request.settimeout(5)
                try:
                    request = b""
                    while b"\r\n\r\n" not in request:
                        request += self.request.recv(4096)
                    self.request.sendall(b"HTTP/1.1 101 Switching Protocols\r\n\r\n" + frame({"type": "session_state"}))
                    captured.append(client(self.request))
                    captured.append(client(self.request))
                    self.request.sendall(frame({"type": "tool_approval_required", "session_id": "s", "approval_id": "a"})
                                         + frame({"type": "done", "session_id": "s"}))
                except (OSError, ValueError):
                    captured.append({"error": "transport"})
        server = socketserver.TCPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            driver = load("run")
            answers = []
            with wire.Chat(server.server_address[1], "fixture-token", driver._ws_send) as chat:
                self.assertEqual(chat.turn("s", "mia", "a real marked prompt", lambda card: answers.append(card) or True), True)
            self.assertEqual(captured, [{"type": "auth", "token": "fixture-token"},
                {"type": "message", "session_id": "s", "agent_id": "mia", "content": "a real marked prompt",
                 "origin": {"kind": "chat", "session_id": "s"}}])
            self.assertEqual(answers, [{"type": "tool_approval_required", "session_id": "s", "approval_id": "a"}])
        finally:
            server.shutdown()
            server.server_close()
            thread.join()

    def test_hosted_wiring_has_an_isolated_explicit_mode_job_and_aggregation(self):
        workflow = (ROOT / ".github/workflows/proof-2338-docker.yml").read_text()
        self.assertIn("  proof-release-ports:", workflow)
        self.assertIn('--image-kind release --passes ports', workflow)
        self.assertIn('needs.proof-release-ports.outputs.result_line', workflow)
        self.assertIn('python3 -I tests/proof2338/test_port_rows.py', workflow)
        driver = (SCRIPTS / "run.py").read_text()
        self.assertIn('"ports"', driver)
        self.assertIn('port_rows.run(', driver)


if __name__ == "__main__":
    if "--reader-case" in sys.argv:
        mode = sys.argv[sys.argv.index("--reader-case") + 1]
        rows = load("port_rows")
        word = "PORTREADY2338" if mode == "right" else "different"
        seen = rows.seen_result("PORT-ANSWER=" + word + "\n", 1)
        verdict, reason = rows.judge("off-control", seen, False, "ready", True)
        if verdict != "PASS":
            print("READER FAIL reason=" + reason)
            sys.exit(1)
        print("READER PASS reason=" + reason)
    else:
        unittest.main()
