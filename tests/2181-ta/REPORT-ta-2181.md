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
| 10 | TestSteerDuringRedirect_DeliveredOnceNotFailed (-race -count=3) | pkg/agent/steer_redirect_2181_test.go | US-6, FR-014/016, SC-003 | YES (row 1; row 2 may pass) |
| 11 | TestSteerDuringRedirect_NoInternalErrorText | pkg/agent/steer_redirect_2181_test.go | US-6 AS-2, FR-015 | may pass (regression guard) |
| 12 | TestHandBackKeepsUnattended_875 | pkg/agent/attendance_2181_test.go | US-7 AS-1, FR-017 | expected red (defect #875); a pass closes #875 |
| 13 | TestChatOrigin_AgentCreatedPlanAndTask_CarryPersonChat_AtDepth | pkg/agent/chat_origin_2181_test.go | US-4 AS-3, FR-020 | 13.1–13.3 pass expected; 13.4/13.5 likely red; 13.6 observe |

Not written now (per brief): tests 0, 1, 4, 5, 6 (B9 on hold) and 14 (needs #1604/#2117).

## Red proof (saved runner logs)

| Run | Script | Log | Result |
|-----|--------|-----|--------|
| round 1 (tests 2/3/7, first CA text) | scratch-ta/red-b3b2.sh | out-2181-ta-red/ | tools exit=1, agent exit=1, vet exit=0/0 — commit 047b5f84f8d39da12113b2cd278533ff51c700d8 |
| round 2 (re-aims, CA exact texts, test 8, attendance v1) | scratch-ta/red-b4b7.sh | out-2181-ta-red2/ | tools exit=1, agent exit=1, vet exit=0 |
| round 3 (attendance fixes, tests 10/11/13) | scratch-ta/red-b4c.sh | out-2181-ta-red3/ | ABORTED at vet (exit 90, nothing ran): `vet: pkg/agent/chat_origin_2181_test.go:61:2: "os" imported and not used` |
| round 3b (steer row-1 final wording) | scratch-ta/red-b4c2.sh | out-2181-ta-red3b/ | ABORTED at vet (exit 90, nothing ran): `vet: pkg/agent/steer_redirect_2181_test.go:79:2: "os" imported and not used` |
| round 4 (teardown fix for tests 2/7; all remaining files final wording) | scratch-ta/red-b4-final.sh | out-2181-ta-red4/ | vet exit=0; redirect3p exit=1; attendance exit=1; steer10-race exit=1; steer11 exit=1; chatorigin exit=1; queuetext exit=1 |
| round 5 (re-run of round 4 after its fixes) | scratch-ta/red-b4-final2.sh | out-2181-ta-red5/ | <TO FILL after round 5> |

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
- Tests 8–13: <TO FILL after round 5>.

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
