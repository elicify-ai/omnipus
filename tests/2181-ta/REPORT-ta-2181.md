# REPORT — #2181 delegation control, failing tests (test author lane)

Lane: #2181 tests  Author model: GLM (claudez)  Checker model: (lead assigns)  Commit: lane head a5038f590 (branch teamb/2181-tests; the report commit below is the lane's last commit)

Worktree: /workspace/scratch/2181-tests, branch teamb/2181-tests. Product under test = release
f3b441f5597ce0ccb8952f6a054058db51fa5b39 (spec commit 5f2d6591436a3dc3dd15d8bb887e0b82c332df5b
on top). Every run below went through the build runner (`heavy --runner b --output …`), one
narrow `-run` per invocation, `-p 1`, tags `goolm,stdjson`.

## What was written (spec §11 tests)

| # | Test | File | Traces to | Red on release? |
|---|------|------|-----------|-----------------|
| 2 | TestDelegateQueuedText_NoStopAdvice | pkg/agent/delegate_queue_text_2181_test.go | US-1 AS-1, FR-001/002, SC-001 | YES |
| 3 | TestDelegateDescription_StopAllNamesTree | pkg/tools/delegate_2181_test.go | US-1 AS-2, FR-003 | YES |
| 7 | TestDelegateQueuedText_MemoryNamed / _ConfiguredLimitNamed | pkg/agent/delegate_queue_text_2181_test.go | US-3, FR-007/008/009, SC-001 | YES |
| 8 | TestExecutePlanNote_NoInventedQueue | pkg/tools/plan_note_2181_test.go | US-5, FR-013 | YES (rows 1+3; row 2 BLOCKED — see Q1) |
| 9 | TestAttendance_WhoStartedRoot_Table | pkg/agent/attendance_2181_test.go | US-4, FR-011/012/019 | YES |
| 9b | TestAttendance_OpenApprovalKeepsWaiting | pkg/agent/attendance_2181_test.go | US-4 AS-5, FR-022 | YES |
| 9c | TestAttendance_ScheduledRootHandBackStaysUnattended | pkg/agent/attendance_2181_test.go | US-4 AS-6, FR-021 | PASS on release (round 9, 0.10 s — pins unchanged behaviour) |
| 9d | TestAttendance_OrdinaryChatHelperUnchanged | pkg/agent/attendance_2181_test.go | US-4 AS-7 | deliberate pass on release (pins unchanged behaviour) |
| 10 | TestSteerDuringRedirect_DeliveredOnceNotFailed (-race -count=3) | pkg/agent/steer_redirect_2181_test.go | US-6, FR-014/016, SC-003 | row 1 YES (RED 3/3); row 2 PASS pin; row 2b (the loss window, forced) PASS on release with evidence — round 8g |
| 11 | TestSteerDuringRedirect_NoInternalErrorText | pkg/agent/steer_redirect_2181_test.go | US-6 AS-2, FR-015 | PASSED on release round 5 (regression guard — the fix must keep it green) |
| 12 | TestHandBackKeepsUnattended_875 | pkg/agent/attendance_2181_test.go | US-7 AS-1, FR-017 | PASSED on release round 5 (0.09 s) — the hand-back keeps the run unattended on f3b441f5; lead adjudicates against #875 |
| 13 | TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth | pkg/agent/chat_origin_2181_test.go | US-4 AS-3, FR-020 | 13.1–13.3 PASS (pins); 13.4/13.5 RED (FR-020: helper's plan carries its own session, not the person chat); 13.6 RED (CA-B4-4) — all decided round 9 |
| #1231 | TestMessageToStoppedHelper_StoredOnce_1231 (+ the restart variant) | pkg/agent/steer_stored_once_1231_test.go | issue #1231 + the sweep report + CA ruling 10 Dec 22:25Z | row 1 RED (stored count 2); restart variant PASS on release with evidence (round 11) |

Not written now (per brief): tests 0, 1, 4, 5, 6 (B9 on hold) and 14 (needs #1604/#2117).

## Red proof (saved runner logs)

| Run | Script | Log | Result |
|-----|--------|-----|--------|
| round 1 (tests 2/3/7, first CA text) | scratch-ta/red-b3b2.sh | out-2181-ta-red/ | tools exit=1, agent exit=1, vet exit=0/0 — commit 047b5f84f8d39da12113b2cd278533ff51c700d8 |
| round 2 (re-aims, CA exact texts, test 8, attendance v1) | scratch-ta/red-b4b7.sh | out-2181-ta-red2/ | tools exit=1, agent exit=1, vet exit=0 |
| round 3 (attendance fixes, tests 10/11/13) | scratch-ta/red-b4c.sh | out-2181-ta-red3/ | ABORTED at vet (exit 90, nothing ran): `vet: pkg/agent/chat_origin_2181_test.go:61:2: "os" imported and not used` |
| round 3b (steer row-1 final wording) | scratch-ta/red-b4c2.sh | out-2181-ta-red3b/ | ABORTED at vet (exit 90, nothing ran): `vet: pkg/agent/steer_redirect_2181_test.go:79:2: "os" imported and not used` |
| round 4 (teardown fix for tests 2/7; all remaining files final wording) | scratch-ta/red-b4-final.sh | out-2181-ta-red4/ | vet exit=0; redirect3p exit=1; attendance exit=1; steer10-race exit=1; steer11 exit=1; chatorigin exit=1; queuetext exit=1 |
| round 5 (re-run after the round-4 fix set) | scratch-ta/red-b4-final2.sh | out-2181-ta-red5/ | vet exit=0; redirect3p exit=1; attendance exit=1; steer10-race exit=1 (3/3 iterations, 0 DATA RACE); steer11 exit=0 (PASS — the documented may-pass regression guard); chatorigin exit=1; queuetext exit=1 (0.16/0.11/0.05 s, zero TempDir errors) |
| round 6 (final files + plan_note + the #1231 test) | scratch-ta/red-b6.sh | out-2181-ta-red6/ | vet exit=0; redirect3p/attendance/steer10-race/chatorigin/queuetext/plan_note/stored_once_1231 exit=1; steer11 exit=0 (PASS); zero TempDir errors |
| round 7 (attendance criteria shapes; chat-origin dod) | scratch-ta/red-b7.sh | out-2181-ta-red7/ | vet exit=0; attendance exit=1 (StartTaskNow rows still stall — see below); chat-origin exit=1 (13.1/13.2/13.3 PASS, 13.4/13.5 stall, 13.6 red on its oracle) |
| round 8 (steer rows 1/2/2b under -race -count=3) | scratch-ta/red-d8.sh | out-2181-ta-red8/ (+ -stale-sync) | exit=1, but the run log shows rows 1/2 ONLY (row 1 failing at :375 = the pre-2b copy) — 2b never executed; first believed a stale runner sync (see the correction below: the real cause was the wrong anchor) |
| round 9 (attendance non-fatal settle; chat-origin dod judgment removed) | scratch-ta/red-c9.sh | out-2181-ta-red9/ | vet exit=0; attendance exit=1 (every row on its own oracle, 11.2 s total); chatorigin exit=1 (13.1–13.3 PASS; 13.4/13.5/13.6 red on their oracles) |
| round 10 (the #1231 file, both rows) | scratch-ta/red-c10.sh | out-2181-ta-red10/ | vet exit=0; stored-once red (stored 2, `-instruction-` duplicate); restart-variant observables 2+3 PASS on release, observable 1 failed on the loop's injected "## Current Time" scaffolding — see the correction below |
| round 8 attempts | scratch-ta/red-d8.sh | out-2181-ta-red8/ (+ -stale-sync), out-2181-ta-red8b/ (+ -aborted-vc) | runner-c attempt: queued out, dispatcher 409, local fallback refused (exit 75, nothing ran); first runner-a run compiled a stale sync WITHOUT row 2b (logs preserved); second aborted at vet on a mid-edit sync (exit 90, nothing ran) |
| round 11 (the #1231 file, reshaped observable 1) | scratch-ta/red-c10.sh | out-2181-ta-red11/ | vet exit=0; stored-once RED (stored 2, duplicate `-instruction-` id); restart-variant PASS (3.08 s) — all three ruling observables hold on release |
| round 8c (steer rows 1/2/2b, fresh sync) | scratch-ta/red-d8.sh | out-2181-ta-red8c/ | exit=1, but ANOTHER stale sync: rows 1/2 only (:375 = the pre-2b copy), runner a |
| round 8e (lead's stale-copy workaround: fresh worktree /workspace/scratch/2181-tests-r8e at 30a42b8f2 + the two copied test files; the script's marker.log carries the steer file's sha256 369aa9aa… and the row-2b source count, and the run log's row_2b count, so the log proves which copy ran) | scratch-ta/red-r8e.sh | 2181-tests-r8e/out-2181-ta-red8e/ | marker: sha256 369aa9aa… = the CURRENT working copy, row-2b source count 1 — yet run-log row_2b count 0 and row 1 fails at :375 → the runner was never stale; the 2b subtest was anchored in test 11, which the -run filter never selects (see the correction below) |
| round 8f (2b rerun after moving the subtest into test 10; steer sha256 e6d52759…; same fresh worktree, new script red-r8f.sh, marker unchanged in shape) | scratch-ta/red-r8f.sh | 2181-tests-r8e/out-2181-ta-red8f/ | marker: sha e6d52759… current, row_2b RUN-lines 10 — 2b RAN, but the suite hit the 45 m timeout: row 2b DEADLOCKED (see the correction below); exit=1 with a `panic: test timed out after 45m0s` dump |
| round 8g (2b rerun after replacing the Once barrier with an atomic CAS; steer sha256 4f63e3fc…; -timeout 20m; same fresh worktree) | scratch-ta/red-r8g.sh | out-2181-ta-red8g/ (copied from 2181-tests-r8e/, originals kept) | marker: sha 4f63e3fc… current, row_2b RUN-lines 30; 108 s total; row 1 FAIL 3/3, row 2 PASS 3/3, **row 2b PASS 3/3** (0.39–0.42 s each), 0 DATA RACE — the deadlock is gone and the window verdict is PASS-on-release (see below) |

The lead identified the repeated stale steer-file syncs as a known runner issue (since 4 Dec,
cause unknown): a runner may keep running an old copy of a re-synced folder. Rounds 8 (runner b)
and 8c (runner a) both compiled the same pre-row-2b copy (row 1 failing at :375), while newly
added files synced fresh — the proven workaround is a fresh worktree at a new path with a version
marker in the script; the old folders are kept (out-2181-ta-red8-stale-sync/, -aborted-vc/).

**Correction (round 8e's marker found the REAL cause — not the runner):** the version marker
proved the runner compiled the CURRENT file (sha256 `369aa9aa…` matches the working copy, and the
source contains the row-2b test name) yet row 2b never ran — because my Edit had anchored the 2b
subtest into the WRONG test function: `TestSteerDuringRedirect_NoInternalErrorText` (test 11,
whose fence row ends with the same `releaseAll + sr2181AwaitLanded + requireParentClean` sequence
test 10's rows end with), while every round-8 script `-run`s only
`^TestSteerDuringRedirect_DeliveredOnceNotFailed$` (test 10). No sync was ever stale. The 2b block
has been moved into test 10 (gofmt + brace-balance clean; vet before the rerun), and the
fresh-worktree + marker practice stays — it is what caught this. Rounds 8/8b/8c/8d are superseded
attempts of a mis-placed row, not evidence about the runner; 8d's runner-c copy-back also failed
to land (5 files, no local directory — noted, not chased).

**Correction (round 8f — my barrier design deadlocked; test-side, no product change involved):**
once 2b actually ran, the suite hung the full 45-minute budget. The panic dump's stacks show the
cycle exactly: the steer goroutine (executeSteer → steerReviveStopped → reviveStoppedSession →
hook, steer_redirect_2181_test.go:512) entered the hook first, closed `entered`, and blocked on
`<-release` **inside** the `sync.Once` closure — holding the Once's internal mutex. The test
goroutine then ran the resume half (sr2181ResumeHalf → reviveStoppedSession → hook at :512, seen
in goroutine 61's stack inside `sync.(*Once).doSlow`): `Once.Do`'s second caller cannot no-op
until the first caller's closure RETURNS, and that closure only returns after the resume half
completes — a textbook self-deadlock. The bounded `select` waits never execute because the test
goroutine blocks inside `sr2181ResumeHalf` itself, before any of them. Fix (round 8g): the
barrier is an `atomic.CompareAndSwapInt32` — the first caller parks, every later caller passes at
once; no shared mutex. The old `once sync.Once` field the stacks pointed at is gone. No product
file touched; the fixture's wait discipline (bounded selects + `t.Fatal`) was already in place
and is unchanged.

**Correction (oracle shape, round 10):** the restart-variant row's observable 1 as written — "the
latest user-role message carries the new message" — can never hold on ANY code, fixed or release:
the loop injects a `## Current Time` line as the literal last user message of every request
(round 10's failure shows exactly that line). The ruling's "the new message as the latest user
input" therefore means the latest CONTENT input; the assert now skips the scaffolding prefix and
prints the actual content input on failure. Observables 2 (no re-run instruction) and 3 (the old
call issued exactly once) PASS on release f3b441f5 — the restart-variant row may end up a PASS
with evidence, which the lead explicitly allowed; round 11 decides.

### Round-9 outcome (final red map for tests 9/9b/9c/9d/12 and 13)

- Test 9 table: 4 attended rows red on `no approval was raised … US-4/FR-011/FR-012 require a
  person-started root to ask a person`; 2 unattended rows red on FR-019's command naming
  (`the refusal must name the exact command "ls /data"` over release's refusal naming the tool and
  the ask rule but not the command).
- Test 9b: red on its SETUP (`no approval was raised (case (a) missing on release)`) — the Given
  cannot be constructed on release.
- Tests 9c/9d/test 12: PASS (documented pins of unchanged release behaviour).
- Test 13: 13.1–13.3 PASS (release already carries the person chat into the main agent's
  plan/task records); 13.4 `helper B's plan.SourceChatID = "", want the person chat "chat-2181-x"`;
  13.5 the same at depth 2; 13.6 `the helper's task.OriginSessionID = "session_…", want EMPTY`.

### Round-7 findings and fixes (all test-side)

1. Chat-origin 13.1/13.2/13.3 now PASS (the criteria/dod object shape was the fix). 13.6 turned a
   **genuine red on its own oracle**: release writes a session origin into a scheduled run's task
   (`row 13.6: the helper's task.OriginSessionID = "session_…", want EMPTY — a scheduled run has no
   person chat origin (CA-B4-4)`), exactly what FR-020/CA-B4-4 forbid. 13.4/13.5 stalled because the
   scripted helper create_plan carried `dod[0].judgment` — an unexpected property the create_plan
   arg schema rejects ("property \"dod[0]\": unexpected property \"judgment\""); removed.
2. The attendance StartTaskNow rows still never reached terminal even with a 48-response tail
   (round 7 measured 42 calls, zero dry errors): release's StartTaskNow failure path after the
   denial leaves the task in_progress — `goal: dropping a failed-run outcome — the task left
   in_progress first (Stop landed); not restarting`. Terminal is a SETUP convenience of my fixture,
   not the row oracle, so `att2181AwaitRunFor` now waits a bounded non-fatal window for either
   terminal or the row's decisive observable (the raised approval / the denial payload) and lets
   the row's own oracle asserts decide — round 9 re-proves.

### Round-5 findings and fixes (all test-side; visible corrections)

1. **Correction: my test-10 row-2 oracle was wrong, not the release.** Round 5 failed row 2 with
   "the generation moved by 0, want exactly 1". Reading `SteerCanceller.reviveWithExecution`
   (pkg/agent/steer_cancel.go) shows a LANDED stopped record revives as a **same-generation
   continuation** (`rec.State = LifecycleQueued`, no `Generation++` — only the TERMINAL branch mints
   G+1), so "generation advanced exactly once" can never hold after a redirect resume of a stopped
   helper. Both rows now pin the spec invariant instead: the generation never moves again **after the
   redirect's own revival** (captured `postResumeGen`, shape-independent). Row 1's red
   (revived=false at steer_redirect_2181_test.go) stands unchanged. The stale oracle cost one runner
   round; the fix was made before any commit so no false red entered the record.
2. Chat-origin fixture bugs (round 5 SETUP failures, all fixed): the scripted `create_task` args
   lacked the release-required `criteria` and `dod` (pkg/tools/task.go::Execute's two gates); the
   seeded delegation edges used the invalid mode `"background"` (the store's vocabulary is
   direct/task — the same round-4 attendance bug, now fixed in this file too); row 13.6 scripted
   helper-b without registering it.
3. Attendance fixture bug (round 5): the StartTaskNow rows' shared scenario went dry after release's
   denial-driven retries ("LLM call failed after retries: fallback: unclassified error") and the rows
   died at `att2181AwaitRun`'s terminal wait instead of their oracle. The table scenario now carries
   eight text finals so every row's run reaches its end; the oracle asserts are unchanged.
4. The shared steer provider now records every Chat request (`sr2181ParkedProvider.AllRequests`),
   needed by the #1231 test's revived-turn delivery assert.

### Lead question on test 10 row 2, and the new row 2b

The lead relayed the developer's reading: a REAL loss window exists where the steer action has
already read the helper as STOPPED, then the redirect revives it, and the steer's own revive then
runs on a live record and fails ("could not be revived", pkg/tools/delegate_followup.go::
steerReviveStopped) — the steer is lost. The lead asked whether my row 2 reaches that window.

**Answer: it does not.** My row 2 sends the steer only after the redirected turn is already live
(prov.awaitEntered2181(2) precedes the steer), so it exercises the normal live-queue path — the
developer is right, and row 2's pass on release says nothing about the window.

**Row 2b added** (same file, same commit as test 10): it forces the exact interleaving
deterministically with NO product change, via the CA-sanctioned test seam
`reviveBeforeReservationTestHook` (pkg/agent/steering.go, nil by default,
decisions/2026-12-04-ca-l4-test-seams.md) — the seam sits after the steer's revive has observed
the landed stopped record and before it appends the instruction, exactly inside the window. The
hook suspends the steer's revive (own goroutine; every require on the test goroutine), the
redirect's revival then lands and the redirected turn goes live, and releasing the hook resumes
the steer's revive on the live record. The oracle is unchanged (US-6 AS-1): the steer delivered
exactly once, the redirect instruction not lost, no second revival (generation captured before
the turns finish), the helper not failed, no internal error text. Red proof attempt: rounds 8–8g.

**Round-8g verdict for row 2b: PASS on release, with evidence** (the same category the lead
allowed for the restart variant). The window itself is proven to open: the seam fatal never fires
(0 occurrences of "never reached the reservation seam" in out-2181-ta-red8g/steer10-race.log) —
the steer's revive provably read the landed stopped record and was suspended mid-revive BEFORE
the redirect's revival ran, and the redirected turn went live before the steer resumed (that is
the fixture's ordering guarantee, not a race). Release then STILL delivers the steer exactly
once: its revive, resumed on the live record, does not fail with "could not be revived" — the
helper's log shows the normal steering path taking over (`interrupt_received …
interrupt_kind=steering source=Steer` → "Steering arrived after direct LLM response; continuing
turn" → `steering_injected`, content_len=28 = the steer text, on the redirected turn
sr2181-helper-turn-2), 3/3 iterations, 0 DATA RACE, the redirect instruction not lost, the
generation never moving, the helper never failing. The developer's predicted loss does not occur
on f3b441f5 under the deterministic interleaving; this row now pins that behaviour under -race
exactly as row 2 pins the live-path interleaving.

### Commit log (this lane, in order)

| Commit | Content | Red evidence |
|---|---|---|
| 047b5f84f | tests 2, 3, 7 (first CA text) | out-2181-ta-red/ |
| 7677ab323 | tests 2/7 teardown-order fix + CA 20:18Z exact texts + launcher re-aim | out-2181-ta-red4/queuetext.log, out-2181-ta-red2/tools.log |
| 23eed4293 | redirect-3P re-aim (authorisation 2) | out-2181-ta-red4/redirect3p.log |
| a3146aa38 | test 8 plan_note (rows 1/3 FR-013 red, row 2 BLOCKED) | out-2181-ta-red6/plan_note.log |
| 884fc2fca | tests 9/9b/9c/9d/12 attendance (+ the non-fatal settle wait) | out-2181-ta-red9/attendance.log |
| 30a42b8f2 | test 13 chat origin (13.4/13.5 FR-020, 13.6 CA-B4-4) | out-2181-ta-red9/chatorigin.log |
| 33c3fa152 | steer file (test 10 rows 1/2/2b + test 11 + shared provider; row 2b barrier = atomic CAS after the 8f Once deadlock) | out-2181-ta-red6/steer10-race.log (rows 1/2) + out-2181-ta-red8g/ (2b PASS pin + row 1 re-proven 3/3 -race) |
| 0d0cda1fc | #1231 stored-once rider (row 1 red; restart variant PASS with evidence) | out-2181-ta-red6/stored_once_1231.log + out-2181-ta-red11/stored_once_1231.log |
| a5038f590 | evidence: every round's saved runner logs + the version-marked scripts (R6; nothing deleted) | the receipts themselves (out-2181-ta-red2…red11, red8e/8f/8g, scratch-ta/) |
| (this commit) | this report, final | — |

### Lead addition mid-turn: the #1231 stored-once rider

The lead ordered (queued after round 5 and the planned commits): write
`pkg/agent/steer_stored_once_1231_test.go` — sending ONE message to a STOPPED helper (the composer
revive path) stores exactly ONE user entry and delivers the text exactly once into the revived
turn's provider request. Oracle: the closing-sweep report and issue #1231, never the code. Note: the
lead's named report `1231-validator-opus-1-2026-12-10.md` was NOT present in
closing-sweep-2026-12-10/results/; the directory holds `1231-tester-sonnet-3-2026-12-10.md` (the
FAIL evidence the lead relayed: browser entry at 21:10:41.256Z + `-instruction-` entry at .263Z,
7 ms apart), which is the oracle used. Its red proof rides round 6; its test-only commit follows the
planned commits, as ordered.

**Restart-variant row added (CA ruling 10 Dec 22:25Z, relayed; second lead addition).**
`TestMessageToStoppedHelper_InterruptedToolCall_1231` — a helper stopped while its last turn sat
INSIDE a long tool call (a test-only bash stub that blocks until the stop cancels it, standing in
for `bash sleep 600`), then one message revives it. The three ruling observables: (1) the revived
turn's provider request carries the NEW message as the latest user input; (2) no instruction to
re-run the old call (the old command text appears nowhere in the request); (3) the old tool call
is not issued again (exactly one execution — the interrupted one). The lead's named
restart-variant validator file was not present in closing-sweep results/ when the row was written
(the sweep's #1231 record — shard-02.tsv "Replying to a revived helper stores the message twice",
unsure-all.tsv "Needs a test" — is the closest stored evidence); the relayed ruling text is the
oracle used. Red proof: round 10 (same file, same commit as row 1).

**Round-11 verdict for the restart variant: PASS on release, with evidence** (the lead explicitly
allowed "prove it red, or say PASS on release with evidence"). Out-2181-ta-red11/stored_once_1231.log
records `--- PASS: TestMessageToStoppedHelper_InterruptedToolCall_1231 (3.08s)` on f3b441f5: the
revived turn's latest content user input carries the new message; no message in the request carries
the old command; the blocking bash stub executed exactly once (the interrupted call only); the run
ended healthy with the reply to the new message. Release already answers a message into a
tool-call-interrupted stopped helper without resuming the cut-off call. Row 1 (stored-once) stays
RED for the issue's exact defect.

Per-test red reasons (quotes from the logs):

- **Test 2** `TestDelegateQueuedText_NoStopAdvice` — out-2181-ta-red4/queuetext.log, two failures, both the
  text oracle on release's actual queued line
  `"Queued because the concurrency limit 1 is in use; queue position 1. Use delegate(action=\"stop_all\") with session_id=\"…\" to stop this queued session."`:
  1. `want the CA-ruled exact sentence "Queued because the concurrency limit 1 is in use; queue position 1. It starts by itself when a slot frees; you do not need to do anything."` (CA 20:18Z sentence (a), delegate_queue_text_2181_test.go::assertQueuedNoStop2181);
  2. `queued text contains stop advice … FR-001 forbids ANY stop advice in the queued result and SC-001 counts stop_all occurrences` (delegate_queue_text_2181_test.go::assertQueuedNoStop2181).
- **Test 7** `TestDelegateQueuedText_MemoryNamed` (kinds high + unmeasurable) — release queues on the
  configured limit (no memory binding): actual `"...concurrency limit 2 is in use; queue position 1. Use delegate(action=\"stop_all\")…"`,
  want CA sentence (b) `"Queued because memory on this computer is low or cannot be measured, so at most 2 helpers run at a time (concurrency limit 8); queue position 1. It starts by itself when a slot frees; you do not need to do anything."`
  `TestDelegateQueuedText_ConfiguredLimitNamed` — same shape at limit 2 (US-3 AS-2).
- Test 3: see round 1 (unchanged since; FR-003 description tree).
- **Test 8** (round 6, out-2181-ta-red6/plan_note.log): rows 1 and 3 red on the invented queue
  claim — release's actual note is `"approved; queued behind cap — the engine promotes it to
  running under the global concurrency cap when a slot is available"` (and the already-approved
  variant), forbidden by FR-013; row 2 is the loud `BLOCKED` fatal (open question Q1).
- **Test 9/9b/9c/9d/12** (round 6): (c)-scheduled red exactly on FR-019's command naming
  (`the refusal must name the exact command "ls /data"` over release's refusal, which names the
  tool `bash` and the ask rule but not the command); calendar (a) and plan-member (a) red at
  `no approval was raised … US-4/FR-011/FR-012 require a person-started root to ask a person`;
  9b red on its SETUP (`no approval was raised (case (a) missing on release)` — the Given cannot
  be constructed); 9c, 9d and test 12 PASS (documented pins of unchanged release behaviour; test
  12's pass means the #875 hand-back defect is not reproducible on f3b441f5 — lead adjudicates).
  The StartTaskNow rows still died at the `att2181AwaitRun` terminal wait in round 6 (release's
  unattended denial keeps such a run turning — ~20 turns measured — exhausting any fixed
  scenario tail); round 7 re-proves them with a 48-response tail.
- **Test 10** (round 6, -race -count=3): row 1 red 3/3 on `revived=false — the steer consumed the
  stopped state with its own revival and the redirect instruction is LOST` (US-6 AS-1/FR-014),
  zero DATA RACE; row 2 PASSES all 3 iterations with the corrected oracle (the documented
  may-pass invariant pin in the second interleaving).
- **Test 13** (round 6): 13.1 PASS; 13.2/13.3 refused at SETUP (`criteria[0]: must be an object`
  — the fixture's criteria shape, fixed to objects) and 13.4–13.6 timed out awaiting tasks the
  refused create_task never wrote (same root) — round 7 re-proves with object-shaped criteria.
- **#1231** (round 6, out-2181-ta-red6/stored_once_1231.log): red for the issue's exact defect —
  `the one sent message is stored as 2 user entries (want exactly 1)` with the duplicate id
  `[session_…-instruction-b0a75156-…]`, reproducing the report's browser-entry + `-instruction-`
  pair in-process.

### Teardown defect in 047b5f84 and its fix (lead-ordered separate commit)

The lead reported that committed tests 2/7 (047b5f84f) also failed at teardown:
`testing.go:1619 TempDir RemoveAll cleanup: directory not empty`, after two 30 s Close drain
budgets, because the parked helper turns were still running when the test ended. Test-side
defect, fixed without touching any assertion: in `newQueueText2181Fixture`
(delegate_queue_text_2181_test.go) the park-release cleanup is now registered **after**
`t.Cleanup(al.Close)` — `t.Cleanup` runs LIFO, so the parked helper turns are released and
finish BEFORE the loop's drain budgets run, and the test ends its helpers and closes the loop
before the temp folder is removed.

Evidence (out-2181-ta-red4/queuetext.log, release f3b441f5): all three tests red for the text
reason only, in 0.17 s / 0.11 s / 0.05 s (previously ~60 s each), and `grep -c "TempDir RemoveAll cleanup"`
is 0 across every round-4 log. The log also shows the parked second helper's turn being cancelled
by the release path itself (`turn_canceled`, `status=aborted`) after the assertions — the test
ends its helpers before closing the loop, exactly as the lead asked.

## Lead authorisations applied (R2)

1. `pkg/tools/delegate_adr091_launcher_test.go` — TestDelegateRun_UsesLauncherAndReportsQueuedDispatch,
   the pinned queued-string check only: now asserts the stop_all advice is ABSENT and the text says
   the run starts by itself when a slot frees; every other assertion unchanged. Cited: CA Q3 option B
   ruling 17:29Z (coord decisions/2026-12-10-ca-2181-brief-and-1979-combine.md) + CA 20:18Z exact-text
   ruling relayed by team-lead. RED on release (log round 2, tools.log line: "queued result advises
   stop_all").
2. `pkg/tools/delegate_redirect_test.go` — TestDelegateTool_Redirect_3PChild_NotSteerable: the
   not_steerable refusal must point at resume and must NOT point at stop_all; every other assertion
   unchanged. Same citations. RED on release (out-2181-ta-red4/redirect3p.log, exit=1):
   `the not_steerable refusal must not point at stop_all — the CA Q3 B ruling removed the stop_all advice:`
   followed by release's actual refusal, which still says `action="stop_all" stops it, and action="resume" continues…`.

## Open spec questions for the lead / Chief Architect

- **Q1 (test 8 row 2, BLOCKED)**: US-5 AS-2 / FR-013 second clause and the BDD row "real queue
  position 2" require execute_plan's note to include a queue position — but the plan engine has no
  queue-position reporting anywhere (no field, no accessor, no wire shape; the row fails as a loud
  `t.Fatalf("BLOCKED: …")`). The reporting mechanism is not designed in the spec. Needed: CA decides
  the mechanism (what reports the position and where it lives) before the row can pin the note.
  Known limitation for CHECK: rows 1/3's negative oracle pins the current violation wording
  ("queued behind cap", plan_note_2181_test.go::TestExecutePlanNote_NoInventedQueue); a reworded
  invented queue claim would pass those pins — the mutation check should try a reworded claim.
- **Q2 (FR-019 wording)**: the exact refusal sentence of case (c) is not spec-fixed. The rows assert
  the refusal names the tool ("bash"), the exact command ("ls /data") and the ask rule — the three
  facts FR-019 requires — not a full sentence. The developer may pick any wording carrying those.
- **Q3 (memory floor number in the CA memory sentence)**: the row pins "at most 2 helpers" from
  FR-009's floor (unmeasurableHostAgentFloor = 2). If the CA's fix changes the floor derivation, the
  pinned number moves with it (the test asserts the CA sentence with the scenario's actual cap).

## Existing tests touching the changed behaviour

- Re-aimed under authorisation (see above): delegate_adr091_launcher_test.go,
  delegate_redirect_test.go.
- Checked, NO conflict: pkg/tools/delegate_test.go (stop_all as enum value only),
  pkg/tools/delegate_adr053_test.go (stop_all ACTION behaviour — FR-018 unchanged),
  pkg/agent/t8_self_delegate_wiring_test.go:130 (pins "queue position %d" — the CA sentence keeps it),
  pkg/agent/admission_test.go / steer_delegate_cancel_test.go (queue mechanics, not the queued prose),
  pkg/agent/stop_redirect_*_test.go (redirect mechanics — no queued-text or description pins),
  pkg/api/generated contract tests (no DelegateSessionResponse field changes in scope).
- packages the gate must run: ./pkg/tools (delegate_2181_test.go, plan_note_2181_test.go, the two
  re-aimed tests, delegate_test.go, delegate_adr053_test.go) and ./pkg/agent (delegate_queue_text_2181_test.go,
  attendance_2181_test.go, steer_redirect_2181_test.go, chat_origin_2181_test.go, stop_redirect_*),
  with test 10 additionally under `-race -count=3` (SC-003).

## Deferred to CHECK (per RED scope — not claimed here)

- Green steps, the three-mutation check per critical test, and the Proof-of-failability checklist
  items 2–3 belong to CHECK; RED claims only the failing runs above.

## Evidence table

Final table for the whole lane; the rows below it are the interim ones kept for the earlier
commits (retained, not deleted — R1/R6).

| Claim | Evidence (command + exit code + key output line, or file::symbol) | Certainty |
|---|---|---|
| Tests 2/7 red on release for the TEXT reason after the fix | `heavy --runner b --output out-2181-ta-red4 bash scratch-ta/red-b4-final.sh` (runner job), out-2181-ta-red4/queuetext.exit = `exit=1`; failure line: `queued text = "…Use delegate(action=\"stop_all\")…", want the CA-ruled exact sentence "…It starts by itself when a slot frees; you do not need to do anything."` | Verified |
| No teardown error after the fix | `grep -c "TempDir RemoveAll cleanup" out-2181-ta-red4/*.log` → 0 in every log; tests fail in 0.17 s / 0.11 s / 0.05 s (was ~60 s each), out-2181-ta-red4/queuetext.log `--- FAIL: TestDelegateQueuedText_NoStopAdvice (0.17s)` | Verified |
| Launcher re-aim red on release | out-2181-ta-red2/tools.exit = `exit=1`; `grep -c "queued result advises stop_all" out-2181-ta-red2/tools.log` → 1 | Verified |
| Redirect-3P re-aim red on release | out-2181-ta-red4/redirect3p.exit = `exit=1`; failure line `the not_steerable refusal must not point at stop_all — the CA Q3 B ruling removed the stop_all advice` over release text still naming `action="stop_all" stops it` | Verified |
| Teardown fix touches no assertion | `git diff 047b5f84f -- pkg/agent/delegate_queue_text_2181_test.go` — only the cleanup registration order in newQueueText2181Fixture, the fmt import, the exact-text want strings and the assertQueuedNoStop2181 signature gain `limit`; every pre-existing expectation kept (stronger, CA-pinned) | Verified |
| Rounds 3/3b ran nothing | out-2181-ta-red3/ABORTED, out-2181-ta-red3b/ABORTED: `VET FAILED - tests not started`, vet logs name the unused imports | Verified |
| Oracle independence of the exact texts | CA 20:18Z ruling relayed by team-lead; anchor CA Q3 option B 17:29Z in /workspace/omnipus-coordination/decisions/2026-12-10-ca-2181-brief-and-1979-combine.md — want strings typed from the ruling text, never from product output | Verified (ruling is the spec source) |
| Self-check | Re-read the round-4 queuetext.log failure blocks in full (all failures are the text oracle; the only non-text lines are log noise); re-read `git diff` of the committed file against the two lead orders (teardown order per lead message on 047b5f84; exact sentences per CA 20:18Z); no assertion weakened or removed; report updated before commit | Verified |

### Final evidence table (whole lane)

| Claim | Evidence (command + exit code + key output line, or file::symbol) | Certainty |
|---|---|---|
| Test 8 rows 1/3 red: release invents a queue claim | out-2181-ta-red6/plan_note.log (exit=1): `note after approving a draft plan = "approved; queued behind cap — …" — it claims "queued behind cap" although nothing reports a queue; FR-013 / US-5 AS-1 forbid inventing a queue claim` | Verified |
| Test 8 row 2 loud BLOCKED, not skip | out-2181-ta-red6/plan_note.log: `BLOCKED: the plan engine reports no queue position for execute_plan to name (required by spec US-5 AS-2 / FR-013 second clause …); the reporting mechanism must exist before this row can pin the note` — commit a3146aa38 | Verified |
| Tests 9 attended rows red: no approval raised on release | out-2181-ta-red9/attendance.log (exit=1): `no approval was raised for the ask-policy bash call — the run was treated as unattended; US-4/FR-011/FR-012 require a person-started root to ask a person` — 4 rows (a/a/b/c) fail on it | Verified |
| Tests 9 unattended rows red on FR-019 command naming | out-2181-ta-red9/attendance.log: `FR-019: the refusal must name the exact command "ls /data" …; refusal was: {"error":"permission_denied", … "auto-denied: ask-policy tool not allowed in a task or plan run","tool":"bash"}` — release never names the command | Verified |
| Test 9b red on its SETUP (the Given cannot be built on release) | out-2181-ta-red9/attendance.log: `--- FAIL: TestAttendance_OpenApprovalKeepsWaiting (15.01s)` with the missing-approval SETUP message | Verified |
| 9c/9d/test-12 are PASS pins (documented, not silent) | out-2181-ta-red9/attendance.log: `--- PASS: TestAttendance_ScheduledRootHandBackStaysUnattended`, `--- PASS: TestHandBackKeepsUnattended_875`, `--- PASS: TestAttendance_OrdinaryChatHelperUnchanged` — #875 not reproducible at the cut, flagged for lead adjudication | Verified |
| Test 13 rows 13.4/13.5 red (FR-020) | out-2181-ta-red9/chatorigin.log (exit=1): `row 13.4: helper B's plan.SourceChatID = "", want the person chat "chat-2181-x" — the helper's own session/stream address must never replace the person chat`; 13.5 the same at depth 2 | Verified |
| Test 13 row 13.6 red (CA-B4-4) | out-2181-ta-red9/chatorigin.log: `row 13.6: the helper's task.OriginSessionID = "session_01M9H0GFPQF3WXJCMGJTB6WEX4", want EMPTY — a scheduled run has no person chat origin (CA-B4-4: case (c))` — commit 30a42b8f2 | Verified |
| Test 13 rows 13.1–13.3 PASS pins | out-2181-ta-red9/chatorigin.log: `--- PASS: …/row_13.1… (0.11s)`, `row_13.2 (0.01s)`, `row_13.3 (0.00s)` — release already carries the person chat for main-agent plans/tasks | Verified |
| Steer test 10 row 1 red (steer consumes the stop; redirect lost) | out-2181-ta-red6/steer10-race.log (exit=1, 3/3 iterations, 0 DATA RACE): `the redirect's revival was declined (revived=false) — the steer consumed the stopped state with its own revival and the redirect instruction is LOST; US-6 AS-1 / FR-014 require the steer to be queued so the redirected turn still runs` | Verified |
| Steer test 11 PASS pin (fence-in-flight is already correct on release) | out-2181-ta-red5/, -red6/ steer11.exit = `exit=0` — the documented may-pass regression guard | Verified |
| #1231 stored-once red: one send stored as TWO user entries | out-2181-ta-red11/stored_once_1231.log (exit=1): `actual: 2 … the one sent message is stored as 2 user entries (want exactly 1) — issue #1231 stores it twice …; duplicate instruction ids seen: [session_…-instruction-1e8252d5-…]` — matches the sweep report's two-entry/7 ms shape | Verified |
| #1231 restart variant PASS on release (lead-allowed outcome, evidence attached) | out-2181-ta-red11/stored_once_1231.log: `--- PASS: TestMessageToStoppedHelper_InterruptedToolCall_1231 (3.08s)` — the revived turn answers the new message (latest content input), no re-run instruction, the interrupted bash stub executed exactly once | Verified |
| The lead's named #1231 validator file is ABSENT from the sweep results dir | `ls /workspace/omnipus-coordination/closing-sweep-2026-12-10/results/` — `1231-validator-opus-1-2026-12-10.md` not present; `1231-tester-sonnet-3-2026-12-10.md` is (the oracle actually used, noted in the test header) | Verified |
| Rounds 8/8b/8c did NOT test row 2b — and the runner was never stale | out-2181-ta-red8e/marker.log: `steer_redirect_2181_test.go sha256: 369aa9aa…` (= the current copy), `row-2b test-name occurrences in the source: 1`, `row_2b RUN-line occurrences in the run log: 0` — the file the runner compiled CONTAINED 2b; the subtest was anchored in test 11, outside the script's -run filter. Real cause = my wrong anchor (visible correction above), not the runner | Verified |
| Row 2b forces the developer's loss window; the window opens and release SURVIVES it (PASS with evidence) | out-2181-ta-red8g/steer10-race.log (exit=1 from row 1 only): marker.log row_2b RUN-lines 30; row 2b `--- PASS … (0.40s/0.39s/0.42s)` 3/3 under -race, 0 DATA RACE; seam-fatal count 0 (the steer provably parked mid-revive); helper log in the same log: `interrupt_kind=steering source=Steer … steering_injected … content_len=28` on turn-2 — the steer delivered exactly once into the live redirected turn; generation unchanged; helper not failed | Verified |
| The 8f hang was the test's own barrier (corrected, no product change) | out-2181-ta-red8f/steer10-race.log panic dump: goroutine 61 in `sync.(*Once).doSlow ← sr2181ResumeHalf (steer_redirect_2181_test.go:537)`, goroutine 117 in `<-release ← executeSteer` — Once.Do's second caller blocked on the Once mutex held by the first caller's unreturned closure; fixed with an atomic CAS in 33c3fa152 | Verified |
| All commits are tests-only, authored as the human, no attribution trailers | `git log --format='%h %an <%ae>' f3b441f559..HEAD` → Daniel Piatkowski <10800669+daniel-piatkowski-ai@users.noreply.github.com> on every lane commit; `git log --format=%B f3b441f559..HEAD | grep -ci "co-authored-by\|generated with"` → 0 | Verified |
| No production file changed in this lane | `git diff --name-only f3b441f559 HEAD` → every pkg/ and pkg/tools entry is a `*_test.go` file (the eight test files this lane authored plus the #1231 rider); the only non-test entries are the lane's own spec commit 5f2d65914 (docs/internal/specs/delegation-control-2181-spec.md, the branch base) and evidence artifacts under R6 (out-2181-ta-red*/ logs, scratch-ta/ scripts, a5038f590). Zero non-test files under pkg/, cmd/, src/, contracts/ or deploy/ | Verified |
| Self-check (final) | Re-read every cited log's failure/PASS lines in this session (red9 attendance + chatorigin, red6 plan_note + steer10, red11 stored_once_1231, red8e/8f/8g markers and race logs) — every quote above was re-grepped from the saved file, not recalled; re-verified the git authorship/trailer claims by re-running the commands; re-read the committed steer file's row-2b block and the #1231 file after the final edits (gofmt clean, brace balance 0, vet exit 0 on runner-b before the 8g run); confirmed both test commits contain only their one file (`git show --stat 33c3fa152 0d0cda1fc`); the report's round table, verdict sections and this table were updated before the report commit; green/mutation steps are NOT claimed (deferred to CHECK) | Verified |
