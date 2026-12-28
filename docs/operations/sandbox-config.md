# Sandbox configuration

The Omnipus process sandbox is configured from the SPA at **Settings → Sandbox & network** (the section shows the active backend, sandbox mode, filesystem model, shell workspace limit, allowed folders and internal network addresses, saved together with **Save changes** after one password prompt). For headless deployments and reverse-proxy hosts where the SPA is not the primary surface, the same fields are editable directly in `~/.omnipus/config.json` under the `sandbox` key. The CLI flag `--sandbox` is a runtime-only override that does not persist.

Note: prior to [ADR-035](../internal/architecture/ADR-035-remove-per-agent-sandbox-profile.md), this section also documented a `default_profile` field (a global fallback for a per-agent `sandbox_profile` setting). Both the per-agent field and its global fallback were removed — new agents no longer have a configurable sandbox profile, so there is nothing left for a default to apply to.

Settings compares each draft with the saved sandbox configuration. A successful sandbox-settings write saves the partial update and attempts to refresh configuration in the running process; this does not mean every operating-system protection was rebuilt. Follow the **Needs restart** badges, the Save outcome and the saved-changes restart banner for the settings you changed. **Sandbox mode**, **Filesystem model**, **Shell workspace limit** and **Allowed folders** carry restart badges; **Internal network addresses** does not: a changed list is in use as soon as the save is confirmed. You can use the in-app restart offer when a gateway restart is needed.

## Config file shape

```json
{
  "sandbox": {
    "mode": "enforce",
    "allowed_paths": [
      "/home/alice/projects"
    ],
    "ssrf": {
      "enabled": true,
      "allow_internal": [
        "127.0.0.1",
        "::1",
        "10.0.0.0/8"
      ]
    },
    "egress_allow_cidrs": [],
    "egress_allow_list": [
      "registry.npmjs.org",
      "*.npmjs.org",
      "*.npmjs.com",
      "github.com",
      "raw.githubusercontent.com",
      "objects.githubusercontent.com",
      "nodejs.org"
    ],
    "max_concurrent_dev_servers": 4,
    "max_concurrent_builds": 2,
    "dev_server_port_range": [18000, 18999],
    "browser_evaluate_enabled": true,
    "skill_trust": "warn_unverified",
    "prompt_injection_level": "medium",
    "audit_log": true
  }
}
```

Field reference (defaults applied by the boot validator when the field is omitted):

| Field | Default | Notes |
|---|---|---|
| `mode` | `enforce` | An omitted or empty value means `enforce`, also in a container. See "Modes" below. |
| `allowed_paths` | `[]` | Extra filesystem paths granted RW (read-write strip applied to `SystemRestrictedPaths`). |
| `ssrf.enabled` | `false` | Activates SSRF protection on gateway-controlled HTTP clients. When on, a provider address is checked on every save, with or without an API key, and a refused address now returns the plain-words 422 texts listed in [Providers and models](../providers-and-models.md). A local provider (Ollama, vLLM, LM Studio, or a custom row on a loopback or private host) is not refused on a local install. |
| `ssrf.allow_internal` | `[]` | Exact IPs, CIDRs, or hostnames exempted from SSRF blocking (`pkg/security/ssrf.go::NewSSRFChecker`). A change needs no restart: from Settings it is in use as soon as the save is confirmed, and an edit of the file counts once the running gateway has picked it up. Browser pages and connections that are already open stay open; the new list counts for the next ones. A removed address stays reachable if another entry still allows it, for example a range or `egress_allow_cidrs`. An entry that is no address, range or host name is not used, and the log names it. The list applies to the checks that read it, and those need `ssrf.enabled` to be on, which is read when the gateway starts. With `ssrf.enabled` off, the built-in browser does not read the list and refuses internal addresses regardless. On the hosted edition only the operator sets this list: it is not editable in Settings, and a `PUT` to the sandbox-config endpoint that changes it returns 403 ("The list of allowed internal addresses is set by the hosting service and cannot be changed here."). Provider address checks are always on there, even with `ssrf.enabled` off. |
| `egress_allow_cidrs` | `[]` | Extra CIDRs added to the SSRFChecker allow-list (`pkg/config/sandbox.go:286-314`). |
| `egress_allow_list` | the seven hosts `registry.npmjs.org`, `*.npmjs.org`, `*.npmjs.com`, `github.com`, `raw.githubusercontent.com`, `objects.githubusercontent.com`, `nodejs.org` (applied when the list is empty) | Hosts that requests sent through Omnipus's local egress proxy may reach. The programs pointed at that proxy are `bash` commands (foreground and background), `environment_setup` runs and the development servers `serve_web` starts. The list adds addresses that the proxy lets through. For a `bash` command it is not a complete limit on the websites the command can reach: an approved network prompt can add others, and a program that does not use the proxy is limited only by the port rules. For an `environment_setup` run or a `serve_web` development server, the list does limit the requests that go through the proxy: nothing else adds addresses there. Being on this list does not skip tool permissions or a shell approval card: with Auto-approve on, a command that names `https://github.com` can still ask for network access. God Mode leaves the proxy out for `bash` and `environment_setup`; `serve_web` development servers keep it. Python package hosts such as `pypi.org` and `files.pythonhosted.org` are **not** on the default list, because the installer ships the document libraries agents need with its document Python; the proxy refuses a download from them, for example an `environment_setup` run's `pip install`, unless you add both hosts here. A leading `*.` matches one or more labels (`*.npmjs.org` matches `a.npmjs.org` and `a.b.npmjs.org`). |
| `max_concurrent_dev_servers` | `4` | Tier 3 `web_serve` dev-mode cap across all agents (`pkg/config/sandbox.go:233`). |
| `max_concurrent_builds` | `2` | Tier 2 `build_static` cap (`pkg/config/sandbox.go:237`). |
| `dev_server_port_range` | `[18000, 18999]` | Inclusive port range for Tier 3 (`web_serve` dev-mode) dev servers only. `bash` (ADR-036 unified the retired `exec`/`workspace_shell`/`workspace_shell_bg` tools into it) has no port-exposure capability — that capability was dropped, not ported, when `workspace_shell_bg` was merged (ADR-036 §3.1). Also feeds the Landlock bind/connect allow-list on ABI v4+. |
| `browser_evaluate_enabled` | `true` (seeded) | Installation-wide switch for `browser_evaluate` (arbitrary in-page JavaScript). **Seeded `true` on a fresh install**; which agents may call the tool is a separate question answered by each agent's tool policy (Mia and Jim both hold a grant on a fresh install). Setting it to `false` is an operator opt-out: while `tools.browser.enabled` is `true`, the tool stays registered and visible to the model, for every agent whose tool policy permits it, but refuses at execution with a message naming `sandbox.browser_evaluate_enabled`. Setting `tools.browser.enabled` to `false` instead removes every browser tool from agents, including `browser_evaluate`. **The only way to turn it off is to hand-edit `config.json`** — neither Settings → Sandbox & network nor the sandbox-config API can express this key. **Saving applies the switch without a gateway restart when hot reload was enabled at startup (`gateway.hot_reload: true`, the default) and the reload succeeds; otherwise, restart the gateway.** Note what the JavaScript runs against: a browser holding your live logins. |

Note: there is no `experimental.workspace_shell_enabled` feature flag. `bash` (ADR-036 unified the retired `exec`/`workspace_shell`/`workspace_shell_bg` tools into it) is registered for every agent regardless of sandbox mode. Who may run it follows the two policy layers: the installation-wide ceiling in `sandbox.tool_policies` is the default for every agent (on a fresh install `bash` is `ask` there), and an agent's own entry can only make it stricter, never looser. To lock `bash` down, set `deny` (or `ask`) globally in `sandbox.tool_policies`, or on one agent. Auto-approve (`sandbox.auto_approve`) is a separate switch, not a policy value: it acts only on a call whose policy resolves to `ask`, and it never turns a `deny` into a run.

## Modes

| Mode | Boot behavior | Runtime behavior |
|---|---|---|
| `enforce` | On Linux 6.7+ (Landlock ABI 4+) first reserve the gateway's loopback egress-proxy port (`127.0.0.1`, port chosen by the OS) so the proxy still has its listener after the bind-port rules apply; then build Landlock ruleset, add rules, `PR_SET_NO_NEW_PRIVS`, `landlock_restrict_self`, install seccomp BPF with `SECCOMP_RET_ERRNO(EPERM)`. | Filesystem violations return `EACCES`; blocked syscalls return `EPERM`. Production default on capable kernels. |
| `permissive` | Build ruleset and add rules. Set `NNP`. **Skip** `landlock_restrict_self` on every kernel, because it would enforce the rules. Install seccomp with `SECCOMP_RET_LOG`. | Policy is computed and audit-logged; nothing is blocked. `permissiveNagBanner` repeats every 60s. |
| `off` | No Apply, no Install. Logs `sandbox.disabled` at WARN. | No kernel enforcement. If `OMNIPUS_ENV=production`, `productionNagBanner` repeats every 60s. |

On Linux, in every mode including `off`, a program without administrator rights under the same account cannot attach to the main Omnipus process as a debugger, and that process writes no core dump if it crashes; if this can't be set, Omnipus starts all the same and logs a warning (`sandbox.harden_gateway_self_failed`). With the sandbox off, this does not protect files that the same account can read.

Source: `pkg/sandbox/sandbox.go:83-102`, `pkg/sandbox/sandbox_linux.go:367-407`, `pkg/gateway/sandbox_apply.go:247-263`.

An empty or missing `sandbox.mode` means `enforce` (`pkg/gateway/sandbox_apply.go::resolveMode`). That is the same on a fresh install and after you saved other sandbox fields, such as an allowed folder, and the same in a container and outside one. Only three things change it: a saved `mode`, the environment variable `OMNIPUS_SANDBOX_MODE`, which outranks the saved one, and `--sandbox`, which outranks both. To turn the sandbox off, save `off`; leaving the field empty does not do it. The mode is what you chose; **Settings → Sandbox & network** shows whether the protection is active.

Omnipus never switches from `enforce` to `permissive` by itself. If the kernel or the container does not offer Landlock, it starts with its own checks only and reports that (see [Boot failure modes](#boot-failure-modes)). If the sandbox is active but the container blocks the system call `openat2`, a shell command that needs it is not started and says why (see [the Docker guide](../docker.md#commands-are-not-started-in-the-container)).

## CLI override

```
./omnipus start --sandbox=enforce|permissive|off
```

The flag is parsed and validated in `cmd/omnipus/internal/gateway/command.go:23-49`. An invalid value (`--sandbox=of`) fails fast with a usage error (exit code 2) before any boot logic runs. The CLI flag takes precedence over the config file unconditionally — useful for one-shot debugging without persisting state. The status endpoint will report `disabled_by: "cli_flag"` when `--sandbox=off` overrode a config value.

## Status endpoints

### `GET /health`

Always returns a `sandbox` sub-object with `{applied, mode, backend}`. `applied` is true only when a kernel backend actually enforced the policy; on the application-level fallback `applied` is false even when `mode` is `enforce` or `permissive`. Additional fields are conditionally present: `disabled_by` (when `mode=off`), `audit_only` (when permissive), `landlock_enforced` and `seccomp_enforced` (when true). The closure that builds the response is in `pkg/gateway/sandbox_apply.go:471-497`; values are computed once at boot and never change.

Example payload (mode=enforce on Linux 6.8 with Landlock ABI v4):

```json
{
  "status": "ok",
  "sandbox": {
    "applied": true,
    "mode": "enforce",
    "backend": "landlock-v4",
    "landlock_enforced": true,
    "seccomp_enforced": true
  }
}
```

Example payload (mode=off in development):

```json
{
  "status": "ok",
  "sandbox": {
    "applied": false,
    "mode": "off",
    "backend": "landlock-v4",
    "disabled_by": "config"
  }
}
```

### `GET /api/v1/security/sandbox-status`

Admin-authenticated (`a.withAuth`, registered at `pkg/gateway/rest.go:2407`). Returns the full backend description plus the gateway-owned `ApplyState` and the count of installed bind-port rules. Handler: `pkg/gateway/rest_security_wave5.go:28-71`.

Example payload (mode=enforce, ABI v4, dev-server range 18000-18999):

```json
{
  "backend": "landlock-v4",
  "available": true,
  "kernel_level": true,
  "abi_version": 4,
  "blocked_syscalls": [
    "bpf", "delete_module", "finit_module", "init_module",
    "kexec_load", "mount", "perf_event_open", "pivot_root",
    "ptrace", "reboot", "swapoff", "swapon", "umount2"
  ],
  "seccomp_enabled": true,
  "landlock_features": ["truncate", "refer", "net_bind_tcp", "net_connect_tcp"],
  "policy_applied": true,
  "mode": "enforce",
  "landlock_enforced": true,
  "seccomp_enforced": true,
  "bind_ports_count": 1000
}
```

Field semantics are in `pkg/sandbox/sandbox.go:733-769`. `connect_ports_count` was removed in v0.1 (A1.3) because the kernel never enforced connect-port rules in earlier builds; the field has been deliberately not advertised.

## Boot failure modes

The exit-code contract is in `cmd/omnipus/internal/gateway/command.go:34-36` and `pkg/gateway/sandbox_apply.go:50-54`.

### Exit 78 (`EX_CONFIG`)

Apply or Install failed on a kernel that claims Landlock support (`linuxApplier` type assertion succeeded) for a reason other than a right the kernel does not know — a malformed rule, a net-port rule the kernel rejects, or a `restrict_self` failure. The error path in `pkg/gateway/sandbox_apply.go:389-406` returns a `SandboxBootError` and the gateway main loop exits before any HTTP listener binds (the one thing opened earlier is the loopback egress-proxy reservation, which is released on failure). External TCP probes see `ECONNREFUSED`, not HTTP 503.

A ruleset rejection caused by a right the kernel does not know is **not** exit 78 — it degrades to application-level enforcement instead (see the note below).

### Exit 1

Any other boot failure (credential unlock, config load, port already in use, etc.).

### Exit 2

Usage error (invalid `--sandbox` value).

Graceful degradation is **not** a failure. Omnipus boots to completion with application-level enforcement instead of exiting in two cases: an operator asks for `enforce` on a pre-5.13 kernel, or the kernel's Landlock version does not know a right Omnipus requested. Both get a `FallbackBackend`, a `sandbox.degraded` WARN in the log naming the kernel's Landlock ABI, and `/health` reporting `applied: false`. See [sandbox-limitations.md](sandbox-limitations.md).

## Restart-required UX

See the start of this page: Settings shows **Needs restart** badges on **Sandbox mode**, **Filesystem model**, **Shell workspace limit** and **Allowed folders**, and offers a restart after saving them. **Internal network addresses** carries no restart badge, because a changed list is in use as soon as the save is confirmed.
