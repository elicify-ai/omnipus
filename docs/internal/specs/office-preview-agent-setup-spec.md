# Feature Specification: Omnipus sets up the document preview programs itself (epic #2034, landing 2; work item #2035)

Status: Draft

| | |
|---|---|
| **Created** | 2026-12-01 (Team C lead, plan-spec) |
| **Status** | Draft. Awaits the Chief Architect's short spec check, then the security-lead's spec review, then freeze, then the failing tests. No build before the check (Q38 rule 4) |
| **Epic** | elicify-ai/omnipus#2034, landing 2. Work item elicify-ai/omnipus#2035 "Omnipus agent cannot set up document preview components itself (LibreOffice, PDF renderer); person must run a terminal command" |
| **Founder decisions** | OF5 A, 30 Nov 2026 (add the missing register step as one tool after his approval; install stays with `environment_setup`). Q56 A, 1 Dec 2026 (the wording items ride on an already planned landing). Q57, 1 Dec 2026, his words: "If it can not do it now it needs to be fixed, it is a bug. The environment setup tool Omnipus has was created for the exact purpose; check the specs for that." Q58, 1 Dec 2026, his words: "It does not matter, omnipus needs the capability." |
| **Binding brief** | Chief Architect brief, https://github.com/elicify-ai/omnipus/issues/2035#issuecomment-7305911593 (design and the four points are decided there; this spec settles the four points and does not redesign) |
| **Amends** | `docs/internal/specs/office-preview-spec.md` §3.9 OF-3 context (registration was terminal-only; it is now also an approved agent action) and the open row at line 314 (write folders `ConfiguredWriteRoots` does not list). It does not change OF-3's folder rule |
| **Baseline** | `release/v0.1.1` at `e04061b4c` |

## 1. What this does (plain words)

Today a person has to open a terminal and type `omnipus office register <folder>` (or `omnipus pdf-renderer register <folder>`) before documents preview. The built-in Omnipus agent could find the installed program but was not allowed to run that step.

After this landing, the agent can do it. It asks, a person approves the exact folder, and Omnipus registers the program with the same code and the same safety checks as the person's command. The agent never installs or downloads anything by this route; installing stays with the existing `environment_setup` tool.

## 2. Design (decided by the Chief Architect; restated)

- One new action of the existing `environment_setup` tool: `register` (register a preview program). Inputs: `kind` (`office` or `pdf-renderer`) and `folder`. No new tool, no new screen, no new approval system, no automatic search for installed programs, no new state machine.
- Approval is the normal Ask policy of the tool (never auto-approved, see FR-006). An unattended run (no person to approve) is denied automatically, exactly as the tool denies today.
- The action calls `pkg/preview/component/register.go::RegisterOffice` and `::RegisterRenderer`, the same functions the person's command calls (`pkg/app/internal/components/command.go::registerCommand`). One implementation, never a copy. It runs in the Omnipus server process, not in the sandboxed install job, because the registration record lives in Omnipus's protected data (`system/components`).
- All existing checks stay: the layout and fingerprint checks, the refusal of any folder an agent can write (AD-4), the Linux own-folder rule (office-preview spec §3.9 OF-3), and the supported LibreOffice series (26.8.x).
- The PDF renderer route is two steps: an ordinary `environment_setup` install (download and verification), then the `register` action.

## 3. The four points this spec settles (Chief Architect, blocking his check)

### 3.1 The setup tool's own folders count as agent-writable

Today `pkg/preview/writeroots.go::ConfiguredWriteRoots` does not list the folders a setup job can write (`pkg/tools/environment_setup_runner.go::setupAllowRoots`: the target's installation prefix, cache and tmp), nor the document runtime cache. The office-preview spec leaves this open (line 314, "Unknown, open").

Decision:

- FR-001. The write folders of `environment_setup` (every installation area a setup job can select: prefix, cache and tmp, including those outside the prefix) are added to the write authorities that the registration check and the per-launch check both see. A folder that overlaps one of them is refused with the existing agent-writable message, naming the grant as `environment setup installation area <path>`.
- FR-002. A **finished, published shared generation** (the read and execute runtimes a setup job publishes for later use; `runtimeEnv.ReadExec`) is **not eligible**. Reason: it is the output of an agent-controlled job; the kernel policy makes it read-only for later runs, but the content was written by an agent-run command, so Omnipus cannot tell it from a planted program. Registering from it is refused with the same message. Proven by test T-04 (a published generation is refused) in addition to T-03 (a live prefix is refused).
- FR-003. The write folder list is read at every check (each registration and each launch), as the other authorities are, so a setup target chosen later is covered without a restart.

❓ Unknown, to be settled by backend-lead's reading before the failing tests: the exact accessor that returns the setup areas of every workspace and agent. The spec requires the behaviour (FR-001 to FR-003), not a function name.

### 3.2 Linux: what the agent can register, said plainly

On Linux the own-folder rule (§3.9 OF-3, FR-067) accepts only a folder strictly inside Omnipus's own program folder. A setup job cannot write there (FR-001 does not change that). So:

- FR-004. On Linux, the `register` action can register only a program the Omnipus installer (or a person with access to that folder) already placed inside Omnipus's own folder. It cannot register a LibreOffice or renderer that an agent installed through `environment_setup`; that is refused by OF-3 and by FR-001.
- The tool result says so, in these fixed sentences (voice-checked, to be frozen):
  - Linux refusal, outside own folder (existing OF-3 text, returned unchanged): `office not registered: LibreOffice folder <folder> is outside Omnipus's own folder (<own>); on Linux, Omnipus accepts only a LibreOffice inside that folder. Re-run the Omnipus installer, which puts LibreOffice in <own>/office, or put LibreOffice in a new folder inside <own> and register that folder` (and the matching `pdf-renderer` text).
  - One added sentence, appended by the tool after any Linux own-folder refusal: `An agent cannot install a program into that folder. A person has to run the Omnipus installer or place the program there.`
- Widening OF-3 is **not** part of this landing. It is a separate founder and security question.
- The founder's macOS case (LibreOffice in `/Applications`) is covered: macOS and Windows registration keep their rules (OF-2).

### 3.3 Restart

A program registered after the gateway started is refused until the gateway restarts (Linux, confined; test `TestT128B_RegisteredAfterStartIsDenied`, BR-2.7).

- FR-005. On success, the tool result states that a restart is needed, using the existing restart hint where the existing command prints it (`confinedRestartHint`, only when the command would print it), and otherwise says when it applies. Fixed sentence: `Registered <kind> <version> from <root>. Preview of this program starts working after Omnipus is restarted.` On platforms or models where no restart is needed (the existing `needsRestartHint` is false), the result says only `Registered <kind> <version> from <root>.`
- The agent **may offer** the restart in its reply, but it **never performs** it: restarting stops running work, so a person confirms and does it (the same step as today's hint). No restart tool or action is added by this landing. The agent's offer is its normal chat text, not a new approval.

### 3.4 The approval prompt (one fixed sentence)

- FR-006. The approval a person sees for the `register` action shows exactly this sentence, with `<program>` and `<folder>` filled in (kind spelled `LibreOffice` or `PDF renderer`, folder as given, made absolute and cleaned), and nothing else is required to decide:

  `Omnipus will register <program> from the folder <folder>. Registered programs run outside the sandbox when documents are previewed. Approve only if you trust this folder.`

- The `register` action is **never auto-approved** (not by the auto-approve setting, not by a per-chat toggle), because it widens what runs outside the sandbox. It follows the Ask policy only. ❓ To be confirmed with the security-lead: whether the shipped policy key for the tool stays one key for all actions (then Ask for `register` must be enforced inside the action's approval classification) or whether the action needs its own policy entry. The requirement is the behaviour above, tested by T-09.
- The mechanism that puts this sentence into the approval display (`pkg/gateway/ws_tool_approval.go`, `tools.ApprovalDisplayArguments`) is for backend-lead to name; the sentence is frozen in this spec.

## 4. Behaviour

| Step | Result |
|---|---|
| Agent calls `environment_setup` with `action=register`, `kind`, `folder` | The Ask approval shows the FR-006 sentence |
| Person approves | Server calls `RegisterOffice` or `RegisterRenderer` with the person's gateway context as operator (`RegisteredBy` records `agent <agent id> approved by <user>`), the write authorities of FR-001 plus every other write authority `ConfiguredWriteRoots` lists |
| Person rejects, or nobody can approve (unattended) | Nothing is written. Result: `Not registered: the approval was not given.` (unattended: today's automatic denial text, unchanged) |
| A check refuses | Nothing is written. The result is the refusal text of the register function, returned unchanged, plus FR-004's sentence on a Linux own-folder refusal |
| Success | One audit line (FR-007). Result per FR-005 |

- FR-007. A successful or refused registration writes one audit line through the existing audit log: event `preview_component_register`, `kind`, `folder` as given, `outcome` (`registered` or the refusal reason code), `agent`, `approved_by`. No program contents, no environment values.
- FR-008. `kind` other than `office` or `pdf-renderer`, an empty or relative-with-NUL `folder`, or an unknown extra argument is refused as a bad call before approval is requested. The register functions' own checks run after approval, never replaced.
- FR-009. No special rule for a kind that is already registered: registering again replaces the registration exactly as the person's command does today. One behaviour for both entry points.
- FR-010. The action never runs the program, never downloads, never writes into the folder, and never changes `config.json`.

## 5. Out of scope (stated so nobody builds it)

No Settings screen. No automatic search for installed programs. No new approval system. No new state machine. No restart tool. No widening of §3.9 OF-3. No change to Windows or macOS registration rules. No registering from a published `environment_setup` generation.

## 6. Wording items that ride on this landing (Q56)

Every sentence a person or the agent sees that changes, old and new. All new sentences go through the voice skill before freeze. The "50 MB" wording stays.

| Item | Where | Old | New |
|---|---|---|---|
| 5 | `pkg/app/internal/doctor/preview.go` and every text that tells a person to type `omnipus office register` without a folder | `register the Office preview component with "omnipus office register"` (no folder; the error card and API message in `pkg/preview/office_convert.go::OfficeNotSetUpMessage` and the viewer texts in `src/lib/api/library.office-pdf.test.ts`, `src/components/library/preview/LibraryPdfPreview.test.tsx`) | `Office preview is not set up. Ask Omnipus to set it up, or run "omnipus office register <folder>".` (the `<folder>` placeholder shown literally) |
| 3 | Doctor notice, `omnipus doctor` `WARN-PREVIEW-002` and the not-installed notice | existing texts in `pkg/app/internal/doctor/preview.go` | add one sentence: `Omnipus can set this up for you after you approve it. Ask the Omnipus agent.` |
| 2 | Agent tool descriptions: `preview_document` result when Office is missing (`pkg/preview/service.go`: `Office preview is not installed. Re-run the Omnipus installer ... or register LibreOffice with "omnipus office register" (PDF preview works without it)`) and the `environment_setup` description (add the `register` action) | as quoted | `Office preview is not installed. Ask Omnipus to set it up with environment_setup (action register) after the person approves, or re-run the Omnipus installer. PDF preview works without it.` |
| 1 | Viewer wording F06, F07, F08 (hands-on round 2, landing 1) | ❓ **The three old sentences are not copied here yet**: they come from the hands-on report and are listed in the frozen table before the check closes | to be written with the voice skill. F06 changes the shared PDF error card, so its new text shows for every PDF error |
| 7 | Test only: `TestLibraryOfficePDF_RouteOwnsItsBudget504` guard cleanup | no cancel-and-wait before cleanup on the 150 s guard | cancel the request while the holder is held, wait with a bounded guard, then release (test reviewer, gate low note) |

❓ Open: the F06 to F08 rows (item 1). The table is incomplete until they are filled in; the Chief Architect's check cannot pass it as complete.

## 7. Test plan (failing tests first)

| ID | Test | Level |
|---|---|---|
| T-01 | `register` with `kind=office` and a valid folder calls `RegisterOffice` once with the configured write authorities, and a manifest appears | Unit |
| T-02 | same for `pdf-renderer` and `RegisterRenderer` | Unit |
| T-03 | A folder inside a live setup prefix, cache or tmp is refused (agent-writable) | Unit |
| T-04 | A folder inside a finished published shared generation is refused (FR-002) | Unit |
| T-05 | An unattended call is denied automatically and writes nothing | Unit |
| T-06 | A rejected approval writes nothing | Unit |
| T-07 | Linux, folder outside Omnipus's own folder: refused with the OF-3 text plus FR-004's sentence | Unit (Linux) |
| T-08 | An agent-writable folder from every other authority (`allow_write_paths`, mounts, grants) is still refused | Unit |
| T-09 | The action is never auto-approved: with `sandbox.auto_approve` on, an Ask is still shown for `register` | Unit |
| T-10 | The approval display carries the FR-006 sentence verbatim | Unit |
| T-11 | Success result carries the FR-005 sentences, with and without the restart hint | Unit |
| T-12 | One audit line on success and on each refusal (FR-007), no secrets | Unit |
| T-13 | Bad calls (unknown kind, empty folder, extra argument) refused before approval (FR-008) | Unit |
| T-14 | Real LibreOffice: register from a real install inside the own folder, then preview works after restart (Linux CI) | Integration, listed in `scripts/office-preview-real/real-tests.txt` |
| T-15 | Reachability: the tool is registered with an explicit policy entry for every agent, and the Omnipus agent's tool list contains the action (Definition of Done) | Unit |
| T-16 | The wording table (§6): every old sentence is gone from the code and docs, every new sentence is present, once | Unit |

## 8. Documentation (user-facing, same landing)

`docs/documents.md` ("What previews need": the agent can set it up after approval; Linux limit stated plainly), `docs/library.md` (not-set-up text), `docs/security.md` (what an approved registration allows, what stays refused), `docs/operations/sandbox-limitations.md` (setup folders count as agent-writable). `docs-verifier` audits these against the behaviour.

## 9. Security notes (for the security-lead's spec review)

- The registration record stays in the protected data folder; the agent only asks, the server writes (§2).
- The agent supplies the folder, a person approves it each time, the same register checks run, and FR-001/FR-002 close the case that a folder the agent can still write could be registered and then swapped.
- The approval sentence says the program runs outside the sandbox (FR-006).
- Open for the security-lead: ❓ whether a person's approval of the folder is enough on macOS and Windows, where registration sets no breadth limit (office-preview spec risk row 5); and whether `RegisteredBy` should carry the agent id.

## 10. Traceability (short)

| Requirement | Tests |
|---|---|
| FR-001, FR-002, FR-003 | T-03, T-04, T-08 |
| FR-004 | T-07 |
| FR-005 | T-11, T-14 |
| FR-006 | T-09, T-10 |
| FR-007 | T-12 |
| FR-008 | T-13 |
| FR-009, FR-010 | T-01, T-02 |
| §6 wording | T-16 |
| Reachability | T-15 |
