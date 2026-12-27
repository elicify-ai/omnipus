"""Readiness, assignment and read-only cache evidence for connected proof rows."""

import copy
import json
import subprocess
import time
import urllib.error
import urllib.request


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


# The probe never runs a package manager or creates a file. It looks for the
# pinned installed package, not npm's own log (a diagnostic can create a log).
# HOME and XDG_CACHE_HOME are read, never replaced or printed.
CACHE_SCRIPT = r"""
const fs = require('fs');
const path = require('path');
const home = process.env.HOME;
if (!home) { console.log('cache=unknown'); process.exit(0); }
const kind = process.argv[1];
let found = false;
try {
  if (kind === 'echo') {
    const root = path.join(home, '.npm', '_npx');
    if (fs.existsSync(root)) {
      for (const entry of fs.readdirSync(root)) {
        const folder = path.join(root, entry, 'node_modules', '@modelcontextprotocol', 'server-everything');
        const manifest = path.join(folder, 'package.json');
        if (!fs.existsSync(manifest)) continue;
        const pkg = JSON.parse(fs.readFileSync(manifest, 'utf8'));
        const bins = typeof pkg.bin === 'string' ? [pkg.bin] : Object.values(pkg.bin || {});
        if (pkg.name === '@modelcontextprotocol/server-everything' && pkg.version === '2.5.1'
            && bins.some(bin => fs.existsSync(path.join(folder, bin)))) found = true;
      }
    }
  } else {
    const root = path.join(process.env.XDG_CACHE_HOME || path.join(home, '.cache'), 'uv');
    const pending = fs.existsSync(root) ? [root] : [];
    let visited = 0;
    while (pending.length && !found) {
      if (++visited > 30000) { console.log('cache=unknown'); process.exit(0); }
      const folder = pending.pop();
      for (const entry of fs.readdirSync(folder, {withFileTypes: true})) {
        const file = path.join(folder, entry.name);
        if (entry.isDirectory()) pending.push(file);
        else if (entry.name === 'METADATA' && path.basename(folder).startsWith('mcp_server_time-')) {
          const text = fs.readFileSync(file, 'utf8');
          if (/^Name: mcp[-_]server[-_]time\r?$/m.test(text)
              && /^Version: 2026\.12\.25\r?$/m.test(text)) found = true;
        }
      }
    }
  }
  console.log(found ? 'cache=present' : 'cache=absent');
} catch (_) { console.log('cache=unknown'); }
"""


def cache_snapshot(process, target, step, image=False):
    args = (["run", "--rm", "--entrypoint", "node", target] if image
            else ["exec", target, "node"])
    try:
        result = process(args + ["-e", CACHE_SCRIPT, step["answer"]], timeout=30)
    except subprocess.TimeoutExpired:
        return "unknown"
    if result.returncode == 0:
        for state in ("absent", "present"):
            if (result.stdout or "").strip() == "cache=" + state:
                return state
    return "unknown"


def cache_written(before, after):
    return before == "absent" and after == "present"
