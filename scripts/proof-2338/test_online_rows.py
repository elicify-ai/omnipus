"""The rows for development servers that go online. No Docker and no internet:
the real row program runs under Node against a small local proxy, and run.py's
real run_pass runs with its container calls replaced."""

from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import urllib.request

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import online_rows
import run as driver

WORKFLOW = HERE.parents[1] / ".github/workflows/proof-2338-online.yml"
ALL = ["dev-online-listed", "dev-online-install", "dev-online-unlisted",
       "dev-online-listed-r2", "dev-online-install-r2", "dev-online-unlisted-r2"]
PASSED = {name: ("PASS", "x") for name in ALL}
CLOSED = {name: ("FAIL", "proxy-port-denied") for name in ALL}

# Loaded before the row program. It answers the way the kernel does for a
# confined program: the control port is refused, and the proxy's port too when
# the test asks for that.
CONFINED = """
const net = require('net');
const refusal = () => Object.assign(new Error('refused'), { code: 'EACCES' });
const listen = net.Server.prototype.listen;
net.Server.prototype.listen = function (port, ...rest) {
  if (port !== %d) return listen.call(this, port, ...rest);
  process.nextTick(() => this.emit('error', refusal()));
  return this;
};
if (process.env.CLOSED_PROXY) {
  net.connect = () => {
    const socket = new net.Socket();
    process.nextTick(() => socket.emit('error', refusal()));
    return socket;
  };
}
""" % online_rows.CONTROL_PORT


def page(kind, **change):
    """The page of a row that works, with single fields changed."""
    fields = {"row": "r", "state": "done", "confined": "yes", "port": "ok", "curl": "0",
              "connect": "200", "http": "200", "npm": "none", "npmcode": "none", "loaded": "yes"}
    if kind == "install":
        fields.update(curl="none", connect="none", http="none", npm="0")
    if kind == "unlisted":
        fields.update(curl="56", connect="403", http="000", loaded="no")
    fields["words"] = {online_rows.WORDS[kind]}
    fields.update(change)
    return fields


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class RefusingProxy:
    """Answers every request the way the product's proxy refuses a host."""

    def __enter__(self):
        self.asked = []
        self.server = socket.create_server(("127.0.0.1", 0))
        self.port = self.server.getsockname()[1]
        threading.Thread(target=self.serve, daemon=True).start()
        return self

    def serve(self):
        while True:
            try:
                peer, _ = self.server.accept()
            except OSError:
                return
            with peer:
                request = peer.recv(4096).decode("latin-1")
                if request:
                    self.asked.append(request.split("\r\n")[0])
                    peer.sendall(b"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")

    def __exit__(self, *_):
        self.server.close()


class Judgement(unittest.TestCase):
    def test_a_working_page_passes(self):
        for kind, seen in online_rows.EXPECTED.items():
            self.assertEqual(online_rows.judge(kind, page(kind)), ("PASS", seen))

    def test_an_unconfined_program_is_never_judged(self):
        for kind in online_rows.WORDS:
            for confined in ("no", "unknown"):
                self.assertEqual(online_rows.judge(kind, page(kind, confined=confined)),
                                 ("not-judged", "program-not-confined"))

    def test_faults_are_red_with_their_own_name(self):
        cases = [
            ("listed", {"port": "denied"}, "proxy-port-denied"),
            ("install", {"port": "denied"}, "proxy-port-denied"),
            ("unlisted", {"port": "denied"}, "proxy-port-denied"),
            ("listed", {"port": "no-proxy"}, "proxy-port-no-proxy"),
            ("listed", {"state": "pending"}, "not-finished"),
            ("listed", {"connect": "403", "http": "000"}, "proxy-403"),
            ("listed", {"connect": "000"}, "answered-otherwise"),
            ("listed", {"http": "404"}, "answered-otherwise"),
            ("listed", {"loaded": "no"}, "answered-otherwise"),
            ("listed", {"words": set()}, "answered-otherwise"),
            ("listed", {"words": {online_rows.WORDS["install"]}}, "answered-otherwise"),
            ("install", {"npm": "1"}, "answered-otherwise"),
            ("install", {"npm": "1", "npmcode": "E403"}, "proxy-403"),
            ("install", {"loaded": "no"}, "answered-otherwise"),
            ("install", {"words": set()}, "answered-otherwise"),
            ("unlisted", {"connect": "200", "http": "200"}, "unlisted-address-reached"),
            ("unlisted", {"connect": "000"}, "answered-otherwise"),
            ("unlisted", {"connect": "502"}, "answered-otherwise"),
            ("unlisted", {"words": set()}, "answered-otherwise"),
        ]
        for kind, change, seen in cases:
            with self.subTest(kind=kind, change=change):
                self.assertEqual(online_rows.judge(kind, page(kind, **change)), ("FAIL", seen))
        self.assertEqual(online_rows.judge("listed", None), ("FAIL", "no-page"))

    def test_a_page_of_another_row_or_shape_is_not_read(self):
        text = "ONLINE-2338 " + " ".join(
            f"{key}={'dev-online-listed' if key == 'row' else 'x'}" for key in online_rows.FIELDS)
        self.assertIsNotNone(online_rows.read_page(text + "\n", "dev-online-listed"))
        self.assertIsNone(online_rows.read_page(text + "\n", "dev-online-listed-r2"))
        self.assertIsNone(online_rows.read_page(text.replace(" npm=x", ""), "dev-online-listed"))
        self.assertIsNone(online_rows.read_page("404 page not found", "dev-online-listed"))

    def test_verdict_over_all_six_rows(self):
        self.assertEqual(online_rows.conclude("works", PASSED)[:2], (0, True))
        self.assertEqual(online_rows.conclude("refused", CLOSED)[:2], (0, True))
        self.assertEqual(online_rows.conclude("works", CLOSED)[:2], (1, False))
        self.assertEqual(online_rows.conclude("refused", PASSED)[:2], (1, False))
        for name in ALL:
            with self.subTest(name=name):
                self.assertEqual(online_rows.conclude("works", {**PASSED, name: ("FAIL", "x")})[:2], (1, False))
                self.assertEqual(online_rows.conclude(
                    "refused", {**CLOSED, name: ("FAIL", "answered-otherwise")})[:2], (1, False))
                for expect, table in (("works", PASSED), ("refused", CLOSED)):
                    rest = {key: value for key, value in table.items() if key != name}
                    self.assertEqual(online_rows.conclude(expect, rest)[:2], (3, False))
                    self.assertEqual(online_rows.conclude(
                        expect, {**table, name: ("not-judged", "x")})[:2], (3, False))


class Program(unittest.TestCase):
    """The real program under Node."""

    def setUp(self):
        self.base = Path(tempfile.mkdtemp(prefix="online-"))
        (self.base / "confined.js").write_text(CONFINED, encoding="utf-8")
        self.bin = self.base / "bin"
        self.bin.mkdir()
        self.running = []

    def tearDown(self):
        for process in self.running:
            if process.poll() is None:
                process.kill()
            process.wait()

    def stub(self, name, text):
        path = self.bin / name
        path.write_text("#!/bin/sh\n" + text, encoding="utf-8")
        path.chmod(0o755)

    def row(self, kind, proxy_port, confined=True, closed=False):
        """Start the row's own start command and return its final page."""
        name = "dev-online-" + kind
        folder = self.base / name
        online_rows.write_app(folder, kind)
        port = free_port()
        env = {"PATH": f"{self.bin}:{os.environ['PATH']}", "HOME": str(self.base),
               "PORT": str(port), "HOST": "127.0.0.1",
               "HTTPS_PROXY": f"http://127.0.0.1:{proxy_port}",
               "NO_PROXY": "127.0.0.1,localhost,::1"}
        if confined:
            env["NODE_OPTIONS"] = f"--require={self.base / 'confined.js'}"
        if closed:
            env["CLOSED_PROXY"] = "1"
        start = json.loads((folder / "package.json").read_text(encoding="utf-8"))["scripts"]["dev"]
        process = subprocess.Popen(["sh", "-c", f"{start} {name}"], cwd=folder, env=env)
        self.running.append(process)
        deadline = time.time() + 30
        found = None
        while time.time() < deadline:
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{port}/", timeout=5) as answer:
                    found = online_rows.read_page(answer.read().decode("utf-8"), name)
            except OSError:
                found = None
            if found and found["state"] == "done":
                break
            time.sleep(0.1)
        # The next row can start only because this program ends by itself.
        self.assertEqual(process.wait(timeout=10), 0)
        return found

    def test_unlisted_sees_the_proxy_refusal(self):
        with RefusingProxy() as proxy:
            found = self.row("unlisted", proxy.port)
        self.assertEqual(online_rows.judge("unlisted", found), ("PASS", "proxy-403"))
        self.assertIn("CONNECT example.com:443 HTTP/1.1", proxy.asked)

    def test_listed_goes_through_the_proxy_and_a_refusal_is_red(self):
        with RefusingProxy() as proxy:
            found = self.row("listed", proxy.port)
        self.assertEqual(online_rows.judge("listed", found), ("FAIL", "proxy-403"))
        self.assertEqual(found["words"], set())
        self.assertIn("CONNECT registry.npmjs.org:443 HTTP/1.1", proxy.asked)

    def test_listed_word_needs_the_package_page(self):
        # curl's answer is replaced; the first page is the package, the second is not.
        answer = ("while [ $# -gt 0 ]; do [ \"$1\" = -o ] && file=$2; shift; done\n"
                  "printf '%s' '{\"name\":\"NAME\"}' > \"$file\"; printf '200 200'\n")
        with RefusingProxy() as proxy:
            self.stub("curl", answer.replace("NAME", "left-pad"))
            found = self.row("listed", proxy.port)
            self.assertEqual(online_rows.judge("listed", found), ("PASS", "fetched-through-proxy"))
            self.base = self.base / "second"
            self.base.mkdir()
            (self.base / "confined.js").write_text(CONFINED, encoding="utf-8")
            self.stub("curl", answer.replace("NAME", "other"))
            found = self.row("listed", proxy.port)
        self.assertEqual(online_rows.judge("listed", found), ("FAIL", "answered-otherwise"))

    def test_a_closed_proxy_port_is_named_in_every_row(self):
        self.stub("npm", "echo 'npm error code EACCES' >&2; exit 243\n")
        for kind in online_rows.WORDS:
            with self.subTest(kind=kind):
                found = self.row(kind, free_port(), closed=True)
                self.assertEqual(online_rows.judge(kind, found), ("FAIL", "proxy-port-denied"))
                self.assertEqual(found["words"], set())

    def test_nothing_listening_is_not_the_sandbox(self):
        found = self.row("listed", free_port())
        self.assertEqual(online_rows.judge("listed", found), ("FAIL", "proxy-port-refused"))

    def test_an_unconfined_program_says_so(self):
        with RefusingProxy() as proxy:
            found = self.row("unlisted", proxy.port, confined=False)
        self.assertEqual(online_rows.judge("unlisted", found), ("not-judged", "program-not-confined"))

    def test_a_control_port_in_use_is_not_a_refusal(self):
        with RefusingProxy() as proxy, socket.create_server(("127.0.0.1", online_rows.CONTROL_PORT)):
            found = self.row("unlisted", proxy.port, confined=False)
        self.assertEqual(found["confined"], "unknown")
        self.assertEqual(online_rows.judge("unlisted", found), ("not-judged", "program-not-confined"))

    def test_install_word_needs_the_installed_package(self):
        with RefusingProxy() as proxy:
            self.stub("npm", "sleep 1; mkdir -p node_modules/left-pad\n"
                             "echo 'module.exports = (s, n, c) => String(s).padStart(n, c);'"
                             " > node_modules/left-pad/index.js\n")
            found = self.row("install", proxy.port)
            self.assertEqual(online_rows.judge("install", found),
                             ("PASS", "package-installed-and-loaded"))
            self.base = self.base / "second"
            self.base.mkdir()
            (self.base / "confined.js").write_text(CONFINED, encoding="utf-8")
            self.stub("npm", "exit 0\n")
            found = self.row("install", proxy.port)
            self.assertEqual(online_rows.judge("install", found), ("FAIL", "answered-otherwise"))
            self.base = self.base / "third"
            self.base.mkdir()
            (self.base / "confined.js").write_text(CONFINED, encoding="utf-8")
            self.stub("npm", "echo 'npm error code E403' >&2; exit 1\n")
            found = self.row("install", proxy.port)
        self.assertEqual(online_rows.judge("install", found), ("FAIL", "proxy-403"))

    def test_a_folder_is_never_used_twice(self):
        online_rows.write_app(self.base / "once", "install")
        with self.assertRaises(FileExistsError):
            online_rows.write_app(self.base / "once", "install")


class WholeRun(unittest.TestCase):
    """online_rows.run through run.py's real run_pass; no container is started."""

    def drive(self, statuses, expect="works", pages=None, tool_result=None, tools=None):
        started, shown = [], io.StringIO()
        work = Path(tempfile.mkdtemp(prefix="online-run-"))
        (work / "ws").mkdir()
        states = iter(statuses)
        current = {}

        def run_step(one, *_args):
            current["name"], current["kind"] = one["name"], one["online"]
            current["reads"] = 0
            text = tool_result or '{"kind":"dev","url":"http://127.0.0.1:5000/preview/mia/t/"}'
            return 1, {"id": "c"}, text, 0, 5, 0

        def ask(_driver, _container, _url):
            current["reads"] += 1
            if current["reads"] > 1:
                return "404", ""
            fields = (pages or page)(current["kind"])
            line = " ".join(f"{key}={current['name'] if key == 'row' else fields[key]}"
                            for key in online_rows.FIELDS)
            return "200", "ONLINE-2338 " + line + "\n" + "\n".join(fields["words"]) + "\n"

        def start_gateway(*_args, **options):
            started.append(driver.sandbox_mode_env(options["sandbox_mode"], options["enforce"]))
            return True

        replaced = {
            "probe_container_uid": lambda *_: os.getuid(), "own_tree": lambda *_: True,
            "write_config": lambda *_a, **_k: True, "seed_credential": lambda *_a, **_k: True,
            "start_gateway": start_gateway, "wait_health": lambda *_: True,
            "read_cli_token": lambda *_: "", "fetch_sandbox_status": lambda *_: next(states),
            "image_tool_probe": lambda *_: tools or {"npm": "yes", "node": "yes"},
            "image_part_probe": lambda *_: ("present", "flat", "absent"),
            "self_check_turn": lambda *_: True, "restart_container": lambda *_: True,
            "fetch_page_in_container": lambda *_a, **_k: "sentence",
            "docker": lambda *_a, **_k: SimpleNamespace(returncode=0, stdout="", stderr=""),
            "resolve_workspace_workdir": lambda *_a, **_k: work / "ws", "run_step": run_step,
        }
        before = os.getcwd()
        os.chdir(work)
        try:
            with patch.multiple(driver, **replaced), patch.object(online_rows, "ask", ask), \
                    patch.object(online_rows, "POLL_S", 0), redirect_stdout(shown), \
                    patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": ""}):
                args = SimpleNamespace(image="i", image_kind="heavy", label="l", sha="s", expect=expect)
                code = online_rows.run(driver, args, ("p", "m", "k", "b"), None, 1)
        finally:
            os.chdir(before)
        self.shown = shown.getvalue()
        self.rows = dict(re.findall(r"name=(dev-online-\S+) .* (PASS|FAIL|not-judged)$", self.shown, re.MULTILINE))
        return code, started

    ENFORCING = {"mode": "enforce", "backend": "landlock", "kernel_sandbox_active": True}

    def test_six_rows_pass_and_no_mode_is_set(self):
        code, started = self.drive([self.ENFORCING, self.ENFORCING])
        self.assertEqual((code, started), (0, [""]))
        self.assertEqual(self.rows, dict.fromkeys(ALL, "PASS"))
        self.assertIn("ok=yes passed=6 failed=0 not_judged=0", self.shown)
        self.assertNotIn("/preview/", self.shown)

    def test_without_enforcement_nothing_is_judged(self):
        for status in ({**self.ENFORCING, "mode": "permissive"},
                       {**self.ENFORCING, "mode": "off", "kernel_sandbox_active": False},
                       {**self.ENFORCING, "kernel_sandbox_active": False}, None):
            for expect in ("works", "refused"):
                with self.subTest(status=status, expect=expect):
                    self.assertEqual(self.drive([status], expect)[0], 3)
                    self.assertEqual(self.rows, dict.fromkeys(ALL, "not-judged"))

    def test_enforcement_lost_in_the_restart_is_not_green(self):
        code, _ = self.drive([self.ENFORCING, {**self.ENFORCING, "mode": "permissive"}])
        self.assertEqual(code, 3)
        self.assertEqual(list(self.rows.values()), ["PASS"] * 3 + ["not-judged"] * 3)

    def test_the_comparison_needs_the_closed_port(self):
        both = [self.ENFORCING, self.ENFORCING]

        def closed(kind):
            return page(kind, port="denied", connect="000", http="000", loaded="no", words=set())

        self.assertEqual(self.drive(both, "refused", closed)[0], 0)
        self.assertEqual(self.rows, dict.fromkeys(ALL, "FAIL"))
        self.assertEqual(self.drive(both, "works", closed)[0], 1)
        self.assertEqual(self.drive(both, "refused")[0], 1)

    def test_a_server_that_did_not_start_is_red_on_both_sides(self):
        for expect in ("works", "refused"):
            code, _ = self.drive([self.ENFORCING] * 2, expect,
                                 tool_result="web_serve: dev server on port 1 did not bind after 3s")
            self.assertEqual(code, 1)
            self.assertIn("seen=server-not-listening", self.shown)

    def test_a_missing_program_is_not_judged(self):
        self.assertEqual(self.drive([self.ENFORCING] * 2, tools={"npm": "no", "node": "yes"})[0], 3)


class Inputs(unittest.TestCase):
    def test_commit_list(self):
        one, two = "a" * 40, "b" * 40
        self.assertEqual(online_rows.read_commits(f"# x\nfixed {one}\nbefore {two}\n"), {"include": [
            {"label": "fixed", "sha": one, "expect": "works"},
            {"label": "before", "sha": two, "expect": "refused"}]})
        for text in (f"fixed pending\nbefore {two}\n", f"fixed {one[:9]}\nbefore {two}\n",
                     f"fixed {one}\n", f"fixed {one}\nbefore {one}\n",
                     f"fixed {one}\nfixed {two}\nbefore {two}\n", f"other {one}\nbefore {two}\n"):
            with self.subTest(text=text), self.assertRaises(ValueError):
                online_rows.read_commits(text)

    def test_start_commands(self):
        self.assertEqual([one["name"] for one in online_rows.steps() + online_rows.steps("-r2")], ALL)
        for one in online_rows.steps():
            self.assertTrue(one["command"].startswith("npm run dev "))
            self.assertFalse(set("&|;$`(){}!<>\\\n\r\t") & set(one["command"]))
        self.assertIn("npm install", json.loads(online_rows.package_json("install"))["scripts"]["dev"])

    def test_workflow_runs_only_here_and_hands_nothing_out(self):
        text = WORKFLOW.read_text(encoding="utf-8")
        code = "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("#"))
        self.assertIn("on:\n  push:\n    branches:\n      - teama/2338-docker-proof-2\n  workflow_dispatch:\n", code)
        for word in ("pull_request", "upload-artifact", "actions/cache", "secrets.", "OMNIPUS_SANDBOX_MODE",
                     "continue-on-error"):
            self.assertNotIn(word, code)
        self.assertIn("contents: read", code)
        self.assertIn("--passes online", code)


if __name__ == "__main__":
    for program in ("node", "curl"):
        if not shutil.which(program):
            sys.exit(f"these tests need {program}")
    unittest.main(verbosity=2)
