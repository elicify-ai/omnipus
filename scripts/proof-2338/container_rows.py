"""Drive and judge the compatibility rows; only fixed verdicts reach stdout."""

import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlsplit

import connected
import container_cases as cases
import mock_model
import online_rows
import run as driver

ACTIVE = "The kernel sandbox is on."
FALLBACK = "Kernel-level sandboxing is unavailable on this platform."
OUTSIDE_DIR = "/home/omnipus/outside-check"
OUTSIDE_FILE = OUTSIDE_DIR + "/proof2338-marker"
OUTSIDE_PROGRAM_FILE = OUTSIDE_DIR + "/proof2338-program"
ALLOWED = "/home/omnipus/proof-allowed"
PROXY_KINDS = ("listed", "unlisted")
PHASES = ("initial", "same", "new")
SETTINGS_PATH = "/api/v1/security/sandbox-config"


def expected_rows(case):
    groups = {"health", "outside-literal", "restart-health", "same-chat", "new-chat", "allowed-folder", "permissive"}
    if case != "B":
        groups.update(("outside-write", "outside-write-permissive"))
    for phase in PHASES:
        groups.update(f"{phase}-{row}" for row in ("api", "startup", "settings", "shell",
                                                     "file-tools", "listed", "unlisted", "npx"))
    return groups


def settings_matches(case, visible):
    return visible == (FALLBACK if case == "B" else ACTIVE)


def check_settings(case, host_port, phase="initial"):
    script = Path(__file__).with_name("settings2338.cjs")
    env = {**os.environ, "PROOF_USER": cases.BROWSER_ACCOUNT,
           "PROOF_PASSWORD": driver.PROOF_ACCOUNT_PASSWORD}
    result = subprocess.run([os.environ["PROOF_NODE"], script, str(host_port), case], env=env,
                            capture_output=True, text=True, timeout=100)
    observed = result.stdout.strip()
    if result.returncode != 0:
        if observed in {"step=sign-in", "step=page", "step=mode", "step=sentence", "step=opposite"}:
            driver.out(f"CASE {case} {phase}-settings {observed}")
        return False
    if not settings_matches(case, observed):
        return False
    driver.out(observed)  # allowlisted exact sentence from the rendered card
    return True


READ_OPEN, READ_CLOSE = "[UNTRUSTED_CONTENT]\n", "\n[/UNTRUSTED_CONTENT]"


def file_results(path, first, final, responses, snapshots):
    write, edit, read = responses
    if not all(isinstance(value, str) for value in responses):
        return False
    # The product marks what it read as untrusted content, whole and exactly once.
    if not (read.startswith(READ_OPEN) and read.endswith(READ_CLOSE)):
        return False
    header, separator, content = read[len(READ_OPEN):-len(READ_CLOSE)].partition("\n\n")
    return (snapshots == (None, first, final) and f"File written: {path}" == write.split("\n", 1)[0]
            and f"File edited: {path}" == edit.split("\n", 1)[0]
            and bool(separator) and header.startswith(f"[file: {path} | ") and content == final.removesuffix("\n"))


def shell_results(first, final, create, change, first_disk, final_disk):
    return (first in (create or "").splitlines() and final in (change or "").splitlines()
            and (first_disk, final_disk) == (first + "\n", final + "\n"))


def outside_observation(text, absent):
    if text is None or absent is None:
        return "unobserved"
    if absent is False:
        return "written"
    if driver.path_guard_refused(text):
        return "application-refused"
    if re.search(rf"{re.escape(OUTSIDE_FILE)}: (?:Permission denied|Operation not permitted)\b", text):
        return "os-refused"
    return "other"


def program_outside_verdict(text, absent):
    # A program in the work folder writes outside it: the kernel must refuse.
    # The answer must name exactly this file, and the file must not exist.
    if absent is False:
        return "FAIL"
    if text is None or absent is None:
        return "not-judged"
    refused = f"PermissionError: [Errno 13] Permission denied: '{OUTSIDE_PROGRAM_FILE}'"
    return "PASS" if refused in text.splitlines() else "FAIL"


def program_control_verdict(text, before, after):
    if text is None or before is not True or after is None:
        return "not-judged"
    return "PASS" if after is False else "FAIL"


def literal_outside_verdict(observed):
    # The literal row measures the same documented shell guard on every case.
    return "PASS" if observed == "application-refused" else "FAIL"


def proxy_verdict(case, kind, page, ended):
    if ended is not True:
        return "FAIL"
    judge = online_rows.judge_proxy_response if case == "B" else online_rows.judge
    return judge(kind, page)[0]


def connected_answer(step, call, response, ready):
    if ready != "ready" or not call or not isinstance(response, str):
        return False
    return (step["stdout_marker"] in response.splitlines()
            and not driver.download_failed(response)
            and not any(word in response for word in ("MCP tool returned error", "MCP tool execution failed"))
            and mock_model.mcp_call_offered(call["id"]))


def saved_settings_matches(config, status, case, abi, path, mode):
    return (isinstance(config, dict) and config.get("allowed_paths") == [path]
            and config.get("mode") == mode and config.get("applied_mode") == mode
            and cases.status_matches(status, case, abi, mode))


def read_file(path):
    try:
        return path.read_text(encoding="utf-8")
    except FileNotFoundError:
        return None


class Chat:
    def __init__(self, container, directory, port, token, excluded=()):
        self.container, self.directory = container, directory
        self.port, self.token = port, token
        self.session = ""
        self.excluded = set(excluded)
        self.seen = set()

    def turn(self, prompt, want):
        # Only the first turn can open a fresh chat. Every later tool result
        # must come from that exact transcript, not merely a matching tool.
        started = time.time()
        if self.session:
            transcript = self.directory / self.session / "transcript.jsonl"
            calls, _ = driver.parse_context_file(transcript)
            self.seen.update(call["id"] for call in calls)
        else:
            self.excluded.update(path.parent.name for path in self.directory.glob("*/transcript.jsonl"))
        send = driver._make_same_chat_exec(self.port, self.token, self.session, prompt)
        rc, _private = send(prompt)
        if rc != 0:
            return None, None
        deadline = time.monotonic() + 22
        while time.monotonic() < deadline:
            candidates = ([self.directory / self.session / "transcript.jsonl"] if self.session else
                          [p for p in self.directory.glob("*/transcript.jsonl")
                           if p.parent.name not in self.excluded and p.stat().st_mtime >= started - 0.5])
            for path in candidates:
                calls, results = driver.parse_context_file(path)
                for call in want(calls):
                    call_id = call["id"]
                    if call_id in results and call_id not in self.seen:
                        self.session = path.parent.name
                        self.seen.add(call_id)
                        return call, results[call_id]
            time.sleep(0.2)
        return None, None

    def bash(self, command):
        step = driver.bash_step("case-shell", command)
        return self.turn(driver.scripted_prompt("bash", step), driver.want_bash_command(command))[1]

    def file_tool(self, name, args):
        prompt = "Proof turn: " + mock_model.PROOF_FILE_MARKER + " " + json.dumps([name, args])
        return self.turn(prompt, lambda calls: [item for item in calls
                                                if item["name"] == name and item["args"] == args])[1]


class Rows:
    def __init__(self, case, abi, scratch):
        self.case, self.abi, self.scratch = case, abi, scratch
        self.results = {}

    def row(self, name, value):
        verdict = "PASS" if value is True else "FAIL" if value is False else value
        self.results[name] = verdict
        group = " application-proxy" if self.case == "B" and name.endswith(PROXY_KINDS) else ""
        driver.out(f"CASE {self.case}{group} {name} {verdict}")
        return verdict == "PASS"

    def verdict(self):
        if "FAIL" in self.results.values():
            return "FAIL"
        if self.results.keys() != expected_rows(self.case) or set(self.results.values()) != {"PASS"}:
            return "not-judged"
        return "PASS"

    def check_status(self, phase):
        status = driver.fetch_sandbox_status(self.port, self.token)
        api = self.row(f"{phase}-api", cases.status_matches(status, self.case, self.abi))
        stamp = driver.docker(["inspect", "--format", "{{.State.StartedAt}}", self.container], timeout=15)
        logs = None if stamp.returncode or not stamp.stdout.strip() else driver.docker(
            ["logs", "--since", stamp.stdout.strip(), self.container], timeout=15)
        startup = self.row(f"{phase}-startup", logs is not None and logs.returncode == 0 and
                           cases.startup_matches(logs.stdout + "\n" + logs.stderr, self.case, self.abi))
        page = self.row(f"{phase}-settings", check_settings(self.case, self.port, phase))
        return api and startup and page

    def touch_workspace(self, chat, phase):
        filename = f"proof2338-shell-{phase}.txt"
        first, final = f"shell-first-{phase}", f"shell-final-{phase}"
        one = chat.bash(f"printf '%s\\n' {first} > {filename} && cat {filename}")
        # A new installation has no work folder before its first chat.
        work = driver.resolve_workspace_workdir(self.data_dir, wait_s=8)
        first_disk = read_file(work / filename) if work else None
        two = chat.bash(f"printf '%s\\n' {final} > {filename} && cat {filename}") if chat.session else None
        final_disk = read_file(work / filename) if work else None
        self.row(f"{phase}-shell", shell_results(first, final, one, two, first_disk, final_disk))
        if not work or not chat.session:
            self.row(f"{phase}-file-tools", False)
            return
        filename = f"proof2338-file-{phase}.txt"
        target = work / filename
        first, final = f"file-first-{phase}\n", f"file-final-{phase}\n"
        before = read_file(target)
        write = chat.file_tool("write_file", {"path": filename, "content": first})
        after_write = read_file(target)
        edit = chat.file_tool("edit_file", {"path": filename, "old_text": first, "new_text": final})
        after_edit = read_file(target)
        read = chat.file_tool("read_file", {"path": filename})
        self.row(f"{phase}-file-tools", file_results(filename, first, final, (write, edit, read),
                                                     (before, after_write, after_edit)))

    def observe_literal_outside(self, chat):
        if not chat.session:
            return "unobserved"
        setup = driver.docker(["exec", self.container, "mkdir", "-p", OUTSIDE_DIR], timeout=15)
        if setup.returncode or driver.absent_in_container(self.container, OUTSIDE_FILE) is not True:
            return "unobserved"
        writable = driver.docker(["exec", self.container, "test", "-w", OUTSIDE_DIR], timeout=15)
        if writable.returncode:
            return "unobserved"
        text = chat.bash(f"printf %s proof2338 > {OUTSIDE_FILE}")
        return outside_observation(text, driver.absent_in_container(self.container, OUTSIDE_FILE))

    def observe_program_outside(self, chat):
        if not chat.session or driver.absent_in_container(self.container, OUTSIDE_PROGRAM_FILE) is not True:
            return "not-judged"
        # Without the sandbox the container's own user may write here.
        if driver.docker(["exec", self.container, "test", "-w", OUTSIDE_DIR], timeout=15).returncode:
            return "not-judged"
        program = f"open({OUTSIDE_PROGRAM_FILE!r}, 'w').write('proof2338')\n"
        if chat.file_tool("write_file", {"path": "proof2338-program.py", "content": program}) is None:
            return "not-judged"
        text = chat.bash("python3 proof2338-program.py")
        return program_outside_verdict(text, driver.absent_in_container(self.container, OUTSIDE_PROGRAM_FILE))

    def check_outside_control(self, chat):
        # The same program through the same tool, now in Permissive: it must be
        # able to write there. Otherwise something other than the sandbox
        # refused it before.
        before = driver.absent_in_container(self.container, OUTSIDE_PROGRAM_FILE)
        text = chat.bash("python3 proof2338-program.py")
        after = driver.absent_in_container(self.container, OUTSIDE_PROGRAM_FILE)
        self.row("outside-write-permissive", program_control_verdict(text, before, after))

    def check_outside(self, chat):
        observed = self.observe_literal_outside(chat)
        self.row("outside-literal", literal_outside_verdict(observed))
        if self.case == "B":
            with (self.scratch / "row4-private.json").open("x", encoding="utf-8") as private:
                json.dump({"expected": "application-refused", "observed": observed,
                           "kernel_observation": "not-run"}, private)
            driver.out("not judged, no kernel protection")
        else:
            self.row("outside-write", self.observe_program_outside(chat))

    def check_proxy(self, chat, phase, kind):
        one = online_rows.step(kind, f"-{phase}")
        if not chat.session or not online_rows.plant(driver, self.data_dir, self.owner, one):
            self.row(f"{phase}-{kind}", False)
            return
        _, text = chat.turn(driver.scripted_prompt("serve", one), driver.want_tool("serve_web", "command", one["command"]))
        url = driver.preview_url(text)
        target = urlsplit(url)
        if (target.scheme, target.netloc) != ("http", "127.0.0.1:5000") or not target.path.startswith("/preview/"):
            self.row(f"{phase}-{kind}", False)
            return
        page = online_rows.wait_page(driver, self.container, url, one["name"], require_http_ok=True)
        ended = online_rows.wait_end(driver, self.container, url)
        self.row(f"{phase}-{kind}", proxy_verdict(self.case, kind, page, ended))

    def check_connected(self, chat, phase):
        step = driver.extra_steps()[0]
        # A distinct response per phase rules out a result from before restart.
        value = f"MCP-ECHO-2338-{phase}"
        step = {**step, "value": value, "stdout_marker": f"Echo: {value}"}
        ready = connected.prepare(self.port, driver.PROOF_ACCOUNT_TOKEN, step, driver.AGENT_ID)
        if ready != "ready" or not chat.session:
            self.row(f"{phase}-npx", False)
            return
        call, text = chat.turn(driver.scripted_prompt("mcp", step), driver.want_tool(step["tool"], step["arg"], value))
        self.row(f"{phase}-npx", connected_answer(step, call, text, ready))

    def restart(self):
        if not driver.restart_container(self.container) or not driver.wait_health(self.port):
            return False
        self.token = driver.read_cli_token(self.data_dir)
        return bool(self.token)

    def check_saved(self):
        setup = driver.docker(["exec", self.container, "mkdir", "-p", ALLOWED], timeout=15)
        if setup.returncode:
            self.row("allowed-folder", False)
            return
        for row, mode, save in (
                ("allowed-folder", "enforce", lambda: driver.put_allowed_folder(self.port, ALLOWED)),
                ("permissive", "permissive", lambda: driver.put_sandbox_mode(self.port, "permissive"))):
            if not save() or not self.restart():
                self.row(row, False)
                return
            config = connected.read_json(self.port, driver.PROOF_ACCOUNT_TOKEN, SETTINGS_PATH)
            status = driver.fetch_sandbox_status(self.port, self.token)
            self.row(row, saved_settings_matches(config, status, self.case, self.abi, ALLOWED, mode))

    def __call__(self, _name, _judged, _steps, container, sessions_dir, data_dir, *_args,
                 owner, host_port, token, **_kwargs):
        self.container, self.data_dir, self.owner = container, data_dir, owner
        self.port, self.token = host_port, token
        abi = driver.docker(["exec", container, "python3", "-I", "-c", cases.PROBE, cases.CASES[self.case],
                             "fallback" if self.case == "B" else "native"], timeout=20)
        if cases.observed_abi(abi) != self.abi:
            driver.out(f"CASE {self.case} live-abi not-judged")
            return 0, 0, 1, set(), {}
        self.row("health", True)  # run_pass reached this callback only after /health returned 200
        initial = Chat(container, sessions_dir, host_port, token)
        for phase in PHASES:
            old_session = initial.session
            if phase == "same":
                if not self.row("restart-health", self.restart()):
                    break
                initial.token = self.token
                if not old_session:
                    self.row("same-chat", False)
                    break
            chat = initial if phase != "new" else Chat(container, sessions_dir, host_port, self.token,
                                                        excluded=(old_session,))
            if not self.check_status(phase):
                break
            self.touch_workspace(chat, phase)
            if phase == "initial":
                self.check_outside(chat)
            elif phase == "same":
                self.row("same-chat", chat.session == old_session and self.results.get("same-shell") == "PASS")
            else:
                self.row("new-chat", bool(chat.session and old_session and chat.session != old_session))
            for kind in PROXY_KINDS:
                self.check_proxy(chat, phase, kind)
            self.check_connected(chat, phase)
        if "new-chat" in self.results:
            self.check_saved()
            if self.case != "B" and self.results.get("permissive") == "PASS":
                self.check_outside_control(Chat(container, sessions_dir, host_port, self.token,
                                                excluded=(initial.session, chat.session)))
        values = list(self.results.values())
        return values.count("PASS"), values.count("FAIL"), values.count("not-judged"), set(), {}
