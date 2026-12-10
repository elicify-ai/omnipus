# REPORT — #2181 delegation control, failing tests (test author lane)

Lane: #2181 tests  Author model: GLM (claudez)  Checker model: (lead assigns)  Commit: <FULL SHA AFTER FINAL COMMIT>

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
| 9c | TestAttendance_ScheduledRootHandBackStaysUnattended | pkg/agent/attendance_2181_test.go | US-4 AS-6, FR-021 | YES |
| 9d | TestAttendance_OrdinaryChatHelperUnchanged | pkg/agent/attendance_2181_test.go | US-4 AS-7 | deliberate pass on release (pins unchanged behaviour) |
| 10 | TestSteerDuringRedirect_DeliveredOnceNotFailed (-race -count=3) | pkg/agent/steer_redirect_2181_test.go | US-6, FR-014/016, SC-003 | YES (row 1; row 2 may pass; row 2b = the loss window, round 8 decides) |
| 11 | TestSteerDuringRedirect_NoInternalErrorText | pkg/agent/steer_redirect_2181_test.go | US-6 AS-2, FR-015 | PASSED on release round 5 (regression guard — the fix must keep it green) |
| 12 | TestHandBackKeepsUnattended_875 | pkg/agent/attendance_2181_test.go | US-7 AS-1, FR-017 | PASSED on release round 5 (0.09 s) — the hand-back keeps the run unattended on f3b441f5; lead adjudicates against #875 |
| 13 | TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth | pkg/agent/chat_origin_2181_test.go | US-4 AS-3, FR-020 | 13.1–13.3 PASS (pins); 13.4/13.5 round 9 decides; 13.6 RED on release (scheduled task carries a session origin — CA-B4-4) |
| #1231 | TestMessageToStoppedHelper_StoredOnce_1231 | pkg/agent/steer_stored_once_1231_test.go | issue #1231 + the sweep report | round 6 decides (expected red: stored count 2) |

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
| round 8 (steer rows 1/2/2b under -race -count=3) | scratch-ta/red-d8.sh | out-2181-ta-red8/ | <TO FILL after round 8> |
| round 9 (attendance non-fatal settle; chat-origin dod judgment removed) | scratch-ta/red-c9.sh | out-2181-ta-red9/ | vet exit=0; attendance exit=1 (every row on its own oracle, 11.2 s total); chatorigin exit=1 (13.1–13.3 PASS; 13.4/13.5/13.6 red on their oracles) |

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
the turns finish), the helper not failed, no internal error text. Red proof: round 8.

### Commit log (this lane, in order)

| Commit | Content | Red evidence |
|---|---|---|
| 047b5f84f | tests 2, 3, 7 (first CA text) | out-2181-ta-red/ |
| 7677ab323 | tests 2/7 teardown-order fix + CA 20:18Z exact texts + launcher re-aim | out-2181-ta-red4/queuetext.log, out-2181-ta-red2/tools.log |
| 23eed4293 | redirect-3P re-aim (authorisation 2) | out-2181-ta-red4/redirect3p.log |
| a3146aa38 | test 8 plan_note (rows 1/3 FR-013 red, row 2 BLOCKED) | out-2181-ta-red6/plan_note.log |
| (pending round 7) | attendance file (tests 9/9b/9c/9d/12) | out-2181-ta-red7/ |
| (pending round 7) | chat-origin file (test 13) | out-2181-ta-red7/ |
| (pending round 8) | steer file (tests 10/11 + row 2b + shared provider) | out-2181-ta-red6/steer10-race.log + out-2181-ta-red8/ |
| (pending) | #1231 stored-once rider | out-2181-ta-red6/stored_once_1231.log |
| (pending) | this report, final | — |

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

Interim table for the tests-2/7 fix commit (teardown order + CA 20:18Z exact text) and the two
re-aims; extended with the round-5 rows before the final commit.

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
