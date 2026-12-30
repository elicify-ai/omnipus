# All work is a task (#2492)

**Status:** Draft for decisions and review; not authorization to build.

## 1. Open decisions

Only the decided rows of the requirements register are requirements here. An option below is not a default. Do not start a build step that depends on an unresolved row. The design proposals and conditional acceptance cases are included so their effects can be reviewed before a choice is made.

| Requirement | What depends on the decision | Affected sections |
|---|---|---|
| R08 | Remove per-connection depth, retain one global limit of 10, and handle existing settings. | 3, 5, 7–8, 12 |
| R14 | Whether a Board task stays on the Board after admission and completion. | 2, 8–9, 12 |
| R24 | Priority, due date, tags and tries on the form; which priority feeds queue ordering. | 2–3, 7–9, 12 |
| R29 | Retiring stream, second description and action; what to do with existing values. | 5, 7–9, 12 |
| R30 | Workflow-only dependencies and graph; treatment of existing standalone dependencies. | 2, 5, 7–9, 12 |
| R31 | Which fields start expanded and which are behind More options. | 9, 12 |
| R32 | Save and Save and start labels and paths, including failure and any retained draft. | 2, 7–9, 11–12 |
| R36 | Pre-work criteria author and timing; do not treat the proposal as an approved authoring rule. | 2, 7–9, 11–12 |
| R37 | A workflow-level criteria list and conversion of existing workflow criteria. | 3, 5, 7–9, 12 |
| R41 | In-run criteria edits and visible revision history; existing edit restrictions remain until changed. | 2–3, 7–9, 11–12 |
| R46 | Recovery of a running/waiting task; B2 restart tests are specified, not approved for building. | 2, 4, 8–9, 11–12 |
| R48 (partial) | Card, runs, schedules and chats together at the Settings age are the settled portion; uploads, Git copy and child tasks are not. Ownership and preservation of other artifacts need confirmation. | 2, 5–6, 8–9, 12–13 |
| R49 | Eligibility exclusions for live, waiting, blocked and enabled schedules. | 2, 6, 9, 12–13 |
| R50 | Preservation of workspace files, memory, notes and the result in the initiating chat; expired-link behavior. | 6, 9, 12–13 |
| R52 | Always-new recurring chat, last-result handover, old-run-only cleanup and whether the scheduled-only reuse switch is kept. | 2, 4–9, 11–13 |
| R54 | One-time conversion, boot and recovery commands, backup and restore support. | 5, 8, 10–13 |
| R59 | Website login ownership and approval UI; whether #2465 belongs to this change. | 5, 7–9, 11–13 |
| R65 | Automatic retry by origin, attempt settlement and failure reporting. | 2–4, 7–9, 11–12 |
| R66 | Escalation if an agent does not answer in time. | 2, 4, 7–9, 12 |
| R67 | Retention of tasks with Git changes not yet in the project. | 5–6, 9, 12–13 |
| R68 | Question and continuation limits for external workers. | 2–4, 7–9, 12 |
| R69 | Manager cardinality, selection, missing manager, report routing, edit rights and first question recipient. No override to R39, R42, R43, R45 or H04 is approved. | 2–5, 7–9, 12–13 |
| H07 | Open versus Resume from Activity; legacy history and continuation. | 2, 5, 7, 9, 11–12 |
| P10 | Waiting placement and combined finished list details, including rows that cannot show the idle icon by themselves. | 2, 8–9, 12 |

### Scope and source snapshots

One task kind for handed-over work. Assign an agent to a task, not a task to an agent record. A workflow is a separate object composed of tasks. The check is on by default, not another task type. Work too small to hand over stays with the agent and its tools. This is one complete landing, not a series of feature releases; reusable workflows (#2427) follow it. Heartbeat and ordinary chat are not handed-over tasks. Ordinary Stop, Stop All and permission handling retain their existing scope (R01–R07, R51, R53, R55–R56, R60, H04–H05).

Read against release `dbec1bfaf00899cda2df5d41e3399e7003d2d88f`, #2305 / PR #2488 `211f3e04c5148cd9575a6c57a960afe1a351deff`, and #2313 part 1 / PR #2495 `47cc64211e09574bc8395ea27b1de71f52eb920c`. The two PRs are separate source snapshots, not a combined build. Requirements register v1 establishes authority; engine design v5 and screens design v2 guide the solution. B1–B5 and M1–M12 refer to the design review checks. Where implementation and design differ, distinguish today's behavior from proposed behavior. Code and acceptance tests have not been run for this draft.
