"""Explicit-mode TCP controls and observed user-enabled permission changes."""

import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import urllib.error
import urllib.request

import connected
import port_io


# These are observations, not an expectation that enabling changes the result.
OBSERVATIONS = {"enabled", "connected-enabled"}
ROWS = ("off-control", "blocked", "enabled", "web-control", "connected-off",
        "connected-enabled", "reblocked")


class Results(list):
    """The verdicts in order, and each named row's own verdict."""

    def __init__(self):
        super().__init__()
        self.by_row = {}

    def states(self):
        """Row states for the result line. A row with no measurement is not
        judged, which the combined step does not accept on either side."""
        words = {"PASS": False, "OBSERVED": False, "FAIL": "failed"}
        return [("port-" + row, words.get(self.by_row.get(row), True)) for row in ROWS]


def capability(kernel, abi):
    match = re.match(r"^(\d+)\.(\d+)(?:\.|-|$)", kernel or "")
    if match is None:
        return "kernel-unknown"
    if tuple(map(int, match.groups())) < (6, 7):
        return "kernel-too-old"
    if type(abi) is not int or abi < 4:
        return "landlock-unavailable"
    return "ready"


def seen_result(text, connections):
    text = text or ""
    lower = text.lower()
    if "ssrf" in lower or "blocked private" in lower or "private address" in lower:
        return "private-address-refused"
    if any(error in lower for error in ("command blocked", "sandbox policy error", "fork/exec",
                                         "failed to start", "sandbox.run failed", "[command exited with code")):
        return "command-refused"
    lines = [line.strip() for line in text.splitlines()]
    answers = [line for line in lines if line.startswith("PORT-ANSWER=")]
    if answers:
        if any(line in ("PORT-DENIED", "PORT-TIMEOUT", "PORT-CLOSED", "PORT-ERROR") for line in lines):
            return "conflicting-evidence"
        if answers != ["PORT-ANSWER=PORTREADY2338"]:
            return "wrong-answer"
        return "connected" if connections > 0 else "connection-unverified"
    labels = {"PORT-DENIED": "port-denied", "PORT-TIMEOUT": "timeout",
              "PORT-CLOSED": "service-closed", "PORT-ERROR": "connection-error"}
    found = [labels[line] for line in lines if line in labels]
    if found:
        return found[0] if len(found) == 1 and connections == 0 else "conflicting-evidence"
    return "answer-missing"


def judge(row, seen, control, capable, approved):
    if row in ("off-control", "web-control", "connected-off"):
        return ("PASS" if seen == "connected" else "FAIL"), seen
    if not control:
        return "OPEN", "off-control-red"
    if row in OBSERVATIONS:
        return ("OBSERVED" if seen in ("connected", "port-denied") else "OPEN"), seen
    if capable != "ready":
        return "OPEN", capable
    if not approved:
        return "OPEN", "network-not-approved"
    if seen == "port-denied":
        return "PASS", seen
    return ("FAIL" if seen == "connected" else "OPEN"), seen


def api(port, token, method, path, body=None, consent=None):
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
    if consent:
        headers["X-Reauth-Token"] = consent
    request = urllib.request.Request(f"http://127.0.0.1:{port}{path}", headers=headers,
        data=json.dumps(body).encode() if body is not None else None, method=method)
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            return response.status, json.loads(response.read())
    except urllib.error.HTTPError as error:
        error.close()
        return error.code, None
    except (OSError, ValueError, urllib.error.URLError):
        return 0, None


def toggle(driver, port, enabled, restart):
    consent = driver._api_json(port, "POST", "/api/v1/auth/reauth",
        {"password": driver.PROOF_ACCOUNT_PASSWORD}, driver.PROOF_ACCOUNT_TOKEN)
    if not consent or consent.get("status") != 200 or not consent.get("token"):
        driver.out("ports-toggle result=OPEN reason=consent-failed")
        return False
    status, saved = api(port, driver.PROOF_ACCOUNT_TOKEN, "POST", "/api/v1/gateway/god-mode",
                        {"enabled": enabled}, consent["token"])
    if (status != 200 or not isinstance(saved, dict) or saved.get("enabled") is not enabled
            or type(saved.get("restart_required")) is not bool):
        driver.out("ports-toggle result=OPEN reason=toggle-failed")
        return False
    needs_restart = saved["restart_required"]
    driver.out("ports-toggle requested=" + ("on" if enabled else "off")
               + " restart_required=" + ("yes" if needs_restart else "no"))
    if needs_restart:
        status, pending = api(port, driver.PROOF_ACCOUNT_TOKEN, "GET", "/api/v1/gateway/god-mode")
        inactive = (status == 200 and isinstance(pending, dict)
                    and pending.get("enabled") is False and pending.get("persisted") is True)
        driver.out("ports-toggle active_before_restart=" + ("no" if inactive else "unknown"))
        if not enabled or not inactive or not restart():
            return False
    status, state = api(port, driver.PROOF_ACCOUNT_TOKEN, "GET", "/api/v1/gateway/god-mode")
    return (status == 200 and isinstance(state, dict)
            and all(type(state.get(key)) is bool for key in ("enabled", "persisted", "available", "supported"))
            and state["enabled"] is enabled and state["persisted"] is enabled
            and (not enabled or (state["available"] and state["supported"])))


NETWORK_CARD_KINDS = ("network_preflight", "blind_preflight")


def approval_kind(frame):
    if not isinstance(frame, dict) or frame.get("type") != "tool_approval_required":
        return "none"
    args = frame.get("args")
    if not isinstance(args, dict):
        return "other"
    if "adr092_kind" not in args:
        return "ordinary"
    kind = args["adr092_kind"]
    return kind if kind in (*NETWORK_CARD_KINDS, "no_sandbox_ask") else "other"


def approval_refusal(frame, session, agent, command, row=None):
    kind = approval_kind(frame)
    if kind == "none":
        return "no-card"
    if frame.get("session_id") != session:
        return "session"
    if frame.get("agent_id") != agent:
        return "agent"
    args, actions = frame.get("args"), frame.get("offered_actions")
    network_card = kind in NETWORK_CARD_KINDS
    control_card = row == "off-control" and kind in ("ordinary", "no_sandbox_ask")
    if (not (network_card or control_card) or frame.get("tool_name") != "bash"
            or not frame.get("approval_id") or not isinstance(actions, list) or "allow_once" not in actions):
        return "kind"
    if args.get("command") != command:
        return "command"
    if network_card:
        hosts = args.get("hosts")
        if not isinstance(hosts, list) or port_io.HOST not in hosts:
            return "host"
    return "none"


def approval_matches(frame, session, agent, command, row=None):
    return approval_refusal(frame, session, agent, command, row) == "none"


def connected_step():
    return {"name": "connected-port", "kind": "mcp", "server": "proofport", "remote": "probe",
            "answer": "port", "tool": "mcp_proofport_probe", "arg": "port", "value": "5433"}


def configure(driver, data, provider, model, key_ref, api_base):
    if not driver.write_config(data, provider, model, key_ref, api_base, account=True):
        return False
    try:
        config_path = data / "config.json"
        config = json.loads(config_path.read_text())
        config["sandbox"]["tool_policies"]["bash"] = "ask"
        config["sandbox"]["auto_approve"] = True
        config["sandbox"]["tool_policies"]["mcp_proofport_probe"] = "allow"
        config["tools"] = {"mcp": {"enabled": True, "servers": {"proofport": {
            "enabled": True, "type": "stdio", "command": port_io.PYTHON,
            "args": ["-I", "/root/.omnipus/port_stdio.py"]}}}}
        config_path.write_text(json.dumps(config) + "\n")
        (data / "port_stdio.py").write_bytes(Path(__file__).with_name("port_stdio.py").read_bytes())
        return True
    except (OSError, ValueError, KeyError):
        return False


def drive(driver, host_port, container, data, services, port, label, mcp=False):
    token = driver.PROOF_ACCOUNT_TOKEN
    step = connected_step() if mcp else driver.bash_step(label, port_io.command(port, label))
    if mcp:
        state = connected.prepare(host_port, token, step, driver.AGENT_ID)
        if state != "ready":
            return "connected-not-ready", False, "none", "no-card"
    status, session = api(host_port, token, "POST", "/api/v1/sessions", {"agent_id": driver.AGENT_ID})
    if status != 201 or not isinstance(session, dict) or not session.get("id"):
        return "chat-not-created", False, "none", "no-card"
    sid, approved, diagnostic = session["id"], [False], ["none", "no-card"]

    def answer(frame):
        diagnostic[:] = [approval_kind(frame), "kind"]
        if mcp:
            return False
        diagnostic[1] = approval_refusal(frame, sid, driver.AGENT_ID, step["command"], label)
        if diagnostic[1] != "none":
            return False
        status, body = api(host_port, token, "POST", "/api/v1/tool-approvals/" + frame["approval_id"],
                           {"action": "allow_once"})
        answered = (status == 200 and isinstance(body, dict) and body.get("status") == "ok"
                    and body.get("action") == "allow_once")
        approved[0] = answered and diagnostic[0] in NETWORK_CARD_KINDS
        if not answered:
            diagnostic[1] = "no-card"
        return answered

    try:
        with port_io.Chat(host_port, token, driver._ws_send) as chat:
            def execute(prompt):
                return (0 if chat.turn(sid, driver.AGENT_ID, prompt, answer) else 1), ""
            before = services.count(port)
            result = driver.run_step(step, container, data / "sessions", driver.scripted_prompt(step["kind"], step),
                                     local_exec=execute)
            after = services.count(port)
    except (OSError, ValueError):
        return "chat-failed", approved[0], *diagnostic
    _tries, call, text, rc, _ms, _lost = result
    if rc != 0 or call is None or text is None:
        return "call-unverified", approved[0], *diagnostic
    if mcp and not driver.mock_model.mcp_call_offered(call.get("id")):
        return "tool-not-offered", approved[0], *diagnostic
    if diagnostic == ["none", "no-card"] and label not in ("blocked", "reblocked"):
        diagnostic[1] = "none"
    return seen_result(text, after - before), approved[0], *diagnostic


def mode_matches(driver, port, mode):
    status = driver.fetch_sandbox_status(port, driver.PROOF_ACCOUNT_TOKEN)
    if not isinstance(status, dict) or status.get("mode") != mode:
        return False
    return status.get("kernel_sandbox_active") is (mode == "enforce")


def fresh_state(driver, port):
    status, state = api(port, driver.PROOF_ACCOUNT_TOKEN, "GET", "/api/v1/gateway/god-mode")
    if status != 200 or not isinstance(state, dict):
        driver.out("ports-start result=OPEN reason=state-unreadable")
        return False
    for key in ("supported", "available", "enabled", "persisted"):
        if type(state.get(key)) is not bool:
            return False
    driver.out("ports-start " + " ".join(key + "=" + ("yes" if state[key] else "no")
                                          for key in ("supported", "available", "enabled", "persisted")))
    return state["supported"] and not state["available"] and not state["enabled"] and not state["persisted"]


def start(driver, args, pair, mode):
    data = Path("data-ports-" + mode).resolve()
    if data.exists():
        return None
    data.mkdir()
    provider, model, key_ref, api_base = pair
    if not configure(driver, data, provider, model, key_ref, api_base):
        return None
    key, container, port = secrets.token_hex(32), "omnipus-proof-2338-ports-" + mode, driver.free_localhost_port()
    if not driver.seed_credential(args.image, data, key, key_ref, "proof-scripted-" + secrets.token_hex(8), container):
        return None
    if not driver.start_gateway(args.image, data, key, port, container, enforce=(mode == "enforce"), sandbox_mode=mode):
        return None
    if not driver.wait_health(port):
        driver.docker(["stop", container], timeout=60)
        return None
    return port, container, data


def record(driver, results, row, seen, control, capable, approved, card="none", refusal="none"):
    verdict, reason = judge(row, seen, control, capable, approved)
    results.append(verdict)
    if isinstance(results, Results):
        results.by_row[row] = verdict
    driver.out(f"port-row name={row} seen={seen} network_approved={'yes' if approved else 'no'} "
               f"card={card} refusal={refusal} result={verdict} reason={reason}")
    return verdict == "PASS"


def enforced(driver, context, off, services, off_ok, results):
    port, container, data = context
    raw = driver.fetch_sandbox_status(port, driver.PROOF_ACCOUNT_TOKEN)
    abi = raw.get("abi_version") if isinstance(raw, dict) else None
    kernel = os.uname().release
    shown_kernel = kernel if re.fullmatch(r"[0-9][A-Za-z0-9._+\-]{0,100}", kernel) else "unknown"
    driver.out("ports-capability kernel=" + shown_kernel + " landlock="
               + (str(abi) if type(abi) is int and abi >= 0 else "unknown"))
    capable = capability(kernel, abi)
    if (not isinstance(raw, dict) or raw.get("mode") != "enforce"
            or raw.get("kernel_sandbox_active") is not True):
        reason = capable if capable != "ready" else "mode-unverified"
        driver.out("port-row name=blocked card=none refusal=no-card result=OPEN reason=" + reason)
        results.append("OPEN")
        return
    if not fresh_state(driver, port):
        results.append("OPEN")
        return
    seen, approved, card, refusal = drive(driver, port, container, data, services, 5433, "blocked")
    record(driver, results, "blocked", seen, off_ok, capable, approved, card, refusal)

    def restart():
        return (driver.restart_container(container) and driver.wait_health(port)
                and mode_matches(driver, port, "enforce"))

    try:
        if not toggle(driver, port, True, restart):
            results.append("OPEN")
            return
        if not mode_matches(driver, port, "enforce"):
            results.append("OPEN")
            return
        seen, approved, card, refusal = drive(driver, port, container, data, services, 5433, "enabled")
        record(driver, results, "enabled", seen, off_ok, capable, approved, card, refusal)
        seen, approved, card, refusal = drive(driver, port, container, data, services, 443, "web-control")
        record(driver, results, "web-control", seen, off_ok, capable, approved, card, refusal)
        off_port, off_container, off_data = off
        seen, approved, card, refusal = drive(driver, off_port, off_container, off_data, services, 5433, "connected-off", mcp=True)
        connector_ok = record(driver, results, "connected-off", seen, False, capable, approved, card, refusal)
        seen, approved, card, refusal = drive(driver, port, container, data, services, 5433, "connected-enabled", mcp=True)
        record(driver, results, "connected-enabled", seen, connector_ok, capable, approved, card, refusal)
    finally:
        disabled = toggle(driver, port, False, restart)
        driver.out("ports-toggle inactive_after_disable=" + ("yes" if disabled else "unknown"))
        if not disabled:
            results.append("OPEN")
    if disabled and mode_matches(driver, port, "enforce"):
        seen, approved, card, refusal = drive(driver, port, container, data, services, 5433, "reblocked")
        record(driver, results, "reblocked", seen, off_ok, capable, approved, card, refusal)
    else:
        driver.out("port-row name=reblocked card=none refusal=no-card result=OPEN reason=mode-unverified")
        results.append("OPEN")


def run(driver, args, pair):
    """The image id and published Dockerfile are provided by the existing handoff."""
    results, started = Results(), []
    if args.image_kind != "release":
        driver.out("ports-setup result=OPEN reason=published-image-required")
        return 2
    try:
        with port_io.Services() as services:
            off = start(driver, args, pair, "off")
            if off is None:
                raise OSError("control setup failed")
            started.append(off)
            port, container, data = off
            if not mode_matches(driver, port, "off"):
                raise OSError("control mode unverified")
            if not fresh_state(driver, port):
                raise OSError("control state unverified")
            seen, approved, card, refusal = drive(driver, port, container, data, services, 5433, "off-control")
            off_ok = record(driver, results, "off-control", seen, False, "ready", approved, card, refusal)
            active = start(driver, args, pair, "enforce")
            if active is None:
                raise OSError("enforced setup failed")
            started.append(active)
            enforced(driver, active, off, services, off_ok, results)
    except (OSError, ValueError, subprocess.TimeoutExpired):
        driver.out("ports-setup result=OPEN reason=setup-failed")
        results.append("OPEN")
    finally:
        for _port, container, _data in started:
            driver.docker(["stop", container], timeout=60)
    failed, opened = results.count("FAIL"), results.count("OPEN")
    driver.out(f"PORT-RESULT passed={results.count('PASS')} observed={results.count('OBSERVED')} failed={failed} open={opened}")
    driver.out(driver.format_result("release", args.label, args.sha, results.count("PASS"), failed + opened,
                                     opened, set(), rows=results.states(), role="ports"))
    return 0 if results and failed == 0 and opened == 0 else 1
