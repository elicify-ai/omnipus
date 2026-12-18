Lane: 1604-Q2 test author  Author model: Claude Sonnet 5.5  Checker model: (set by lead)  Commit: f73ca023bbbeb5bce0f8783aed7765c717e54437

# 1604-Q2: a chat's Auto-approve OFF survives a server restart

Status: implemented; tests green on the head named in the Q2 landing evidence (round 3). Source: founder decision 10 Dec 2026; Chief Architect ruling 241.

## Behaviour

| # | When | Then |
|---|---|---|
| B1 | The user sets a chat's Auto-approve switch to OFF | The chat's own `meta.json` gets `"auto_approve_off": true`. The in-memory per-chat store (`SessionModeStore`) holds OFF as today. |
| B2 | The server restarts and the chat is loaded again | The chat is OFF again with no further action: `SessionModes().Get(id)` returns (false, true), `SessionAutoApprove(id)` is false, and an "ask" tool call prompts even when the global default is ON. |
| B3 | The user sets the chat to ON | The in-memory value is ON (session-only, as today) and `auto_approve_off` is removed from `meta.json` (the key is absent, never `false`). |
| B4 | The user clears the choice (`auto_approve: null`) | In-memory value cleared; `auto_approve_off` removed from `meta.json`. |
| B5 | The server restarts after the chat was set to ON, or to OFF and then ON or cleared | The chat has no per-chat value and follows the global default. A per-chat ON never survives a restart. |
| B6 | The chat is deleted | The value is gone with the chat folder. No separate file exists. After a restart the id has no value. |
| B7 | A chat never set OFF | Its `meta.json` has no `auto_approve_off` key. An old `meta.json` without the key loads without error as "not set". |
| B8 | Chat A is set OFF | Chat B's file, in-memory value and resolved setting are unchanged. |
| B9 | A helper (delegate) is spawned from a chat that was restored as OFF | It inherits OFF, and "off wins" over the helper's own ON. `InheritFrom` is unchanged. |
| B10 | An unrelated change rewrites the chat's identity (for example a title rename) | `auto_approve_off` is kept (it must pass both identity codecs and the meta cache). |
| B11 | OFF is requested for a chat with no `meta.json`, or the write fails | The setter returns an error and the in-memory store does not claim an OFF that was not kept. |
| B12 | The WS frame `session_mode_update`, or the first message that creates a chat (`auto_approve` on the MessageFrame), sets the choice | Both go through `applySessionModeChoice`, which now persists. For the first-message path the chat's `meta.json` must exist before the choice is applied (developer to check the order in `recordSessionAndTranscript`). |
| B13 | A chat is closed after 30 minutes idle (`CloseSession`) and later reopened | A stored OFF is kept: the chat is still OFF and an ask tool call prompts even with the global default ON. A per-chat ON still ends with the close (back to the global default). |
| B14 | (S-3, for the lead to confirm) A chat whose meta.json cannot be parsed exists at boot, and its stored OFF cannot be read | The chat must never silently run on the global default ON. Smallest fix (CA note): log loudly with chat id and error and treat that one chat as OFF; no repair or rewrite of the file; the whole startup does not fail for it. FOUND: today the boot conversion step already refuses to start the loop for such a chat (unreadable metadata; refusing cutover), so the per-chat OFF branch is not reachable; the test accepts either outcome. |
| B15 | (S-4) Idle close of a chat whose meta.json cannot be read (not does-not-exist) | The in-memory value is kept (never loosened) and an error is logged. A chat with no meta at all is cleared as before. |
| B16 | (S-1 boot half) The boot restore cannot list the stored OFF chats | The loop does not start. Tested through the seam `listStoredAutoApproveOff` (R2_3). |
| B17 | (S-1) A set-OFF overlaps the idle close of the same chat | Never end with OFF on disk and no value in memory. Needs one lock around check-and-act in both functions, or an equivalent. S-2 (two concurrent toggles) stays a note, no test. |

## Non-behaviours

- A per-chat ON is never written to disk.
- No separate file, no new directory, no database.
- The value is not in `Session.yaml`, not in any REST response, not in any generated type. No contract change except one sentence (below).
- `ResolveAutoApprove` and the delegate inheritance rule are unchanged.
- No change to the global default or to tool policies.

## Interface the developer must provide

Kept to the minimum the tests need. Names are pinned so the tests compile against them.

1. `SessionMeta.AutoApproveOff bool` with tag `json:"auto_approve_off,omitempty"` in `pkg/session/daypartition.go`, carried by the identity file (`u5IdentityFile`, `u5IdentityFromMeta`, `u5ComposeUnifiedMeta`) and the meta cache update in `unified_meta_files.go`.
2. `MetaPatch.AutoApproveOff *bool` in `pkg/session/unified.go`: nil leaves the value, `&true` sets OFF, `&false` removes the key. `SetMeta` handles it like `ReasoningEffort`.
3. `func (al *AgentLoop) SetSessionAutoApprove(sessionID string, autoApprove *bool) error` in `pkg/agent`: nil clears, `&true` sets ON and removes stored OFF, `&false` sets OFF and writes it. `applySessionModeChoice` calls it. How a persisted OFF returns to the store on load (a sweep at loop start, like `rebuildChannelSessionIndex`, or a load hook) is the developer's choice. The tests only require that after a restart, with no other call, B2 holds.

Contract text (done by the developer, not by tests): in `SessionModeUpdateFrame`, "clears with the session on restart" becomes "OFF is kept across a restart; ON is not". Run `scripts/gen-contracts.sh` and commit the generated diff in the same commit. The server-only value must stay out of the generated `Session`.

Documentation: the user-facing page for the Auto-approve switch under `docs/` (outside `docs/internal/`) states that OFF is kept across a restart and ON is not (developer drafts, `docs-verifier` audits).

## Tests

| Spec | Test | File | RED today? |
|---|---|---|---|
| B1, B2 | `TestAutoApproveOff_S1_OffIsWrittenAndReloadedAfterColdOpen` | `pkg/session/unified_auto_approve_off_test.go` | yes: MetaPatch field missing |
| B3, B4 | `TestAutoApproveOff_S2_OnOrClearRemovesTheKey` | same | yes |
| B10 | `TestAutoApproveOff_S3_UnrelatedIdentityUpdateKeepsOff` | same | yes |
| B6 | `TestAutoApproveOff_S4_DeleteChatLeavesNothing` | same | yes (fails at setup) |
| B7 | `TestAutoApproveOff_S5_NeverSetMeansNoKeyAndOldFilesLoad` | same | no: guard, passes today and must keep passing |
| B8 | `TestAutoApproveOff_S6_SecondChatUnaffected` | same | yes |
| Non-behaviour: server-only | `TestAutoApproveOff_S7_NotInContractOrGeneratedSession` | same | no: guard (generated `Session` has no such field; no contract or generated file contains the key) |
| Instrument | `TestPersistAutoApprove_A0_InstrumentDiscriminates` | `pkg/agent/sessionmode_persist_test.go` | no: proves a turn on a given chat prompts under an in-memory OFF and not otherwise |
| B1, B2 | `TestPersistAutoApprove_A1_OffSurvivesRestartAndStillPrompts` | same | yes: `SetSessionAutoApprove` missing |
| B5 | `TestPersistAutoApprove_A2_OnIsNotPersisted` | same | yes |
| B3, B4, B5 | `TestPersistAutoApprove_A3_OnOrClearRemovesStoredOff` (two cases) | same | yes |
| B6 | `TestPersistAutoApprove_A4_DeletedChatLeavesNothing` | same | yes |
| B8 | `TestPersistAutoApprove_A5_SecondChatUnaffected` | same | yes |
| B9 | `TestPersistAutoApprove_A6_DelegateInheritsRestoredOffOffWins` | same | yes |
| B11 | `TestPersistAutoApprove_A7_UnknownChatOffIsAnError` | same | yes |
| B12 | `TestSessionModePersist_G1_WSPathWritesAndClearsMetaJSON` | `pkg/gateway/ws_session_mode_persist_test.go` | yes: nothing is written |
| B13 | `TestPersistAutoApprove_A8_IdleCloseKeepsStoredOff`, `TestPersistAutoApprove_A9_IdleCloseEndsOn` | `pkg/agent/sessionmode_persist_test.go` | A8/A9 written after the developer changed `CloseSession`; expected green. A8 goes red if `CloseSession` clears the stored OFF again |
| B14 | `TestPersistAutoApprove_R2_1_UnparseableMetaFailsClosedForThatChatOnly` | `pkg/agent/sessionmode_persist_round2_test.go` | passes today (boot refuses); goes red if boot starts with that chat ON |
| B15 | `TestPersistAutoApprove_R2_2_IdleCloseWithUnreadableMetaKeepsMemory` | same | passes today; guards the developer branch |
| B16 | `TestPersistAutoApprove_R2_3_BootFailsWhenRestoreErrors` | same | passes; goes red if the restore error is swallowed (mutation-checked); uses seam listStoredAutoApproveOff |
| B17 | `TestPersistAutoApprove_R2_4_SetOffRacingIdleCloseNeverLosesOff` | same | stress only, cannot prove the race (passed before and after the mutex); the fix is read from code |
| G2 | `TestSessionModePersist_G2_FailedSaveOnFrame_ErrorFrameNoAuditMemoryUnchanged` | `pkg/gateway/ws_session_mode_persist_round2_test.go` | passes today (read-only chat folder, non-root only) |
| G3 | `TestSessionModePersist_G3_FailedSaveOnFirstMessage_MessageRefused` | same | passes today; drives the mint-time step directly |

Commands (targeted, on the runner):

```
heavy go test -tags goolm,stdjson -p 1 -count=1 -run 'TestAutoApproveOff_' ./pkg/session/
heavy go test -tags goolm,stdjson -p 1 -count=1 -run 'TestPersistAutoApprove_' ./pkg/agent/
heavy go test -tags goolm,stdjson -p 1 -count=1 -run 'TestSessionModePersist_G1' ./pkg/gateway/
```

## Not covered by these tests (OPEN)

- The first-message path end to end (B12 second half): G1 calls `applySessionModeChoice` directly. A test that sends a real MessageFrame with `auto_approve:false`, restarts and checks the chat is still OFF needs the developer's chosen load mechanism and is left for the checker or hands-on UAT.
- A real restart of the binary and a browser check that the switch shows OFF after reload (`ws_tool_approval.go` already sends `AutoApproveModifier` from the store) are hands-on UAT rows: this change touches `pkg/agent`, `pkg/session` and gateway WebSocket handlers.
- Concurrency of two writes to the same chat's switch is not tested.
