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
                "args": {"command": "exact", "adr092_kind": "network_preflight", "hosts": ["host.docker.internal"]}}
        self.assertEqual(rows.approval_matches(card, "s", "mia", "exact"), True)
        for key, value in [("session_id", "other"), ("agent_id", "other"), ("tool_name", "other"),
                            ("offered_actions", ["allow_for"]), ("approval_id", "")]:
            changed = dict(card, **{key: value})
            self.assertEqual(rows.approval_matches(changed, "s", "mia", "exact"), False)
        for args in [{"command": "old", "adr092_kind": "network_preflight", "hosts": ["host.docker.internal"]},
                     {"command": "exact", "adr092_kind": "fs_preflight", "hosts": ["host.docker.internal"]}]:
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
                    "args": {"command": args["command"], "adr092_kind": "network_preflight", "hosts": ["127.0.0.1"]}}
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
                    patch.object(rows.port_io, "command", return_value=command), patch.object(rows.port_io, "HOST", "127.0.0.1"):
                self.assertEqual(rows.drive(driver, 1, "unused", home, services, port, "off-control"),
                                 ("connected", True, "network_preflight", "none"))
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
                    approved = label in ("blocked", "reblocked")
                    return (("port-denied" if label in ("blocked", "reblocked", "connected-enabled") else "connected"),
                            approved, "network_preflight" if approved else "none", "none")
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


class ApprovalCards(unittest.TestCase):
    def card(self, kind="network_preflight"):
        return {"type": "tool_approval_required", "session_id": "s", "agent_id": "mia", "tool_name": "bash",
                "approval_id": "a", "offered_actions": ["allow_once", "deny"],
                "args": {"command": "exact", "adr092_kind": kind, "hosts": ["host.docker.internal"]}}

    def test_network_card_with_exact_host_is_accepted(self):
        rows = load("port_rows")
        self.assertEqual(rows.approval_matches(self.card(), "s", "mia", "exact"), True)

    def test_blind_network_card_with_exact_host_is_accepted(self):
        rows = load("port_rows")
        self.assertEqual(rows.approval_matches(self.card("blind_preflight"), "s", "mia", "exact"), True)

    def test_file_only_blind_card_cannot_grant_network(self):
        rows = load("port_rows")
        self.assertEqual(rows.approval_matches(self.card("fs_preflight_blind"), "s", "mia", "exact"), False)

    def test_host_is_required_as_a_list_member_without_url_or_port(self):
        rows = load("port_rows")
        for hosts in (None, [], ["other.invalid"], "host.docker.internal", ["host.docker.internal:5433"],
                      ["http://host.docker.internal:5433/"]):
            with self.subTest(hosts=hosts):
                card = self.card()
                if hosts is None:
                    del card["args"]["hosts"]
                else:
                    card["args"]["hosts"] = hosts
                self.assertEqual(rows.approval_matches(card, "s", "mia", "exact"), False)

    def test_each_network_kind_preserves_the_other_exact_comparisons(self):
        rows = load("port_rows")
        for kind in ("network_preflight", "blind_preflight"):
            for key, value in (("session_id", "wrong"), ("agent_id", "wrong"), ("tool_name", "other"),
                               ("approval_id", ""), ("offered_actions", ["allow_for"]), ("type", "done")):
                with self.subTest(kind=kind, field=key):
                    self.assertEqual(rows.approval_matches(dict(self.card(kind), **{key: value}), "s", "mia", "exact"), False)
            card = self.card(kind)
            card["args"]["command"] = "wrong"
            self.assertEqual(rows.approval_matches(card, "s", "mia", "exact"), False)

    def test_row_reports_only_fixed_card_and_refusal_labels(self):
        rows = load("port_rows")
        scenarios = [("network_preflight", None, None, "network_preflight", "none", True),
                     ("blind_preflight", None, None, "blind_preflight", "none", True),
                     ("fs_preflight_blind", None, None, "other", "kind", False),
                     ("untrusted-card-secret", None, None, "other", "kind", False),
                     ("blind_preflight", "command", "untrusted-command-secret", "blind_preflight", "command", False),
                     ("blind_preflight", "session_id", "untrusted-session-secret", "blind_preflight", "session", False),
                     ("blind_preflight", "agent_id", "untrusted-agent-secret", "blind_preflight", "agent", False),
                     ("blind_preflight", "hosts", [], "blind_preflight", "host", False),
                     (None, None, None, "none", "no-card", False)]
        for kind, field, value, card_kind, refusal, allowed in scenarios:
            with self.subTest(card=card_kind, refusal=refusal):
                card = self.card(kind) if kind else None
                if field in ("command", "hosts"):
                    card["args"][field] = value
                elif field:
                    card[field] = value
                lines, posts = [], []
                class Chat:
                    def __init__(self, *args):
                        pass
                    def __enter__(self):
                        return self
                    def __exit__(self, *args):
                        return False
                    def turn(self, sid, agent, prompt, answer):
                        return answer(card) if card else False
                def api(port, token, method, path, body=None, consent=None):
                    if path == "/api/v1/sessions":
                        return 201, {"id": "s"}
                    posts.append((method, path, body))
                    return 200, {"status": "ok", "action": "allow_once"}
                def run_step(step, container, directory, prompt, local_exec):
                    rc, _ = local_exec(prompt)
                    return 1, {"id": "current"}, "PORT-DENIED", rc, 0, False
                driver = SimpleNamespace(PROOF_ACCOUNT_TOKEN="untrusted-token-secret", AGENT_ID="mia", out=lines.append,
                    _ws_send=None, bash_step=lambda name, command: {"kind": "bash", "command": "exact"},
                    scripted_prompt=lambda *args: "prompt", run_step=run_step)
                with patch.object(rows, "api", side_effect=api), patch.object(rows.port_io, "Chat", Chat):
                    result = rows.drive(driver, 1, "unused", scratch(), SimpleNamespace(count=lambda port: 0), 5433, "blocked")
                seen = "port-denied" if allowed else "call-unverified"
                self.assertEqual(result, (seen, allowed, card_kind, refusal))
                self.assertEqual(posts, [("POST", "/api/v1/tool-approvals/a", {"action": "allow_once"})] if allowed else [])
                states = []
                rows.record(driver, states, "blocked", seen, True, "ready", allowed, card_kind, refusal)
                verdict, reason = ("PASS", "port-denied") if allowed else ("OPEN", "network-not-approved")
                self.assertEqual(lines, [f"port-row name=blocked seen={seen} network_approved={'yes' if allowed else 'no'} "
                                        f"card={card_kind} refusal={refusal} result={verdict} reason={reason}"])
                self.assertNotIn("untrusted", "\n".join(lines))


class OffControlApproval(unittest.TestCase):
    def drive_card(self, label, kind, field=None, value=None):
        rows = load("port_rows")
        card = {"type": "tool_approval_required", "session_id": "s", "agent_id": "agent",
                "tool_name": "bash", "approval_id": "a",
                "offered_actions": ["allow_once", "allow_for", "deny", "cancel"],
                "args": {"command": "exact"}}
        if kind is not None:
            card["args"].update(adr092_kind=kind, note="fixture note")
        if field == "command":
            card["args"][field] = value
        elif field is not None:
            card[field] = value
        posts, hits, lines = [], [], []

        class Chat:
            def __init__(self, *args):
                pass

            def __enter__(self):
                return self

            def __exit__(self, *args):
                return False

            def turn(self, sid, agent, prompt, answer):
                if not answer(card):
                    return False
                hits.append(1)
                return True

        def api(port, token, method, path, body=None):
            if path == "/api/v1/sessions":
                return 201, {"id": "s"}
            posts.append((method, path, body))
            return 200, {"status": "ok", "action": "allow_once"}

        def run_step(step, container, directory, prompt, local_exec):
            rc, _ = local_exec(prompt)
            return 1, {"id": "current"}, "PORT-ANSWER=PORTREADY2338", rc, 0, False

        driver = SimpleNamespace(PROOF_ACCOUNT_TOKEN="fixture", AGENT_ID="agent", out=lines.append,
            _ws_send=None, bash_step=lambda name, command: {"kind": "bash", "command": "exact"},
            scripted_prompt=lambda *args: "prompt", run_step=run_step)
        with patch.object(rows, "api", side_effect=api), patch.object(rows.port_io, "Chat", Chat):
            result = rows.drive(driver, 1, "unused", ROOT, SimpleNamespace(count=lambda port: len(hits)), 5433, label)
        rows.record(driver, [], label, result[0], True, "ready", *result[1:])
        return result, posts, lines

    def test_control_approves_both_non_network_cards_without_claiming_network(self):
        for kind, card in ((None, "ordinary"), ("no_sandbox_ask", "no_sandbox_ask")):
            with self.subTest(card=card):
                result, posts, lines = self.drive_card("off-control", kind)
                self.assertEqual(result, ("connected", False, card, "none"))
                self.assertEqual(posts, [("POST", "/api/v1/tool-approvals/a", {"action": "allow_once"})])
                self.assertEqual(lines, ["port-row name=off-control seen=connected network_approved=no "
                                         f"card={card} refusal=none result=PASS reason=connected"])

    def test_both_non_network_cards_are_refused_in_enforced_rows(self):
        for label in ("blocked", "enabled", "reblocked"):
            for kind, card in ((None, "ordinary"), ("no_sandbox_ask", "no_sandbox_ask")):
                with self.subTest(row=label, card=card):
                    result, posts, _ = self.drive_card(label, kind)
                    self.assertEqual(result, ("call-unverified", False, card, "kind"))
                    self.assertEqual(posts, [])

    def test_control_refuses_mismatched_non_network_cards(self):
        cases = (("command", "wrong", "command"), ("session_id", "wrong", "session"),
                 ("agent_id", "wrong", "agent"), ("offered_actions", ["allow_for"], "kind"),
                 ("tool_name", "other", "kind"), ("approval_id", "", "kind"))
        for kind, card in ((None, "ordinary"), ("no_sandbox_ask", "no_sandbox_ask")):
            for field, value, refusal in cases:
                with self.subTest(card=card, field=field):
                    result, posts, _ = self.drive_card("off-control", kind, field, value)
                    self.assertEqual(result, ("call-unverified", False, card, refusal))
                    self.assertEqual(posts, [])

    def test_control_refuses_other_kinds_and_prints_only_fixed_label(self):
        for kind in ("fs_preflight_blind", "untrusted-kind", ""):
            result, posts, lines = self.drive_card("off-control", kind)
            self.assertEqual(result, ("call-unverified", False, "other", "kind"))
            self.assertEqual(posts, [])
            self.assertEqual(lines, ["port-row name=off-control seen=call-unverified network_approved=no "
                                     "card=other refusal=kind result=FAIL reason=call-unverified"])


class PortWorkflow(unittest.TestCase):
    def handoff(self):
        spec = importlib.util.spec_from_file_location("handoff", Path(__file__).with_name("test_image_handoff.py"))
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def test_manual_ports_only_input_defaults_to_full_run(self):
        workflow = (ROOT / ".github/workflows/proof-2338-docker.yml").read_text()
        inputs = workflow.split("  workflow_dispatch:\n    inputs:\n", 1)[1].split("\npermissions:", 1)[0]
        for name in ("ports_only", "connected_only"):
            with self.subTest(input=name):
                self.assertRegex(inputs, rf"(?m)^      {name}:\n        description: [^\n]+\n"
                                         r"        required: false\n        type: boolean\n        default: false$")

        handoff = self.handoff()
        has_commits = "needs.plan.outputs.has_commits == 'true'"
        not_ports = " && inputs.ports_only != true"
        not_connected = " && inputs.connected_only != true"
        full_only = has_commits + not_ports + not_connected
        jobs = {job: full_only for job in (
            "proof-release-enforce", "proof-release-default", "proof-release-openat2",
            "proof-heavy-enforce", "proof-heavy-default", "proof-host",
        )}
        jobs.update({
            "proof-heavy-build": has_commits + not_ports,
            "proof-heavy-extra": has_commits + not_ports,
            "proof-release-build": has_commits + not_connected,
            "proof-release-ports": has_commits + not_connected,
            "verdict": "always() && " + full_only,
        })
        for job, guard in jobs.items():
            with self.subTest(job=job):
                header = handoff.job_text(job).split("    steps:", 1)[0]
                self.assertEqual([line for line in header.splitlines() if line.startswith("    if: ")],
                                 ["    if: " + guard])
        self.assertIn("    needs: [plan, proof-heavy-build]\n", handoff.job_text("proof-heavy-extra"))
        self.assertIn("    needs: [plan, proof-release-build]\n", handoff.job_text("proof-release-ports"))
        conflict = handoff.named_step("plan", "Reject conflicting proof selections")
        self.assertIn("if: inputs.ports_only == true && inputs.connected_only == true", conflict)
        self.assertIn("exit 1", handoff.shell(conflict))

    def test_ports_only_keeps_strict_exit_and_does_not_claim_full_verdict(self):
        handoff = self.handoff()
        command = handoff.shell(handoff.named_step("proof-release-ports", "Run the proof (scripted model)"))
        self.assertIn('--image-kind release --passes ports', command)
        self.assertIn('rc=${PIPESTATUS[0]}', command)
        self.assertIn('exit "$rc"', command)
        verdict = handoff.shell(handoff.named_step("verdict", "Combine the two results"))
        self.assertEqual(verdict.count("--result "), 7)
        self.assertIn('needs.proof-release-ports.outputs.result_line', verdict)
        self.assertNotIn("ports_only", verdict)
        self.assertNotIn("--combine", command)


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
