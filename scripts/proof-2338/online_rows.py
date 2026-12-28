"""Development servers that go online, in the heavy image (#2338).

Three rows, each once after the first start and once after a restart of the
container. The container is started with no sandbox mode variable, so the
image's own default is what is tested.

  dev-online-listed    the program fetches a listed address with curl, which
                       takes the proxy from the environment as usual
  dev-online-install   the start command itself runs npm install of one
                       small package; the program then loads that package
  dev-online-unlisted  the program asks for an address that is not listed and
                       must see the proxy's own 403, not "permission denied"

serve_web gives a server three seconds to listen. Each program therefore
listens at once, does its work beside that, and shows the row's word only
after the work succeeded. It ends itself after its final page was read,
because an agent may have one development server at a time.

Before a row is judged, two things must hold: the product reports
mode=enforce with the kernel sandbox active (run.py's run_pass checks it after
the start and again after the restart), and the program itself is refused when
it tries to listen on a port outside the permitted range. Otherwise the row is
"not judged", and the run is never green.

The page is reduced to fixed fields. No page, tool result or log is printed.

online-commits.txt names the two commits; "--plan" turns it into the job list.
"""

import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import time

COMMITS_FILE = Path(__file__).resolve().parent / "online-commits.txt"
# Which result each commit of the list must show.
SIDES = {"fixed": "works", "before": "refused"}

PASS_NAME = "online"
LISTED_URL = "https://registry.npmjs.org/left-pad"
UNLISTED_URL = "https://example.com/"
PACKAGE = "left-pad@1.3.0"
# Outside the development range 18000-18999 and not a port only root may use.
CONTROL_PORT = 17999
PAGE_WAIT_S = 110
END_WAIT_S = 25
POLL_S = 1.0

WORDS = {
    "listed": "LISTED-OK-2338",
    "install": "INSTALL-OK-2338",
    "unlisted": "REFUSED-OK-2338",
}
EXPECTED = {
    "listed": "fetched-through-proxy",
    "install": "package-installed-and-loaded",
    "unlisted": "proxy-403",
}
FIELDS = ("row", "state", "confined", "port", "curl", "connect", "http", "npm", "npmcode", "loaded")

PROGRAM = r"""
const { execFile } = require('child_process');
const fs = require('fs');
const http = require('http');
const net = require('net');
const path = require('path');

const row = process.argv[2] || 'none';
const plan = JSON.parse(fs.readFileSync(path.join(__dirname, 'online2338.json'), 'utf8'));
const facts = { row, state: 'pending', confined: 'unknown', port: 'unknown', curl: 'none',
  connect: 'none', http: 'none', npm: 'none', npmcode: 'none', loaded: 'no' };
let word = '';

function page() {
  const line = 'ONLINE-2338 ' + Object.entries(facts).map(([k, v]) => k + '=' + v).join(' ');
  return line + '\n' + (word ? word + '\n' : '');
}

http.createServer((req, res) => {
  const last = facts.state === 'done';
  res.writeHead(200, { 'content-type': 'text/plain', connection: 'close' });
  res.end(page());
  if (last) setTimeout(() => process.exit(0), 1000);
}).listen(Number(process.env.PORT), process.env.HOST || '127.0.0.1');
setTimeout(() => process.exit(1), 170000);

const denied = (code) => code === 'EACCES' || code === 'EPERM';

// Must be refused: this port is outside the range the sandbox permits.
function control() {
  return new Promise((done) => {
    const probe = net.createServer();
    probe.once('error', (e) => done(denied(e.code) ? 'yes' : 'unknown'));
    probe.listen(plan.control, '127.0.0.1', () => probe.close(() => done('no')));
  });
}

function proxyPort() {
  const text = process.env.HTTPS_PROXY || process.env.https_proxy;
  if (!text) return Promise.resolve('no-proxy');
  const proxy = new URL(text);
  return new Promise((done) => {
    const socket = net.connect(Number(proxy.port), proxy.hostname);
    const finish = (answer) => { socket.destroy(); done(answer); };
    socket.setTimeout(5000, () => finish('timeout'));
    socket.once('connect', () => finish('ok'));
    socket.once('error', (e) => finish(
      denied(e.code) ? 'denied' : e.code === 'ECONNREFUSED' ? 'refused' : 'other'));
  });
}

// curl reads the proxy from the environment. http_connect is the proxy's own
// answer, so a 403 from the address itself is not mistaken for a refusal.
function fetchPage() {
  const file = path.join(__dirname, 'answer.json');
  const args = ['-sS', '--max-time', '40', '-o', file, '-w', '%{http_connect} %{http_code}', plan.url];
  return new Promise((done) => execFile('curl', args, (error, stdout) => {
    facts.curl = error ? (Number.isInteger(error.code) ? error.code : 'missing') : 0;
    const codes = /^(\d{3}) (\d{3})$/.exec(String(stdout).trim());
    if (codes) { facts.connect = codes[1]; facts.http = codes[2]; }
    done(file);
  }));
}

const pause = (ms) => new Promise((done) => setTimeout(done, ms));

// The start command writes npm's exit code when npm install has ended.
async function installed() {
  for (let left = 90; left > 0; left -= 0.25) {
    let code = '';
    try { code = fs.readFileSync(path.join(__dirname, 'install.exit'), 'utf8').trim(); } catch {}
    if (/^\d+$/.test(code)) {
      facts.npm = code;
      const log = fs.readFileSync(path.join(__dirname, 'install.log'), 'utf8');
      const seen = /npm error code ([A-Z0-9_]+)/.exec(log);
      if (seen) facts.npmcode = seen[1];
      return code === '0';
    }
    await pause(250);
  }
  facts.npm = 'timeout';
  return false;
}

(async () => {
  facts.confined = await control();
  facts.port = await proxyPort();
  let ok = false;
  if (plan.kind === 'install') {
    if (await installed()) {
      ok = require(path.join(__dirname, 'node_modules', 'left-pad'))('7', 3, '0') === '007';
      if (ok) facts.loaded = 'yes';
    }
  } else {
    const file = await fetchPage();
    if (plan.kind === 'listed') {
      ok = facts.curl === 0 && facts.http === '200'
        && JSON.parse(fs.readFileSync(file, 'utf8')).name === 'left-pad';
      if (ok) facts.loaded = 'yes';
    } else {
      ok = facts.connect === '403';
    }
  }
  if (ok) word = plan.word;
})().catch(() => { word = ''; facts.loaded = 'error'; }).finally(() => { facts.state = 'done'; });
"""


def step(kind, suffix=""):
    name = f"dev-online-{kind}{suffix}"
    return {"name": name, "kind": "serve", "online": kind, "serve_path": "dev2338-" + name,
            "command": f"npm run dev -- {name}", "needs_tools": ("npm", "node"),
            "only_image": "heavy"}


def steps(suffix=""):
    return [step(kind, suffix) for kind in ("listed", "install", "unlisted")]


def package_json(kind):
    start = "node online2338.js"
    if kind == "install":
        # The install is part of the start command. The server starts beside
        # it, because serve_web waits only three seconds for the port.
        start = (f"(npm install --no-audit --no-fund --fetch-retries=1 "
                 f"--fetch-retry-mintimeout=1000 --fetch-retry-maxtimeout=2000 {PACKAGE}"
                 f" > install.log 2>&1; echo $? > install.exit) & {start}")
    return json.dumps({"name": "proof2338online", "version": "1.0.0", "private": True,
                       "scripts": {"dev": start}}, indent=2) + "\n"


def write_app(folder, kind, url=None):
    """The files of one row. A fresh folder each time: a second install must
    not find the first one's packages or cache."""
    folder.mkdir()
    plan = {"kind": kind, "word": WORDS[kind], "control": CONTROL_PORT,
            "url": url or (UNLISTED_URL if kind == "unlisted" else LISTED_URL)}
    files = {"package.json": package_json(kind), "online2338.js": PROGRAM,
             "online2338.json": json.dumps(plan) + "\n"}
    for name, text in files.items():
        (folder / name).write_text(text, encoding="utf-8")
    return [folder] + [folder / name for name in files]


def plant(driver, data_dir, owner, one):
    work = driver.resolve_workspace_workdir(data_dir, wait_s=30)
    if work is None:
        return False
    try:
        for path in write_app(work / one["serve_path"], one["online"]):
            if owner:
                os.chown(path, int(owner), int(owner))
    except OSError:
        return False
    return True


def read_page(body, name):
    """The page's fixed fields, or None when it is not this row's page."""
    match = re.search(r"^ONLINE-2338 ([a-zA-Z0-9=_ -]+)$", body or "", re.MULTILINE)
    if not match:
        return None
    page = dict(item.split("=", 1) for item in match.group(1).split() if "=" in item)
    if set(page) != set(FIELDS) or page["row"] != name:
        return None
    page["words"] = {word for word in WORDS.values() if word in body.splitlines()}
    return page


def judge(kind, page):
    """(verdict, seen). A row counts only if its program was confined."""
    if page is None:
        return "FAIL", "no-page"
    if page["confined"] != "yes":
        return "not-judged", "program-not-confined"
    return judge_proxy_response(kind, page)


def judge_proxy_response(kind, page):
    """Judge only the application's proxy, independently of kernel confinement."""
    if page is None:
        return "FAIL", "no-page"
    if page["state"] != "done":
        return "FAIL", "not-finished"
    if page["port"] != "ok":
        return "FAIL", "proxy-port-" + page["port"]
    good = {
        "listed": (page["curl"], page["connect"], page["http"], page["loaded"]) == ("0", "200", "200", "yes"),
        "install": (page["npm"], page["loaded"]) == ("0", "yes"),
        "unlisted": page["connect"] == "403" and page["http"] == "000",
    }[kind]
    if good and page["words"] == {WORDS[kind]}:
        return "PASS", EXPECTED[kind]
    if kind == "unlisted" and page["connect"] == "200":
        return "FAIL", "unlisted-address-reached"
    if kind != "unlisted" and (page["connect"] == "403" or page["npmcode"] == "E403"):
        return "FAIL", "proxy-403"
    return "FAIL", "answered-otherwise"


def no_address(text):
    """A fixed label for a tool result without an address."""
    for part, label in (("did not bind", "server-not-listening"),
                        ("already running", "earlier-server-still-running"),
                        ("command not permitted", "command-not-allowed"),
                        ("cannot resolve the gateway", "origin-unresolved")):
        if part in (text or ""):
            return label
    return "no-address"


def ask(driver, container, url):
    """(status, body) of one read from inside the container."""
    script = "curl -sS --max-time 10 -w '\\nSTATUS=%{http_code}' " + shlex.quote(url) + " 2>/dev/null"
    try:
        result = driver.docker(["exec", container, "/bin/sh", "-c", script], timeout=30)
    except subprocess.TimeoutExpired:
        return "000", ""
    body, _, status = (result.stdout or "").rpartition("\nSTATUS=")
    return status.strip() or "000", body


def wait_page(driver, container, url, name, require_http_ok=False):
    deadline = time.time() + PAGE_WAIT_S
    page = None
    while time.time() < deadline:
        status, body = ask(driver, container, url)
        if not require_http_ok or status == "200":
            page = read_page(body, name) or page
        if page and page["state"] == "done":
            return page
        time.sleep(POLL_S)
    return page


def wait_end(driver, container, url):
    """The next row may start only when this server is gone."""
    deadline, gone = time.time() + END_WAIT_S, 0
    while time.time() < deadline:
        gone = gone + 1 if ask(driver, container, url)[0] != "200" else 0
        if gone == 2:
            return True
        time.sleep(POLL_S)
    return False


class Rows:
    """Drives the rows of one half; run_pass calls it in place of run_rows."""

    def __init__(self, driver):
        self.driver = driver
        self.results = {}

    def line(self, pass_name, name, kind, verdict, seen, extra=""):
        self.results[name] = (verdict, seen)
        self.driver.out(f"image=heavy sandbox={pass_name} name={name} expected={EXPECTED[kind]} "
                        f"seen={seen}{extra} {verdict}")

    def __call__(self, pass_name, judged, todo, container, sessions_dir, data_dir,
                 shared_dir, tools_present, parts_present=None, owner=None, **_unused):
        for one in todo:
            name, kind = one["name"], one["online"]
            missing = [tool for tool in one["needs_tools"] if tools_present.get(tool) != "yes"]
            if missing:
                self.line(pass_name, name, kind, "not-judged", "not-in-image-" + missing[0])
                continue
            if not plant(self.driver, data_dir, owner, one):
                self.line(pass_name, name, kind, "FAIL", "setup-failed")
                continue
            _tries, call, text, _rc, ms, _lost = self.driver.run_step(
                one, container, sessions_dir, self.driver.scripted_prompt("serve", one))
            if call is None or text is None:
                self.line(pass_name, name, kind, "FAIL",
                          "no-tool-call" if call is None else "no-tool-result")
                continue
            url = self.driver.preview_url(text)
            if not url:
                self.line(pass_name, name, kind, "FAIL", no_address(text))
                continue
            began = time.time()
            page = wait_page(self.driver, container, url, name)
            seconds = int(time.time() - began)
            ended = wait_end(self.driver, container, url)
            verdict, seen = judge(kind, page)
            shown = "".join(f" {key}={page[key]}" for key in FIELDS[2:]) if page else ""
            self.line(pass_name, name, kind, verdict, seen,
                      f"{shown} tool_ms={ms} page_s={seconds} ended={'yes' if ended else 'no'}")
        verdicts = [self.results[one["name"]][0] for one in todo]
        return (verdicts.count("PASS"), verdicts.count("FAIL"), verdicts.count("not-judged"), set(),
                {one["name"]: {"ok": self.results[one["name"]][0] == "PASS"} for one in todo})


def conclude(expect, results):
    """(exit code, ok, counts) over all six rows. "works": every row passed.
    "refused": every row failed because the sandbox closed the proxy's port;
    any other failure does not count as the counter-proof."""
    names = [one["name"] for one in steps() + steps("-r2")]
    table = {name: results.get(name, ("not-judged", "not-run")) for name in names}
    verdicts = [verdict for verdict, _seen in table.values()]
    counts = {key: verdicts.count(key) for key in ("PASS", "FAIL", "not-judged")}
    if counts["not-judged"]:
        return 3, False, counts
    if expect == "works":
        ok = counts["PASS"] == len(names)
    else:
        ok = all(row == ("FAIL", "proxy-port-denied") for row in table.values())
    return (0 if ok else 1), ok, counts


def run(driver, args, pair, mock, mock_port):
    if args.image_kind != "heavy" or args.expect not in SIDES.values():
        driver.out("online-setup result=not-judged reason=heavy-image-and-expect-required")
        return 2
    provider, model, key_ref, api_base = pair
    rows = Rows(driver)
    driver.out("online-start mode_variable=none required=enforce")
    driver.run_pass(
        PASS_NAME, judged=True, args=args, provider=provider, model=model, key_ref=key_ref,
        api_base=api_base, mock=mock, mock_port=mock_port, enforce=False, sandbox_mode=None,
        require_mode="enforce", steps=steps(), restart=steps("-r2"), mounted=False,
        layout=driver.image_layout("heavy"), public_url=True, row_runner=rows)
    for one in steps() + steps("-r2"):
        if one["name"] not in rows.results:
            rows.line(PASS_NAME, one["name"], one["online"], "not-judged", "not-run")
    code, ok, counts = conclude(args.expect, rows.results)
    driver.out(f"ONLINE-RESULT label={args.label} sha={args.sha} expect={args.expect} "
               f"ok={'yes' if ok else 'no'} passed={counts['PASS']} failed={counts['FAIL']} "
               f"not_judged={counts['not-judged']}")
    return code


def read_commits(text):
    """The job list. Both commits, each named once with its full number."""
    found = {}
    for raw in text.splitlines():
        words = raw.split()
        if not words or raw.lstrip().startswith("#"):
            continue
        if len(words) != 2 or words[0] not in SIDES or words[0] in found:
            raise ValueError("each line is 'fixed' or 'before' once, then the commit")
        if not re.fullmatch(r"[0-9a-f]{40}", words[1]):
            raise ValueError(f"the commit for '{words[0]}' is not filled in as a full number")
        found[words[0]] = words[1]
    if set(found) != set(SIDES):
        raise ValueError("both 'fixed' and 'before' are needed")
    if found["fixed"] == found["before"]:
        raise ValueError("'fixed' and 'before' are the same commit")
    return {"include": [{"label": label, "sha": found[label], "expect": expect}
                        for label, expect in SIDES.items()]}


if __name__ == "__main__":
    if sys.argv[1:] != ["--plan"]:
        sys.exit("usage: online_rows.py --plan")
    try:
        print("matrix=" + json.dumps(read_commits(COMMITS_FILE.read_text(encoding="utf-8"))))
    except (OSError, ValueError) as error:
        sys.exit(f"online-commits.txt: {error}")
