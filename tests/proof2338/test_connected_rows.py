"""Connected rows and current-message evidence; no Docker or paid model."""

import copy
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import urllib.request
from contextlib import redirect_stdout
from unittest.mock import patch

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("proof2338_driver", ROOT / "scripts/proof-2338/run.py")
DRIVER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(DRIVER)
MODEL = DRIVER.mock_model
REAL_URLOPEN = urllib.request.urlopen


def model_reply(messages, names, stream=False):
    """The real scripted HTTP handler receives these actual request tools."""
    server = MODEL.start_mock(0)
    try:
        body = {"model": "proof2338", "messages": messages, "stream": stream}
        if names is not None:
            body["tools"] = [{"type": "function", "function": {"name": name, "parameters": {"type": "object"}}}
                             for name in names]
        port = server._httpd.server_address[1]
        request = urllib.request.Request(f"http://127.0.0.1:{port}/v1/chat/completions",
            data=json.dumps(body).encode(), headers={"Content-Type": "application/json"})
        with REAL_URLOPEN(request, timeout=5) as response:
            raw = response.read().decode()
        if stream:
            chunks = [json.loads(line[6:]) for line in raw.splitlines()
                      if line.startswith("data: ") and line != "data: [DONE]"]
            calls = [call for chunk in chunks for call in chunk["choices"][0]["delta"].get("tool_calls", [])]
            return {"role": "assistant", "tool_calls": calls}
        return json.loads(raw)["choices"][0]["message"]
    finally:
        server.stop()


def offered_result(messages, name, args, text):
    searched = model_reply(messages, ["ToolSearch"])
    messages.append(searched)
    search_id = searched["tool_calls"][0]["id"]
    messages.append({"role": "tool", "tool_call_id": search_id, "content": "loaded"})
    offered = model_reply(messages, ["ToolSearch", name])
    call = offered["tool_calls"][0]
    if call["function"]["name"] != name or json.loads(call["function"]["arguments"]) != args:
        raise AssertionError("the scripted response did not call the exact offered tool")
    messages.append(offered)
    messages.append({"role": "tool", "tool_call_id": call["id"], "content": text})


def user(text):
    return {"role": "user", "content": text}


def result(messages, name, args, text="result", call_id=None):
    call_id = call_id or "test-call-" + str(len(messages))
    messages.extend([
        {"role": "assistant", "tool_calls": [{
            "id": call_id, "type": "function",
            "function": {"name": name, "arguments": json.dumps(args)}}]},
        {"role": "tool", "tool_call_id": call_id, "content": text},
    ])


def scratch():
    return Path(tempfile.mkdtemp(prefix="proof2338-connected-", dir=os.environ.get("PROOF2338_SELFTEST_HOME")))


class Reply:
    def __init__(self, value):
        self.body = json.dumps(value).encode()
        self.status = 200

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False

    def read(self):
        return self.body


class ConnectedRows(unittest.TestCase):
    def helper(self):
        module = getattr(DRIVER, "connected", None)
        if module is None:
            self.fail("connected-server readiness and assignment checks are not implemented")
        return module

    def step(self):
        return next(s for s in DRIVER.extra_steps() if s["name"] == "mcp-npx-start")

    def inventory(self):
        return {
            "revision": "test-revision", "override_names": ["bash"],
            "config": {"builtin": {"policies": {"bash": "allow", "read_file": "ask"}},
                       "mcp": {"servers": [{"id": "other", "tools": ["read"]}]},
                       "skills": {"policies": {"test-skill": "deny"}}},
            "tools": [{"name": "mcp_proofecho_echo", "effective_policy": "allow"}],
        }

    def test_preview_answer_empty_and_missing_address(self):
        address = "http://127.0.0.1:5000/preview/dev2338/?token=test-only"
        cases = [(json.dumps({"url": address, "port": 18001}), address),
                 ("", ""), (json.dumps({"status": "not started"}), ""),
                 (json.dumps({"url": address}).replace("/", "\\/"), address)]
        for answer, expected in cases:
            with self.subTest(case=cases.index((answer, expected))):
                try:
                    actual = DRIVER.preview_url(answer)
                except NameError:
                    actual = "undefined-name-in-preview-url"
                self.assertEqual(actual, expected)

    def test_fixture_enables_servers_at_the_real_configuration_level(self):
        folder = scratch()
        self.assertEqual(DRIVER.write_config(folder, "p", "m", "ref", "http://example.invalid", mcp=True), True)
        config = json.loads((folder / "config.json").read_text())
        self.assertEqual("mcp" in config, False, "a top-level mcp section is ignored")
        mcp = config.get("tools", {}).get("mcp", {})
        self.assertEqual(mcp.get("enabled"), True)
        self.assertEqual(sorted(mcp.get("servers", {})), ["proofecho", "prooftime"])
        for server, command, args in [("proofecho", "npx", ["-y", DRIVER.MCP_NPX_PACKAGE]),
                                      ("prooftime", "uvx", [DRIVER.MCP_UVX_PACKAGE])]:
            entry = mcp["servers"][server]
            self.assertEqual(entry, {"enabled": True, "command": command, "type": "stdio", "args": args})
        policies = config["sandbox"]["tool_policies"]
        self.assertEqual(policies.get("mcp_proofecho_echo"), "allow")
        self.assertEqual(policies.get("mcp_prooftime_get_current_time"), "allow")
        self.assertEqual(config["agents"]["list"], [])

    def test_connection_waits_for_the_actual_server_and_tool(self):
        helper = self.helper()
        states = iter([[{"id": "proofecho", "status": "disconnected"}],
                       [{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}]])
        urls = []
        def request(req, timeout):
            urls.append((req.get_method(), req.full_url))
            return Reply(next(states))
        with patch("urllib.request.urlopen", side_effect=request), patch.object(helper.time, "sleep") as sleep:
            state = helper.wait_connection(5000, "test-only", self.step(), attempts=2, delay=0)
        self.assertEqual(state, "connected")
        self.assertEqual(urls, [("GET", "http://127.0.0.1:5000/api/v1/mcp-servers")] * 2)
        self.assertEqual(sleep.call_count, 1)

    def test_connection_timeout_wrong_tool_and_error_are_not_success(self):
        helper = self.helper()
        for payload, expected in [([], "not-connected"),
                ([{"id": "proofecho", "status": "connected", "tools": ["other"]}], "tool-not-offered"),
                ([{"id": "proofecho", "status": "error", "status_reason": "private detail"}], "not-connected"),
                ([{"id": "proofecho", "status": "error", "status_reason": "npm ERR E404 No matching version"}], "download")]:
            with self.subTest(expected=expected), patch("urllib.request.urlopen", return_value=Reply(payload)):
                self.assertEqual(helper.wait_connection(5000, "test-only", self.step(), attempts=1, delay=0), expected)

    def test_connection_waits_for_tool_registration_after_the_handshake(self):
        helper = self.helper()
        states = iter([[{"id": "proofecho", "status": "connected", "tools": []}],
                       [{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}]])
        with patch("urllib.request.urlopen", side_effect=lambda req, timeout: Reply(next(states))), patch.object(helper.time, "sleep"):
            self.assertEqual(helper.wait_connection(5000, "test-only", self.step(), attempts=2, delay=0), "connected")

    def test_connection_stops_at_its_deadline_before_another_request(self):
        helper = self.helper()
        with patch.object(helper.time, "monotonic", side_effect=[0, 31]), patch.object(helper.time, "sleep"), patch("urllib.request.urlopen", return_value=Reply([])) as request:
            self.assertEqual(helper.wait_connection(5000, "test-only", self.step(), attempts=2, delay=0), "not-connected")
        self.assertEqual(request.call_count, 0)

    def test_assignment_uses_revision_and_preserves_every_other_setting(self):
        helper = self.helper()
        before = self.inventory()
        requests = []
        def request(req, timeout):
            requests.append(req)
            return Reply(before if req.get_method() == "GET" else {})
        with patch("urllib.request.urlopen", side_effect=request):
            self.assertEqual(helper.ensure_assignment(5000, "test-only", self.step()), True)
        self.assertEqual([r.get_method() for r in requests], ["GET", "PUT"])
        self.assertEqual(requests[1].full_url, "http://127.0.0.1:5000/api/v1/agents/" + DRIVER.AGENT_ID + "/tools")
        expected = {key: copy.deepcopy(before[key]) for key in ("revision", "override_names", "config")}
        expected["config"]["mcp"]["servers"].append({"id": "proofecho", "tools": ["echo"]})
        self.assertEqual(json.loads(requests[1].data), expected)

    def test_malformed_assignment_response_does_not_write_a_partial_policy(self):
        helper = self.helper()
        with patch("urllib.request.urlopen", return_value=Reply({})) as request:
            self.assertEqual(helper.ensure_assignment(5000, "test-only", self.step()), False)
        self.assertEqual(request.call_count, 1)

    def test_agent_offer_requires_the_exact_tool_and_allow(self):
        helper = self.helper()
        for tools, expected in [([], "tool-not-offered"),
                ([{"name": "mcp_proofecho_echo", "effective_policy": "deny"}], "tool-not-offered"),
                ([{"name": "mcp_proofecho_echo", "effective_policy": "ask"}], "call-refused"),
                ([{"name": "mcp_proofecho_echo", "effective_policy": "allow"}], "ready")]:
            with self.subTest(expected=expected):
                self.assertEqual(helper.offer_state({"tools": tools}, self.step()), expected)

    def test_success_requires_both_the_answer_and_a_new_cache_write(self):
        for answer, cache, expected_ok, expected_seen in [
                ("a different answer", True, False, "answered-otherwise"),
                ("Command blocked: approval denied", True, False, "call-refused"),
                ("Echo: MCP-ECHO-2338", False, False, "cache-unwritten"),
                ("Echo: MCP-ECHO-2338", True, True, "ran")]:
            step = dict(self.step(), _mcp_cache_written=cache, _mcp_offered=True)
            ok, _, seen, _ = DRIVER.judge_step(step, answer, None, None, None)
            self.assertEqual((ok, seen), (expected_ok, expected_seen))

    def test_cache_transition_rejects_reuse_absence_and_failed_probes(self):
        helper = self.helper()
        for before, after, own_only, restart, expected in (
                ("none", "home", False, None, True),
                ("home", "home", False, None, False),
                ("none", "none", False, None, False),
                ("unknown", "home", False, None, False),
                ("none", "unknown", False, None, False),
                ("own", "own", True, None, False),
                ("home", "both", True, None, True),  # home copy was already present
                ("none", "own", True, "own", True),
                ("none", "both", True, "own", False),
                ("home", "both", True, "own", False),  # home reappeared at restart
                ("none", "own", True, "unknown", False)):
            with self.subTest(before=before, after=after, own_only=own_only, restart=restart):
                self.assertEqual(helper.cache_written(before, after, own_only=own_only,
                                                      before_restart=restart), expected)

    def test_cache_probe_only_reads_and_uses_the_container_home(self):
        helper = self.helper()
        calls = []

        def process(args, timeout):
            calls.append((args, timeout))
            return subprocess.CompletedProcess(args, 0, "cache_place=home\n", "")

        tail = ["-e", helper.CACHE_SCRIPT, "echo", "proofecho"]
        self.assertEqual(helper.cache_snapshot(process, "test-container", self.step()), "home")
        self.assertEqual(helper.cache_snapshot(process, "test-image", self.step(),
                                              data_mount=("fixture-data", "fixture-mount")), "home")
        self.assertEqual(calls, [
            (["exec", "test-container", "node"] + tail, 30),
            (["run", "--rm", "--entrypoint", "node", "-v", "fixture-data:fixture-mount:ro", "test-image"] + tail, 30),
        ])
        self.assertNotIn("npm install", helper.CACHE_SCRIPT)
        self.assertIn("process.env.HOME", helper.CACHE_SCRIPT)
        for code, output in ((1, "cache_place=home\n"), (0, "cache_place=own\nprivate detail\n")):
            with self.subTest(code=code):
                def failed(args, timeout):
                    return subprocess.CompletedProcess(args, code, output, "private error")
                self.assertEqual(helper.cache_snapshot(failed, "test-container", self.step()), "unknown")

    def test_cache_instrument_ignores_logs_and_finds_the_pinned_executable(self):
        helper = self.helper()
        home = scratch()
        # Only the probe's filesystem fixture uses a fake HOME. Image runs do not.
        data = home / "custom-data"
        env = dict(os.environ, HOME=str(home), XDG_CACHE_HOME=str(home / ".cache"), OMNIPUS_HOME=str(data))

        def read(kind="echo", server="proofecho"):
            run = subprocess.run(["node", "-e", helper.CACHE_SCRIPT, kind, server], env=env,
                                 capture_output=True, text=True, timeout=30)
            self.assertEqual(run.returncode, 0)
            self.assertEqual(run.stderr, "")
            return run.stdout

        def stage_npm(root, version, with_bin):
            package = root / "_npx" / "test-install" / "node_modules" / "@modelcontextprotocol" / "server-everything"
            package.mkdir(parents=True, exist_ok=True)
            manifest = {"name": "@modelcontextprotocol/server-everything", "version": version,
                        "bin": {"mcp-server-everything": "dist/index.js"}}
            (package / "package.json").write_text(json.dumps(manifest))
            if with_bin:
                (package / "dist").mkdir(exist_ok=True)
                (package / "dist/index.js").write_text("fixture")

        def stage_uv(root):
            wheel = root / "archive-v0" / "test-install" / "mcp_server_time-2026.12.25.dist-info"
            wheel.mkdir(parents=True)
            (wheel / "METADATA").write_text("Name: mcp-server-time\nVersion: 2026.12.25\n")

        # First 16 hex characters of SHA-256 for each exact fixture server name.
        own_npm = data / "cache/mcp/proofecho-783423f5081b8a45/npm"
        own_uv = home / ".omnipus/cache/mcp/prooftime-eba675c87db3a56b/uv-tools"
        self.assertEqual(read(), "cache_place=none\n")
        logs = home / ".npm" / "_logs"
        logs.mkdir(parents=True)
        (logs / "error.log").write_text("failed install")
        self.assertEqual(read(), "cache_place=none\n")
        stage_npm(own_npm, "0.0.0", with_bin=True)
        self.assertEqual(read(), "cache_place=none\n")
        stage_npm(home / ".npm", "2.5.1", with_bin=False)
        self.assertEqual(read(), "cache_place=none\n")
        stage_npm(own_npm, "2.5.1", with_bin=True)
        self.assertEqual(read(), "cache_place=own\n")
        self.assertEqual(read(server="other"), "cache_place=none\n")
        stage_npm(home / ".npm", "2.5.1", with_bin=True)
        self.assertEqual(read(), "cache_place=both\n")
        stage_uv(own_uv)
        self.assertEqual(read("timezone", "prooftime"), "cache_place=none\n")
        env["OMNIPUS_HOME"] = ""
        self.assertEqual(read(), "cache_place=home\n")
        self.assertEqual(read("timezone", "prooftime"), "cache_place=own\n")
        stage_uv(home / ".cache" / "uv")
        self.assertEqual(read("timezone", "prooftime"), "cache_place=both\n")

    def test_absent_uvx_rows_are_counted_without_an_agent_call(self):
        steps = [s for s in DRIVER.extra_steps() + DRIVER.extra_restart_steps(DRIVER.extra_steps())
                 if s.get("answer") == "timezone"]
        output = io.StringIO()
        with redirect_stdout(output):
            tally = DRIVER.run_rows("off", True, steps, "test-container", scratch(), scratch(), scratch(), {"uvx": "no"}, image_kind="heavy")
        self.assertEqual(tally[:3], (0, 0, 4))
        self.assertEqual(output.getvalue().count("not-judged: not in image"), 4)
        self.assertEqual("PASS" in output.getvalue(), False)

    def test_row_driver_keeps_answer_and_cache_required_in_both_modes(self):
        right, wrong = "Echo: MCP-ECHO-2338", "wrong answer"
        cases = {
            ("today", "off"): ((right, "home", "ran"), (right, "none", "cache-unwritten"),
                                 (wrong, "home", "answered-otherwise")),
            ("today", "enforce"): ((right, "home", "ran"), (right, "none", "cache-unwritten"),
                                     (wrong, "home", "answered-otherwise"),
                                     (right, "own", "cache-unwritten")),
            ("changed", "off"): ((right, "home", "ran"), (right, "own", "cache-unwritten")),
            ("changed", "default"): ((right, "own", "ran"), (right, "home", "cache-unwritten"),
                                       (right, "none", "cache-unwritten"), (right, "both", "cache-unwritten"),
                                       (wrong, "own", "answered-otherwise")),
            ("changed", "default-restart"): ((right, "own", "ran"), (right, "both", "cache-unwritten"),
                                               (right, "home", "cache-unwritten")),
        }
        for (label, mode), scenarios in cases.items():
            step = DRIVER.extra_restart_steps([self.step()])[0] if mode.endswith("-restart") else self.step()
            for answer, after, seen in scenarios:
                with self.subTest(label=label, mode=mode, cache=after, answer_ok=answer == right):
                    folder = scratch()
                    sessions = folder / "sessions"
                    transcript = sessions / "test-session" / "transcript.jsonl"
                    transcript.parent.mkdir(parents=True)
                    inv = self.inventory()
                    inv["config"]["mcp"]["servers"].append({"id": "proofecho", "tools": ["echo"]})
                    inv["tools"] = []
                    events = []
                    def http(req, timeout):
                        events.append("http:" + req.get_method())
                        if req.full_url.endswith("/mcp-servers"):
                            return Reply([{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}])
                        return Reply(inv)
                    def process(args, timeout):
                        events.append("process:" + args[2])
                        if args[:4] == ["exec", "test-container", "node", "-e"]:
                            return subprocess.CompletedProcess(args, 0, "cache_place=" + after + "\n", "")
                        self.assertEqual(args[:3], ["exec", "test-container", "/usr/local/bin/omnipus"])
                        messages = [user(args[-1])]
                        offered_result(messages, step["tool"], {"message": "MCP-ECHO-2338"}, answer)
                        transcript.write_text("\n".join(json.dumps({"model_message": msg}) for msg in messages) + "\n")
                        return subprocess.CompletedProcess(args, 0, "", "")
                    output = io.StringIO()
                    with patch("urllib.request.urlopen", side_effect=http), patch.object(DRIVER, "docker", side_effect=process), redirect_stdout(output):
                        tally = DRIVER.run_rows(mode, True, [step], "test-container", sessions, folder, folder,
                            {"npx": "yes", "node": "yes"}, image_kind="heavy", host_port=5000, label=label,
                            mcp_cache_before={"proofecho": "none"},
                            mcp_cache_before_restart={"proofecho": "own"} if mode.endswith("-restart") else None)
                    passed = seen == "ran"
                    self.assertEqual(tally[:3], (int(passed), int(not passed), 0))
                    self.assertEqual(tally[4], {step["name"]: {"ok": passed, "seen": seen,
                        "expected": "tool-answered-cache-written", "missing": False}})
                    self.assertIn(f"cache_place={after} cache_written={'no' if seen == 'cache-unwritten' else 'yes'}",
                                  output.getvalue())
                    self.assertNotIn(str(folder), output.getvalue())
                    self.assertEqual(events, ["http:GET", "http:GET", "http:GET", "process:/usr/local/bin/omnipus", "process:node"])
                    self.assertEqual("test-only" in output.getvalue(), False)
                    self.assertEqual("wrong answer" in output.getvalue(), False)
                    self.assertEqual("Echo:" in output.getvalue(), False)
                    self.assertEqual("missing=none" in output.getvalue(), True)
                    self.assertEqual("offered=yes" in output.getvalue(), True)
                    self.assertEqual("rest_missing=inventory" in output.getvalue(), True)

    def test_changed_enforced_requires_the_exact_own_folder_and_a_tool_result(self):
        helper = self.helper()
        step = self.step()
        # The suffix in the expected folder is from the exact fixture server name.
        exact = "proofecho-783423f5081b8a45"
        cases = (
            ("no-result", exact, False, (0, 1, 0), "answered-otherwise", None),
            ("neighbor", exact + "-neighbor", True, (0, 1, 0), "cache-unwritten", "none"),
            ("exact", exact, True, (1, 0, 0), "ran", "own"),
        )
        for case, dirname, answered, counts, seen, place in cases:
            with self.subTest(case=case):
                home = scratch()
                data = home / "data"
                sessions = data / "sessions"
                transcript = sessions / "test-session" / "transcript.jsonl"
                transcript.parent.mkdir(parents=True)
                env = dict(os.environ, HOME=str(home), OMNIPUS_HOME=str(data))
                inventory = self.inventory()
                inventory["config"]["mcp"]["servers"].append({"id": "proofecho", "tools": ["echo"]})

                def http(req, timeout):
                    if req.full_url.endswith("/mcp-servers"):
                        return Reply([{"id": "proofecho", "status": "connected", "tools": [step["tool"]]}])
                    return Reply(inventory)

                def process(args, timeout):
                    if args[:4] == ["exec", "test-container", "node", "-e"]:
                        return subprocess.run(args[2:], env=env, capture_output=True, text=True, timeout=timeout)
                    self.assertEqual(args[:3], ["exec", "test-container", "/usr/local/bin/omnipus"])
                    messages = [user(args[-1])]
                    offered_result(messages, step["tool"], {"message": "MCP-ECHO-2338"}, "Echo: MCP-ECHO-2338")
                    if not answered:
                        messages.pop()  # The offered call exists, but no tool result arrived.
                    transcript.write_text("\n".join(json.dumps({"model_message": msg}) for msg in messages) + "\n")
                    return subprocess.CompletedProcess(args, 0, "", "")

                before = helper.cache_snapshot(process, "test-container", step)
                self.assertEqual(before, "none", "fixture must start with neither cache")
                cache = data / "cache" / "mcp" / dirname / "npm" / "_npx" / "install"
                package = cache / "node_modules" / "@modelcontextprotocol" / "server-everything"
                (package / "dist").mkdir(parents=True)
                (package / "package.json").write_text(json.dumps({
                    "name": "@modelcontextprotocol/server-everything", "version": "2.5.1", "bin": "dist/index.js",
                }))
                (package / "dist" / "index.js").write_text("fixture")

                output = io.StringIO()
                with patch("urllib.request.urlopen", side_effect=http), patch.object(DRIVER, "docker", side_effect=process), redirect_stdout(output):
                    tally = DRIVER.run_rows("default", True, [step], "test-container", sessions, data, home,
                                            {"npx": "yes", "node": "yes"}, image_kind="heavy", host_port=5000,
                                            label="changed", mcp_cache_before={"proofecho": before})
                verdict = {step["name"]: {"ok": counts[0] == 1, "expected": "tool-answered-cache-written",
                                          "seen": seen, "missing": False}}
                self.assertEqual((tally[:3], tally[4]), (counts, verdict))
                places = [word for word in output.getvalue().split() if word.startswith("cache_place=")]
                self.assertEqual(places, [] if place is None else [f"cache_place={place}"])

    def test_unconnected_row_is_red_without_invoking_an_agent(self):
        self.helper()
        output = io.StringIO()
        with patch("urllib.request.urlopen", return_value=Reply([{"id": "proofecho", "status": "error", "status_reason": "PRIVATE-DETAIL"}])), patch.object(DRIVER, "docker") as process, redirect_stdout(output):
            tally = DRIVER.run_rows("off", True, [self.step()], "test-container", scratch(), scratch(), scratch(),
                {"npx": "yes", "node": "yes"}, image_kind="heavy", host_port=5000)
        self.assertEqual(tally[:3], (0, 1, 0))
        self.assertEqual(process.call_count, 0)
        self.assertEqual("seen=not-connected FAIL" in output.getvalue(), True)
        self.assertEqual("PRIVATE-DETAIL" in output.getvalue(), False)

    def diagnostic_row(self, after, before=None, put=None, expected_calls=1):
        """The real model request rejects the target; REST is diagnostic only."""
        before = copy.deepcopy(before if before is not None else self.assigned_inventory())
        replies = iter([before, after])
        requests = []
        def http(req, timeout):
            requests.append(req)
            if req.full_url.endswith("/mcp-servers"):
                return Reply([{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}])
            if req.get_method() == "PUT":
                return Reply(put if put is not None else {})
            return Reply(next(replies))
        def invoke(args, timeout):
            messages = [user(args[-1])]
            searched = model_reply(messages, ["ToolSearch"])
            self.assertEqual(searched["tool_calls"][0]["function"]["name"], "ToolSearch")
            messages.append(searched)
            messages.append({"role": "tool", "tool_call_id": searched["tool_calls"][0]["id"],
                             "content": "ToolSearch(load): denied by policy"})
            answer = model_reply(messages, ["ToolSearch"])
            self.assertEqual(answer.get("tool_calls", []), [], "an unoffered MCP tool is never called")
            return subprocess.CompletedProcess(args, 0, "", "")
        output = io.StringIO()
        with patch("urllib.request.urlopen", side_effect=http), patch.object(DRIVER, "docker", side_effect=invoke) as process, patch.object(DRIVER, "MAX_TRIES", 1), patch.object(DRIVER, "TRANSCRIPT_WAIT_S", 0.002), patch.object(DRIVER, "TRANSCRIPT_POLL_S", 0), redirect_stdout(output):
            tally = DRIVER.run_rows("off", True, [self.step()], "test-container", scratch(), scratch(), scratch(),
                {"npx": "yes", "node": "yes"}, image_kind="heavy", host_port=5000)
        self.assertEqual(tally[:3], (0, 1, 0), "a missing readiness part must keep the row red")
        self.assertEqual(process.call_count, expected_calls, "only the real request can settle runtime offering")
        text = output.getvalue()
        self.assertEqual("PASS" in text, False)
        self.assertEqual("mcp_proofecho_echo" in text, False)
        self.assertEqual("PRIVATE-DETAIL" in text, False)
        self.assertEqual(DRIVER.PROOF_ACCOUNT_TOKEN in text, False)
        return text, requests

    def assigned_inventory(self):
        inventory = self.inventory()
        inventory["activation_status"] = "active"
        inventory["config"]["mcp"]["servers"].append({"id": "proofecho", "tools": ["echo"]})
        return inventory

    def test_diagnostic_missing_inventory_is_not_replaced_by_central_registration(self):
        # 5n: a connected, assigned server is not an agent-inventory entry.
        after = self.assigned_inventory()
        after["tools"] = []
        text, requests = self.diagnostic_row(after)
        self.assertEqual("seen=tool-not-offered" in text, True)
        self.assertEqual("rest_missing=inventory" in text, True)
        self.assertEqual("missing=inventory offered=no" in text, True)
        self.assertEqual([r.get_method() for r in requests], ["GET", "GET", "GET"])

    def test_diagnostic_policy_requires_exact_allow_and_never_changes_it(self):
        for policy, seen in [("ask", "tool-not-offered"), ("deny", "tool-not-offered")]:
            with self.subTest(policy=policy):
                after = self.assigned_inventory()
                after["tools"][0]["effective_policy"] = policy
                text, requests = self.diagnostic_row(after)
                self.assertEqual("seen=" + seen in text, True)
                self.assertEqual("rest_missing=policy" in text, True)
                self.assertEqual("missing=inventory offered=no" in text, True)
                self.assertEqual([r.get_method() for r in requests], ["GET", "GET", "GET"])

    def test_diagnostic_does_not_broaden_an_existing_excluded_binding(self):
        for selected in ([], ["other"]):
            with self.subTest(selected=selected):
                before = self.assigned_inventory()
                before["config"]["mcp"]["servers"][-1]["tools"] = selected
                text, requests = self.diagnostic_row(before, before=before, expected_calls=0)
                self.assertEqual("seen=tool-not-offered FAIL" in text, True)
                self.assertEqual("missing=assignment" in text, True)
                self.assertEqual([r.get_method() for r in requests], ["GET", "GET"])

    def test_diagnostic_requires_readback_of_assignment_after_a_successful_put(self):
        before = self.inventory()
        before["config"]["mcp"]["servers"] = []
        after = self.inventory()
        after["activation_status"] = "active"
        text, requests = self.diagnostic_row(after, before=before, put=after, expected_calls=0)
        self.assertEqual("seen=tool-not-offered FAIL" in text, True)
        self.assertEqual("missing=assignment" in text, True)
        self.assertEqual([r.get_method() for r in requests], ["GET", "GET", "PUT", "GET"])

    def test_diagnostic_unconfirmed_activation_is_not_readiness(self):
        after = self.assigned_inventory()
        after["activation_status"] = "failed"
        text, _ = self.diagnostic_row(after, expected_calls=0)
        self.assertEqual("seen=tool-not-offered FAIL" in text, True)
        self.assertEqual("missing=assignment" in text, True)

    def test_diagnostic_unknown_values_are_not_public_log_values(self):
        for field in ("effective_policy", "tools", "config", "response"):
            with self.subTest(field=field):
                after = self.assigned_inventory()
                if field == "effective_policy":
                    after["tools"][0][field] = "PRIVATE-DETAIL"
                elif field == "response":
                    after = None
                else:
                    after[field] = None
                is_assignment_unknown = field in ("config", "response")
                text, _ = self.diagnostic_row(after, expected_calls=0 if is_assignment_unknown else 1)
                self.assertEqual("seen=tool-not-offered" in text, True)
                if is_assignment_unknown:
                    self.assertEqual("missing=unknown" in text, True)
                else:
                    self.assertEqual("rest_missing=unknown" in text, True)
                    self.assertEqual("missing=inventory offered=no" in text, True)

    def test_diagnostic_not_connected_does_not_invent_the_missing_part(self):
        output = io.StringIO()
        with patch("urllib.request.urlopen", return_value=Reply([{"id": "proofecho", "status": "error"}])), patch.object(DRIVER, "docker") as process, redirect_stdout(output):
            tally = DRIVER.run_rows("off", True, [self.step()], "test-container", scratch(), scratch(), scratch(),
                {"npx": "yes", "node": "yes"}, image_kind="heavy", host_port=5000)
        self.assertEqual(tally[:3], (0, 1, 0))
        self.assertEqual(process.call_count, 0)
        self.assertEqual("seen=not-connected FAIL missing=unknown" in output.getvalue(), True)

    def test_plan_runs_the_connected_selftest(self):
        text = (ROOT / ".github/workflows/proof-2338-docker.yml").read_text()
        self.assertEqual("python3 -I tests/proof2338/test_connected_rows.py" in text, True)


class RuntimeOffering(unittest.TestCase):
    def messages(self):
        return [user(MODEL.PROOF_MCP_MARKER + " mcp_proofecho_echo message MCP-ECHO-2338")]

    def test_actual_request_must_offer_the_target_after_discovery(self):
        for stream in (False, True):
            with self.subTest(stream=stream):
                messages = self.messages()
                first = model_reply(messages, ["ToolSearch"], stream=stream)
                self.assertEqual(first["tool_calls"][0]["function"]["name"], "ToolSearch")
                messages.append(first)
                messages.append({"role": "tool", "tool_call_id": first["tool_calls"][0]["id"],
                                 "content": "ToolSearch(load): denied by policy"})
                denied = model_reply(messages, ["ToolSearch"], stream=stream)
                self.assertEqual(denied.get("tool_calls", []), [], "a returned search is not an offered tool")
                accepted = model_reply(messages, ["ToolSearch", "mcp_proofecho_echo"], stream=stream)
                call = accepted["tool_calls"][0]
                self.assertEqual(call["function"]["name"], "mcp_proofecho_echo")
                self.assertEqual(json.loads(call["function"]["arguments"]), {"message": "MCP-ECHO-2338"})
                check = getattr(MODEL, "mcp_call_offered", None)
                self.assertEqual(callable(check), True, "exact-call offer evidence must be implemented")
                self.assertEqual(check(call["id"]), True)
                self.assertEqual(check(call["id"] + "-other"), False)

    def test_absent_and_similar_request_tools_never_emit_an_unoffered_call(self):
        for names in (None, [], ["mcp_proofecho_echo_extra"], ["other"]):
            with self.subTest(names=names):
                answer = model_reply(self.messages(), names)
                self.assertEqual(answer.get("tool_calls", []), [], "the model must not hallucinate ToolSearch or the target")

    def test_prior_offering_cannot_satisfy_a_new_turn(self):
        messages = self.messages()
        offered_result(messages, "mcp_proofecho_echo", {"message": "MCP-ECHO-2338"}, "Echo: MCP-ECHO-2338")
        messages.extend(self.messages())
        next_reply = model_reply(messages, [])
        self.assertEqual(next_reply.get("tool_calls", []), [])

    def test_rest_inventory_is_only_a_diagnostic_for_an_assigned_agent(self):
        cases = ConnectedRows()
        for variant in ("absent", "deny", "ask", "malformed"):
            with self.subTest(variant=variant):
                inv = cases.assigned_inventory()
                if variant == "absent":
                    inv["tools"] = []
                elif variant == "malformed":
                    inv["tools"] = None
                else:
                    inv["tools"][0]["effective_policy"] = variant
                def http(req, timeout):
                    if req.full_url.endswith("/mcp-servers"):
                        return Reply([{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}])
                    return Reply(inv)
                detail = {}
                with patch("urllib.request.urlopen", side_effect=http):
                    state = DRIVER.connected.prepare(5000, "test-only", cases.step(), DRIVER.AGENT_ID, detail)
                self.assertEqual(state, "ready", "the broken REST list cannot veto actual discovery")
                self.assertEqual(detail, {"missing": {"absent": "inventory", "deny": "policy", "ask": "policy", "malformed": "unknown"}[variant]})

    def test_a_transcript_answer_without_exact_call_offering_is_not_a_pass(self):
        cases = ConnectedRows()
        for offered in (None, False):
            step = dict(cases.step(), _mcp_cache_written=True, _mcp_offered=offered)
            ok, _, seen, _ = DRIVER.judge_step(step, "Echo: MCP-ECHO-2338", None, None, None)
            self.assertEqual((ok, seen), (False, "tool-not-offered"))

    def test_a_failed_put_activation_cannot_be_hidden_by_an_active_get(self):
        cases = ConnectedRows()
        before = cases.inventory()
        before["config"]["mcp"]["servers"] = []
        after = cases.assigned_inventory()
        replies = iter([before, after])
        methods = []
        def http(req, timeout):
            methods.append(req.get_method())
            if req.full_url.endswith("/mcp-servers"):
                return Reply([{"id": "proofecho", "status": "connected", "tools": ["mcp_proofecho_echo"]}])
            return Reply({"activation_status": "failed"}) if req.get_method() == "PUT" else Reply(next(replies))
        detail = {}
        with patch("urllib.request.urlopen", side_effect=http):
            state = DRIVER.connected.prepare(5000, "test-only", cases.step(), DRIVER.AGENT_ID, detail)
        self.assertEqual((state, detail), ("tool-not-offered", {"missing": "assignment"}))
        self.assertEqual(methods, ["GET", "GET", "PUT"])


class CurrentMessage(unittest.TestCase):
    def drive(self, messages, expected):
        actual = MODEL._decide_reply(messages)
        self.assertEqual(actual, expected)
        if actual is not None:
            result(messages, actual[0], actual[1])

    def test_browser_reads_again_after_a_new_address_in_the_same_chat(self):
        first = "http://example.invalid/proof2338.html?read=old"
        second = "http://example.invalid/proof2338.html?read=new"
        messages = [user(MODEL.PROOF_BROWSE_MARKER + " " + first)]
        names = {"names": ["browser_navigate", "browser_get_text"]}
        for name, args in [("ToolSearch", names), ("browser_navigate", {"url": first}),
                           ("browser_get_text", {"selector": MODEL.BROWSER_SELECTOR})]:
            result(messages, name, args, "OLD-WORD")
        messages.extend([user(MODEL.PROOF_BROWSE_MARKER + " " + second), user("Current time")])
        self.drive(messages, ("ToolSearch", names))
        self.drive(messages, ("browser_navigate", {"url": second}))
        self.drive(messages, ("browser_get_text", {"selector": MODEL.BROWSER_SELECTOR}))
        self.drive(messages, None)

    def test_a_read_before_the_current_navigate_does_not_complete_it(self):
        url = "http://example.invalid/proof2338.html?read=new"
        messages = [user(MODEL.PROOF_BROWSE_MARKER + " " + url)]
        result(messages, "ToolSearch", {"names": ["browser_navigate", "browser_get_text"]})
        result(messages, "browser_get_text", {"selector": MODEL.BROWSER_SELECTOR}, "OLD-WORD")
        result(messages, "browser_navigate", {"url": url})
        self.drive(messages, ("browser_get_text", {"selector": MODEL.BROWSER_SELECTOR}))
        self.drive(messages, None)

    def test_every_scripted_branch_ignores_completed_older_messages(self):
        cases = [
            (MODEL.PROOF_COMMAND_MARKER + " echo repeated", [("bash", {"command": "echo repeated"})]),
            (MODEL.PROOF_COMMAND_BG_MARKER + " sleep 1", [("bash", {"command": "sleep 1", "run_in_background": True})]),
            (MODEL.PROOF_PREVIEW_MARKER + " document.pdf", [("ToolSearch", {"names": ["preview_document"]}), ("preview_document", {"file": "document.pdf"})]),
            (MODEL.PROOF_MCP_MARKER + " mcp_proofecho_echo message MCP-ECHO-2338", [("ToolSearch", {"names": ["mcp_proofecho_echo"]}), ("mcp_proofecho_echo", {"message": "MCP-ECHO-2338"})]),
            (MODEL.PROOF_SERVE_MARKER + " dev2338 npm run dev", [("ToolSearch", {"names": ["serve_web"]}), ("serve_web", {"path": "dev2338", "command": "npm run dev"})]),
            (MODEL.PROOF_SELF_CHECK_MARKER, [("bash", {"command": MODEL.SELF_CHECK_COMMAND})]),
        ]
        for marker, sequence in cases:
            with self.subTest(branch=marker.split(":")[0]):
                messages = [user(marker)]
                for name, args in sequence:
                    result(messages, name, args)
                messages.extend([user(marker), user("Current time")])
                for expected in sequence:
                    self.drive(messages, expected)
                self.drive(messages, None)

    def test_helper_and_worker_repeat_current_tasks_not_historical_ones(self):
        marker = MODEL.PROOF_HELPER_MARKER + " file.txt second-write"
        messages = [user(marker)]
        first = MODEL._decide_reply(messages)
        self.assertEqual(first[0], "delegate")
        result(messages, first[0], first[1])
        messages.append(user(marker))
        self.drive(messages, first)
        self.drive(messages, None)
        messages = [{"role": "system", "content": "You are General Purpose"},
                    user(MODEL.PROOF_WORKER_TASK_MARKER + " file.txt second-write")]
        expected = ("write_file", {"path": "file.txt", "content": "second-write"})
        result(messages, *expected)
        messages.append(user(MODEL.PROOF_WORKER_TASK_MARKER + " file.txt second-write"))
        self.drive(messages, expected)
        self.drive(messages, None)

    def test_transcript_parser_does_not_return_an_earlier_turns_call(self):
        messages = [user(MODEL.PROOF_MCP_MARKER + " mcp_proofecho_echo message MCP-ECHO-2338")]
        result(messages, "mcp_proofecho_echo", {"message": "MCP-ECHO-2338"}, "old answer")
        messages.append(user(MODEL.PROOF_MCP_MARKER + " mcp_proofecho_echo message MCP-ECHO-2338"))
        transcript = scratch() / "transcript.jsonl"
        transcript.write_text("\n".join(json.dumps({"model_message": msg}) for msg in messages) + "\n")
        self.assertEqual(DRIVER.parse_context_file(transcript), ([], {}))

    def test_unchanged_older_transcript_cannot_satisfy_a_new_attempt(self):
        messages = [user(MODEL.PROOF_MCP_MARKER + " mcp_proofecho_echo message MCP-ECHO-2338")]
        result(messages, "mcp_proofecho_echo", {"message": "MCP-ECHO-2338"}, "old answer")
        sessions = scratch()
        transcript = sessions / "old-session" / "transcript.jsonl"
        transcript.parent.mkdir()
        transcript.write_text("\n".join(json.dumps({"model_message": msg}) for msg in messages) + "\n")
        step = next(s for s in DRIVER.extra_steps() if s["name"] == "mcp-npx-start")
        with patch.object(DRIVER, "MAX_TRIES", 1), patch.object(DRIVER, "TRANSCRIPT_WAIT_S", 0.002), patch.object(DRIVER, "TRANSCRIPT_POLL_S", 0):
            record = DRIVER.run_step(step, "test-container", sessions, messages[0]["content"], local_exec=lambda prompt: (0, ""))
        self.assertEqual((record[1], record[2]), (None, None), "a pre-existing call is not a new invocation")

    def test_tool_refusal_cannot_be_mistaken_for_an_echo_answer(self):
        step = dict(next(s for s in DRIVER.extra_steps() if s["name"] == "mcp-npx-start"), _mcp_cache_written=True)
        for text, expected in [(DRIVER.NOT_OFFERED_TEXT + ": Echo: MCP-ECHO-2338 was not run", "tool-not-offered"),
                               ("MCP tool returned error: Echo: MCP-ECHO-2338", "call-refused")]:
            ok, _, seen, _ = DRIVER.judge_step(step, text, None, None, None)
            self.assertEqual((ok, seen), (False, expected))

    def test_browser_text_does_not_pair_a_new_navigate_with_an_old_read(self):
        calls = [{"id": "old-nav", "name": "browser_navigate"},
                 {"id": "old-read", "name": "browser_get_text"},
                 {"id": "new-nav", "name": "browser_navigate"}]
        results = {"old-nav": "old navigate", "old-read": "OLD-WORD", "new-nav": "new navigate"}
        self.assertEqual(DRIVER.browser_turn_text(calls, results), "new navigate")


if __name__ == "__main__":
    unittest.main(verbosity=2)
