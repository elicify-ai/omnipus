Status: In review
ADR: ADR-032-external-agent-workspace-execution.md (amendment below)
Epic: #1969

# Codex helpers under the Omnipus sandbox

## In short

One condition, decided in one place, is used by the first start, the resumed run, the test
message and the command preview of a Codex helper. Two small repairs come with it: a run in
which Codex could not start any command counts as failed, and the settings page says that
helpers on outside command-line programs are not restricted by the Omnipus sandbox.

## 1. The condition

- True only when this process has installed its system-call filter in Enforce mode
  (`pkg/sandbox/seccomp_linux.go::Install`). That filter refuses `mount`, which Codex's own
  sandbox needs. Child processes inherit the filter.
- False with the sandbox off, in Permissive (the filter only logs there), and on macOS and
  Windows. There the helper does not inherit such a filter, so Codex keeps its own sandbox.
- One small function in `pkg/sandbox` reports what is really installed, not what the
  settings say: a changed setting only takes effect after a restart. No new setting and no
  new field on an agent.

## 2. Where it is used: `pkg/agent/runner/driver_codex.go::buildArgs`

| Run | Condition false (unchanged) | Condition true |
|---|---|---|
| First start | `--sandbox workspace-write` | `--sandbox danger-full-access` |
| Resumed run | `-c sandbox_mode="workspace-write"` | `-c sandbox_mode="danger-full-access"` |

- One helper function returns the value for both lines.
- `--ask-for-approval never` stays.
- The filter for an agent's own arguments (`argsafety.go`) stays. A person's own parameters
  under Third-party agents still come last, as today.
- `pkg/gateway/rest_agents.go::listExecutorDefaults` shows the same value (its test compares
  it with the real arguments). The command preview follows, because it uses `buildArgs`.

## 3. "Finished" although nothing could run

- Failed means: at least one command ran, every command ended with a nonzero exit code and
  output beginning with `bwrap:` (the start error of Codex's own sandbox), so none ran, and
  the run otherwise ended cleanly. The driver then sends a fatal error instead of the normal
  end, and the existing path shows the helper as failed.
- This rule follows the sandbox setting the driver gives Codex (section 2): it holds only while
  that setting leaves Codex its own sandbox (`workspace-write`). When the condition of section 1
  is true and the setting is `danger-full-access`, output that begins with `bwrap:` comes from
  the command itself: such a command is an ordinary failed command. A standard parameter that
  switches Codex's sandbox off does not change this setting, so the rule still applies then.
- Text for the person: "Codex couldn't run any command, because its own sandbox can't start
  on this computer."
- Narrower than "all commands failed", on purpose: a command such as `grep` or `test` ends
  with an error code when the answer is simply "no". A helper that then gives the right
  answer has finished.
- On this base the driver did not read command results yet; this change adds reading
  `command_execution` items, and the decision rests on them.

## 4. Texts

- Settings, Sandbox & network, below "writes stay inside the workspace and any folders you
  have mounted" (`SandboxSection.tsx`): "Helpers that run on Claude Code, Codex or OpenCode
  are not restricted by this sandbox. They can read and change any file your account can.
  Only Codex has a sandbox of its own that limits what it can change; on Linux with this
  sandbox set to Enforce, it runs without it."
- `docs/operations/sandbox-limitations.md`, section on outside command-line workers: when
  Codex keeps its own sandbox and when not.

## 5. ADR-032 amendment

> When Omnipus's system-call filter is active in Enforce mode, Codex runs with
> `danger-full-access`, on the first start and on a resumed run. Reason: the filter refuses
> `mount`, so Codex's own sandbox cannot start and every command fails. In every other state
> Codex keeps `workspace-write`. This changes decision 4 and the sentence that Codex retains a
> real boundary: under Enforce it has none, like Claude Code and OpenCode. A protection of
> Omnipus's own around all three is later work (#1897).

## 6. Tests, written first

| # | Test | Red today? |
|---|---|---|
| T1 | Arguments of first start and resumed run, condition true and false (four rows) | the two "true" rows |
| T2 | The condition: Enforce, Permissive, off; setting changed without a restart. In a child process, because the filter cannot be removed again | new function |
| T3 | The refusals of an agent's own arguments that exist today stay as they are. | no, guard |
| T4 | Recorded output, every command ends with `bwrap:`: failed, with the text above | yes |
| T5 | One command ends with exit code 1 and the answer is right: finished. One `bwrap:` failure and one success: finished | no, guards |
| T6 | Defaults and preview show the value that is really used | the "true" rows |
| T7 | Real Codex, Linux, sandbox Enforce, off and Permissive: writes a file in the workspace, commits it, and does it again in a resumed run. Checked on disk. Uses the arguments Omnipus builds, no personal parameter; a stand-in model server, no Codex sign-in | Enforce: yes |
| T8 | Real Codex on macOS, sandbox on: a command runs, and Codex's own sandbox is still on (a write outside the workspace is refused) | unknown, run once |

## Not part of this

Asking for permission (#2303) and any new protection around helpers (#1897).
