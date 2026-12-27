"""Readiness, assignment, cache and removal evidence for connected proof rows."""

import copy
import http.client
import json
import subprocess
import time
import urllib.error
import urllib.request

import removal_rows


def read_json(port, token, path, payload=None, timeout=15):
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
    request = urllib.request.Request(
        f"http://127.0.0.1:{port}{path}", headers=headers,
        data=json.dumps(payload).encode() if payload is not None else None,
        method="PUT" if payload is not None else "GET")
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            if response.status != 200:
                return None
            return json.loads(response.read().decode())
    except (urllib.error.URLError, OSError, ValueError, UnicodeDecodeError):
        return None


def server_name(step):
    if step.get("server"):
        return step["server"]
    return "proofecho" if step["answer"] == "echo" else "prooftime"


def remote_name(step):
    if step.get("remote"):
        return step["remote"]
    return "echo" if step["answer"] == "echo" else "get_current_time"


def wait_connection(port, token, step, attempts=61, delay=0.5):
    """Poll live status for at most 30 seconds; never print response bodies."""
    deadline = time.monotonic() + 30
    last_state = "not-connected"
    for attempt in range(attempts):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            break
        servers = read_json(port, token, "/api/v1/mcp-servers", timeout=min(15, remaining))
        for server in servers if isinstance(servers, list) else []:
            if not isinstance(server, dict) or server.get("id") != server_name(step):
                continue
            if server.get("status") == "connected":
                if step["tool"] in (server.get("tools") or []):
                    return "connected"
                last_state = "tool-not-offered"
            if server.get("status") == "error":
                reason = (server.get("status_reason") or "").lower()
                if any(word in reason for word in ("e404", "no matching version", "failed to download")):
                    return "download"
                return "not-connected"
        if attempt + 1 < attempts:
            time.sleep(max(0, min(delay, deadline - time.monotonic())))
    return last_state


def ensure_assignment(port, token, step, agent_id="mia", diagnostic=None):
    """Bind only this server/tool, preserving the current revision and policies."""
    if diagnostic is not None:
        diagnostic["missing"] = "unknown"
    path = f"/api/v1/agents/{agent_id}/tools"
    current = read_json(port, token, path)
    if not isinstance(current, dict):
        return False
    config = current.get("config")
    if (not current.get("revision") or not isinstance(current.get("override_names"), list)
            or not isinstance(config, dict)
            or not isinstance(config.get("builtin", {}).get("policies"), dict)):
        return False
    payload = {key: copy.deepcopy(current[key]) for key in ("revision", "override_names", "config")}
    mcp = payload["config"].setdefault("mcp", {})
    bindings = mcp.setdefault("servers", [])
    if not isinstance(bindings, list):
        return False
    if diagnostic is not None:
        diagnostic["missing"] = "assignment"
    for binding in bindings:
        if binding.get("id") != server_name(step):
            continue
        selected = binding.get("tools")
        return (selected is None or selected == ["*"] or remote_name(step) in selected
                or step["tool"] in selected)
    bindings.append({"id": server_name(step), "tools": [remote_name(step)]})
    response = read_json(port, token, path, payload)
    if isinstance(response, dict) and response.get("activation_status") in ("failed", "not_attempted"):
        return False
    return response is not None


def offer_state(inventory, step):
    entries = inventory.get("tools") if isinstance(inventory, dict) else None
    for entry in entries if isinstance(entries, list) else []:
        if not isinstance(entry, dict) or entry.get("name") != step["tool"]:
            continue
        policy = entry.get("effective_policy")
        if policy == "allow":
            return "ready"
        return "call-refused" if policy == "ask" else "tool-not-offered"
    return "tool-not-offered"


def assignment_state(inventory, step):
    """Read the binding independently of the REST tool-entry view."""
    if not isinstance(inventory, dict):
        return "unknown"
    activation = inventory.get("activation_status", "active")
    if activation in ("failed", "not_attempted"):
        return "assignment"
    if activation != "active":
        return "unknown"
    config = inventory.get("config")
    mcp = config.get("mcp") if isinstance(config, dict) else None
    bindings = mcp.get("servers") if isinstance(mcp, dict) else None
    if not isinstance(bindings, list):
        return "unknown"
    assigned = False
    for binding in bindings:
        if not isinstance(binding, dict):
            return "unknown"
        if binding.get("id") != server_name(step):
            continue
        if "tools" not in binding:
            assigned = True
            break
        selected = binding["tools"]
        if not isinstance(selected, list) or not all(isinstance(name, str) for name in selected):
            return "unknown"
        assigned = (selected == ["*"] or remote_name(step) in selected or step["tool"] in selected)
        break
    return "assigned" if assigned else "assignment"


def missing_part(inventory, step):
    """Fixed REST diagnostic only; not the model's actual callable inventory."""
    assignment = assignment_state(inventory, step)
    if assignment != "assigned":
        return assignment
    entries = inventory.get("tools")
    if not isinstance(entries, list):
        return "unknown"
    for entry in entries:
        if not isinstance(entry, dict) or entry.get("name") != step["tool"]:
            continue
        policy = entry.get("effective_policy")
        if policy == "allow":
            return "none"
        return "policy" if policy in ("ask", "deny") else "unknown"
    return "inventory"


def prepare(port, token, step, agent_id, diagnostic=None):
    if diagnostic is not None:
        diagnostic["missing"] = "unknown"
    state = wait_connection(port, token, step)
    if state != "connected":
        return state
    if not ensure_assignment(port, token, step, agent_id, diagnostic):
        return "tool-not-offered"
    inventory = read_json(port, token, f"/api/v1/agents/{agent_id}/tools")
    missing = missing_part(inventory, step)
    if diagnostic is not None:
        diagnostic["missing"] = missing
    if assignment_state(inventory, step) != "assigned":
        return "tool-not-offered"
    # The actual model request and call, not this REST view, prove availability.
    return "ready"


# Read-only evidence of the pinned installed package, not package-manager logs.
# Mirrors config.OmnipusHomeDir and environmentsetup.serverCacheRel for the
# image's Linux user. No path, package content or error detail is printed.
CACHE_SCRIPT = r"""
const fs = require('fs');
const path = require('path');
const {createHash} = require('crypto');

function entries(root) {
  try { return fs.readdirSync(root, {withFileTypes: true}); }
  catch (err) { if (err.code === 'ENOENT') return []; throw err; }
}

function isFile(file) {
  return fs.statSync(file, {throwIfNoEntry: false})?.isFile() === true;
}

function hasNpm(root) {
  const installs = path.join(root, '_npx');
  for (const entry of entries(installs)) {
    if (!entry.isDirectory()) continue;
    const folder = path.join(installs, entry.name, 'node_modules', '@modelcontextprotocol', 'server-everything');
    const manifest = path.join(folder, 'package.json');
    if (!isFile(manifest)) continue;
    const pkg = JSON.parse(fs.readFileSync(manifest, 'utf8'));
    const bins = typeof pkg.bin === 'string' ? [pkg.bin] : Object.values(pkg.bin || {});
    if (pkg.name === '@modelcontextprotocol/server-everything' && pkg.version === '2.5.1'
        && bins.some(bin => isFile(path.join(folder, bin)))) return true;
  }
  return false;
}

function hasUv(roots) {
  const pending = [...roots];
  let visited = 0;
  while (pending.length) {
    if (++visited > 30000) throw new Error('scan limit');
    const folder = pending.pop();
    for (const entry of entries(folder)) {
      const file = path.join(folder, entry.name);
      if (entry.isDirectory()) pending.push(file);
      else if (entry.name === 'METADATA' && path.basename(folder).startsWith('mcp_server_time-')) {
        const text = fs.readFileSync(file, 'utf8');
        if (/^Name: mcp[-_]server[-_]time\r?$/m.test(text)
            && /^Version: 2026\.12\.25\r?$/m.test(text)) return true;
      }
    }
  }
  return false;
}

try {
  const home = process.env.HOME;
  const [kind, server] = process.argv.slice(1);
  if (!home || !server || !['echo', 'timezone'].includes(kind)) throw new Error('probe input');
  const data = path.resolve(process.env.OMNIPUS_HOME || path.join(home, '.omnipus'));
  const clean = server.replace(/[^a-zA-Z0-9_-]/gu, '-').slice(0, 40);
  const hash = createHash('sha256').update(server).digest('hex').slice(0, 16);
  const own = path.join(data, 'cache', 'mcp', clean + '-' + hash);
  const inOwn = kind === 'echo' ? hasNpm(path.join(own, 'npm'))
    : hasUv(['uv-tools', 'uv-python', 'uv'].map(dir => path.join(own, dir)));
  const inHome = kind === 'echo' ? hasNpm(path.join(home, '.npm'))
    : hasUv([path.join(process.env.XDG_CACHE_HOME || path.join(home, '.cache'), 'uv')]);
  console.log('cache_place=' + (inOwn ? (inHome ? 'both' : 'own') : (inHome ? 'home' : 'none')));
} catch (_) { console.log('cache_place=unknown'); }
"""


CACHE_PLACES = {
    "none": frozenset(), "own": frozenset({"own"}),
    "home": frozenset({"home"}), "both": frozenset({"own", "home"}),
}


def cache_snapshot(process, target, step, data_mount=None):
    if data_mount is None:
        args = ["exec", target, "node"]
    else:
        source, destination = data_mount
        args = ["run", "--rm", "--entrypoint", "node", "-v", f"{source}:{destination}:ro", target]
    try:
        result = process(args + ["-e", CACHE_SCRIPT, step["answer"], server_name(step)], timeout=30)
    except subprocess.TimeoutExpired:
        return "unknown"
    if result.returncode == 0:
        for place in CACHE_PLACES:
            if (result.stdout or "").strip() == "cache_place=" + place:
                return place
    return "unknown"


def cache_written(before, after, *, own_only=False, before_restart=None):
    initial = CACHE_PLACES.get(before)
    final = CACHE_PLACES.get(after)
    if initial is None or final is None:
        return False
    new = final - initial
    if not own_only:
        return "home" in new
    # A restart may reuse the install proved at the initial start; it must
    # still be present, and neither start may add a home copy.
    recent = initial if before_restart is None else CACHE_PLACES.get(before_restart)
    return (recent is not None and "own" in new
            and "home" not in new and "home" not in (final - recent))


# With npx or uvx the process Omnipus starts is only the launcher; the real
# server is its descendant, often with a shell between them. A process is
# found by the package name in its command line, and later recognised by pid
# plus start time, so a reused pid is not mistaken for it. Only numbers and
# fixed words leave the container.
PROCESS_SCRIPT = r"""
const fs = require('fs');
const [marker, ...known] = process.argv.slice(1);
const word = args => {
  if (/^(npm|npx)( |$)/.test(args[0]) || /\/(npm|npx)(-cli\.js)?$/.test(args[1] || '')) return 'npm-exec';
  const name = args[0].split('/').pop();
  if (/^(uvx?)$/.test(name)) return 'uv';
  if (/^(sh|bash|dash)$/.test(name)) return 'shell';
  if (/^(node|python[0-9.]*)$/.test(name)) return name.startsWith('node') ? 'node' : 'python';
  return 'other';
};
const found = [];
for (const entry of fs.readdirSync('/proc')) {
  if (!/^[0-9]+$/.test(entry) || Number(entry) === process.pid) continue;
  let stat, args;
  try {
    stat = fs.readFileSync('/proc/' + entry + '/stat', 'utf8');
    args = fs.readFileSync('/proc/' + entry + '/cmdline', 'utf8').split('\0');
  } catch (err) {
    if (err.code === 'ENOENT' || err.code === 'ESRCH') continue;
    throw err;
  }
  const rest = stat.slice(stat.lastIndexOf(')') + 2).split(' ');
  // Z is also shown when only the main thread has ended.
  if (/^[ZXx]$/.test(rest[0]) && Number(rest[17]) <= 1) continue;
  const id = entry + ':' + rest[19];
  if (!known.includes(id) && !args.join(' ').includes(marker)) continue;
  found.push([word(args), Number(entry), Number(rest[19]), Number(rest[1])]);
}
console.log(JSON.stringify(found));
"""
PROCESS_WORDS = ("npm-exec", "uv", "shell", "node", "python", "other")
LOOKS_S = (0, 10, 60)


def package_marker(step):
    return "server-everything" if step["answer"] == "echo" else "mcp-server-time"


def processes(process, container, step, known=()):
    """Running processes of this server as (word, pid, start, parent), or None
    when the container could not be read."""
    args = ["exec", container, "node", "-e", PROCESS_SCRIPT, package_marker(step)]
    try:
        result = process(args + [f"{pid}:{start}" for _word, pid, start, _parent in known], timeout=30)
        found = json.loads(result.stdout) if result.returncode == 0 else None
    except (subprocess.SubprocessError, OSError, ValueError, TypeError):
        return None
    if not isinstance(found, list):
        return None
    for entry in found:
        if (not isinstance(entry, list) or len(entry) != 4 or entry[0] not in PROCESS_WORDS
                or any(type(number) is not int or number < 0 for number in entry[1:])):
            return None
    return [tuple(entry) for entry in found]


def server_roles(found):
    """Launchers have a descendant here, real servers have none, and whatever
    stands between them is neither."""
    pids = {pid for _word, pid, _start, _parent in found}
    parents = {parent for _word, _pid, _start, parent in found}
    roles = {"launcher": [], "real-server": [], "between": []}
    for entry in found:
        _word, pid, _start, parent = entry
        if pid not in parents:
            roles["real-server"].append(entry)
        elif parent not in pids:
            roles["launcher"].append(entry)
        else:
            roles["between"].append(entry)
    return roles


def judge_connected_removal(label, before, looks):
    """before and every look are (launcher, real server), each (name, pid,
    start) or None. Returns (verdict, which one is left). Both sides are
    judged alike; the combined step treats today as a comparison."""
    if label not in ("today", "changed"):
        raise ValueError("unknown side")
    if not before or any(entry is None for entry in before):
        return "fail", "missing-before"
    if looks.get(LOOKS_S[-1]) is None:
        return "fail", "missing-look"
    left = [name for name, first, now in zip(("launcher", "real-server"), before,
                                             looks[LOOKS_S[-1]], strict=True)
            if now is not None and now[1:] == first[1:]]
    return ("fail", "+".join(left)) if left else ("pass", "neither")


def _still(entries, found):
    """The first of these processes that still runs, as (name, pid, start)."""
    running = {entry[1:3] for entry in found}
    return next((entry[:3] for entry in entries if entry[1:3] in running), None)


def remove_and_look(process, restart, container, port, token, step, label, out):
    """Remove one connected server the way a person does and look at once,
    after 10 and after 60 seconds. Returns the row's (ok, seen)."""
    name = server_name(step)
    if wait_connection(port, token, step) != "connected":
        return False, "not-connected"
    found = processes(process, container, step)
    if found is None:
        return False, "missing-before"
    roles = server_roles(found)
    before = tuple(roles[role][0][:3] if roles[role] else None for role in ("launcher", "real-server"))
    for role in roles:
        for word, pid, start, _parent in roles[role]:
            out(f"removal-before server={name} role={role} process={word} pid={pid} start={start}")
    if None in before:
        return False, judge_connected_removal(label, before, {})[1]
    try:
        status, body = removal_rows.request(port, token, "DELETE", removal_rows.ROUTE + "/" + name, None, 60)
    except (OSError, ValueError, http.client.HTTPException):
        status, body = 0, None
    removed_at = time.monotonic()
    if status != 200 or body != {"status": "removed", "id": name}:
        return False, "remove-unconfirmed"
    looks, others = {}, None
    for after in LOOKS_S:
        time.sleep(max(0, removed_at + after - time.monotonic()))
        now = processes(process, container, step, found)
        if now is None:
            looks[after] = others = None
            out(f"removal-look server={name} after_s={after} result=unreadable")
            continue
        looks[after] = tuple(_still(roles[role], now) for role in ("launcher", "real-server"))
        known = {entry[1:3] for role in ("launcher", "real-server") for entry in roles[role]}
        others = sum(entry[1:3] not in known for entry in now)
        shown = ["yes" if entry else "no" for entry in looks[after]]
        out(f"removal-look server={name} after_s={after} launcher_running={shown[0]} "
            f"real_server_running={shown[1]} other_running={others}")
    verdict, seen = judge_connected_removal(label, before, looks)
    if verdict == "pass" and others:
        verdict, seen = "fail", "other-process"
    if "real-server" in seen:
        after_restart = processes(process, container, step) if restart() else None
        state = "unknown" if after_restart is None else ("yes" if after_restart else "no")
        out(f"removal-restart server={name} left_after_restart={state}")
    return verdict == "pass", seen
