Status: Approved
ADR: accepted second saving decision and 30 December spec check.

# Saving a chat no longer holds up the agent or other chats (#2487)

**Created:** 2026-12-30. **Release inspected:** `dbec1bfaf0`. **Riders:** #2486 lands first and consumes only `WaitSaved`; #2472 keeps its once-only read without a save wait. Dates stay.

## Overview

Approved with changes 1 to 6 (2026-12-30). The implementation is in verification, not released.

The agent writes entries as it goes; readers can see them right away while the drive confirms them in the background. A person's message, protected changes and a successful finish still wait for confirmation. Stop interrupts the running tool right away; only the final stopped result waits for the save.

Updating the page index per entry still cost 173 ms per call in the trial. On a Mac, even in another chat, a plain write can wait about 18 ms while another file is confirmed: the model's 17 ms is not reachable for a whole call. The 1.14 s seen in the app is consistent with several agents saving at once and long chats being reread; that link is inferred, not measured there.

| Evidence | One agent | Four agents | Ten agents | Limit |
|---|---:|---:|---:|---|
| Mac fixture, fresh chat, full call median | 438 ms (389 ms over 19 confirmations; tool 2.3 ms) | 2,131 ms (992 ms waiting on shared backend lock) | Not completed | One sampled call shape, not a fixed wait count or product interval |
| Mac saving model, full call | 707 → 17 ms | 3,120 → 50 ms | baseline not run → 17 ms | Four lines/call, 25 calls/chat, 100 ms between calls; observed lag up to 0.74 s, not a bound |
| Linux fixture, window check median | 6.8 / 81.2 / 246.5 ms at fresh / 1 MiB / 10 MiB | Two runs timed out; cause unknown | Not established | Not an attribution of all time to archive reads |
| Trial build on the Mac, fresh chats, one full call, median / 90 % (release → trial) | 445 / 851 → 244 / 324 ms | 2,792 / 3,543 → 702 / 1,067 ms | 6,979 / 11,235 → 2,021 / 2,776 ms | Whole answer until `done`: 2.4 → 1.9 s, 10.6 → 7.7 s, 27.0 → 18.2 s. The final wait before `done` is 0.22, 1.06 and 2.91 s; the longest a line stayed unconfirmed was 0.32, 1.65 and 3.78 s. 10, 10 and 5 paired runs. The trial has no midnight, clean-up or repair code |
| Product, before/after on Mac and Linux | [final version, pending] | pending | pending | Fresh and long chats (1 and 10 MiB), median and 90 % for full call, save path, tool gap, confirmation lag, lock wait, file opens and kept-line bytes; name failed and unrun cells. No promised latency. |

Measure chat isolation, background confirmation and page publication separately. Re-measure the final wait with waiter priority. Measure window reuse as its own piece in the same landing. Do not ship grouped page publication without damaged-copy proof.

## Scope and acceptance

No new wire fields, controls, settings, tool policies, retention duration or access behavior. Keep content, addresses, occurrence identity and existing save-error surface; no raw errors or paths shown. No new store, memory-only append queue or weaker Mac confirmation. Repair never repeats a tool or proves its external action ran. Direct release source was inspected; no indexed call graph was available.

| Scenario | Acceptance |
|---|---|
| S1 · Write now | Complete entries are readable at final addresses; an earlier waiter does not follow later writes. |
| S2 · Other chats | 4/10 chats, even old lock-shard collisions, can read/write while one confirmation is held; healthy cuts finish after release or refusal. |
| S3 · Finish and Stop | Progress stays visible; stop the tool immediately; no successful terminal signal for an unconfirmed required cut. A slow drive is not a save error. |
| S4 · Refusal | The existing error tells the person to repair the storage and restart Omnipus; no retry or later save success for that chat until restart. |
| S5 · Strict by default | Person, protected, cross-chat and any other unmarked write wait on their own destination cut. Only the allowlisted own-turn writes return early. |
| S6 · Reopen | Five repairs preserve proved order and addresses. Never cut before a valid later entry or remove an interior order row. |
| S7 · Long chat | Warm in-budget appends reread no old window lines. Non-add changes invalidate the cache; uncached reads return the same view. |

## FR-001 · Write now, confirm fixed cuts

**Admission.** Resolve canonical destination (`pkg/session/archive_backend.go::owningSessionID`); under its gate validate and write the line and its order row and derived offset, accept the window image, number completed writes, and return the actual day/offset/entry ID. If a row write fails after the line, report the failure, preserve the line and fence later model writes over that gap. Readers use pinned readable ends, never a save wait, including for duplicate lookup; an existing duplicate waits only for its exact pending cut before acknowledgement.

**One opt-in:** the explicit per-call write option `session.TurnWaitsLater`. No option means strict; never infer mode from a chat being active or pass the option across a destination boundary. Use it only at the own-turn call sites in the first four rows below, for writes before that path's first final signal. Existing validation still applies. An otherwise valid late tool write at an opted-in call may also return early; it has no waiter, is confirmed in a later round and reports a refusal through the chat's next save. Do not join the old tool or borrow another turn's acknowledgement. Later closing writes remain strict.

| Own-turn callers (only these may opt in) | Writes covered |
|---|---|
| `pkg/agent/prompt_cache_accounting.go::persistAssistantAccounting`, `::persistLatestCallAccounting`; `pkg/gateway/websocket_streamer.go::persistTranscript`; `pkg/agent/context_window_notice.go::recordContextWindowNotice`; `pkg/agent/iteration_limit_notice.go::recordIterationLimitNotice`; `pkg/agent/turn_transcript.go::persistErrorTranscript` only for errors written before the first final signal; cancel-marker append in `pkg/agent/cancel.go::installFinishReporting` only via the pre-done callback | Own-chat text, accounting, notices and marker. The same writers called after the first final signal are strict; fallback notes always strict. |
| `pkg/agent/turn_transcript.go::appendToolCallTranscript`; `pkg/agent/approval_transcript.go::mutateToolCall`; `pkg/agent/window_projection_effects.go::recordWindowProjections` | Own-chat addressed tool receipts, effects and projections. Boot settlement and preview retry stay strict. The started-tool outcome wrappers use the receipt path, not a separate opt-in. |
| `pkg/agent/create_image_wire.go::recordImageCall` | Own-tool `AppendImageCall` to its transcript destination. Preserve cancellation before admission and unknown outcome after admission. |
| `pkg/agent/window_runtime.go::appendWindowMessage`; `pkg/agent/tool_result_window.go::admitResultWindow`; `pkg/agent/tool_result_transcript.go::persistResultTranscriptAddr`; `pkg/agent/window_projection_effects.go::commitWindowProjections`; `pkg/agent/thinking_replay.go::appendFinalModelResponse`; `pkg/agent/loop_truncation.go::flushContinuationAccumulator`; `pkg/agent/loop_run_turn.go::prepareToolSurface`; `pkg/agent/loop_run_turn_tools.go::finishCall` | Own model append, window checkpoint and compensation; keep the accepted window in memory. Preserve exact issuer/result links. Take-back, clear and expiry do not opt in. |
| **Strict, no opt-in** | Saved input/provenance/placement/disposition/retirement, once-only writes, external/async feedback, cross-chat progress or parent notices, task answer/redirect writes, boot conversion/settlement, new identity, title and forced stats, protected actions. Existing source-before-dependent save order stays. |

| Strict outer caller checklist | Existing paths |
|---|---|
| Person/channel input | `pkg/gateway/websocket_chat.go::persistUserMessage`; `pkg/agent/loop_inbound_dispatch.go::processMessage`; `pkg/agent/loop.go::ProcessScheduled`; `pkg/agent/connector_intake.go::admitBoundConnectorInputForMain` |
| Routed/parent input or notices | `pkg/agent/address_router.go::admitRequest`, `::replyIntoConversation`, `::mirrorConnectorReply`; `pkg/agent/steer_frames.go::persistSubagentEntry`; `pkg/agent/steer_launcher.go::writeChildMetaAndHistory`; `pkg/agent/steering.go::appendSteeredInstructionWith`; `pkg/agent/loop_inbound.go::consumeSteeredWake`, `::resolveSystemMessageAgent` |
| Goal and once-only notices | `pkg/agent/goal_loop.go::writeGoalVerdictTranscript`, `::writeGoalSystemTranscriptErr`; `pkg/agent/goal_record_wiring.go::anchorGoalRecordInTranscript`; `pkg/agent/secret_request_steering.go::noteSecretFinishedLine`; `pkg/agent/helper_event.go::appendHelperEventEntry`; `pkg/agent/room_request.go::commitRoomRequest` |
| Preview, browser, setup, async and system | `pkg/gateway/rest_preview_retry.go::settlePreviewRetry`; `pkg/gateway/browser_ws.go::onStandDownNotice`; `pkg/gateway/workspace_setup_offer.go::PostWorkspaceSetupOffer`; `pkg/agent/async_feedback_transcript.go::persistAsyncToolFeedback`; `pkg/agent/session_refusal.go::AppendSessionRefusal`; `pkg/agent/system_line.go::SaveSystemLine` |
| Task and redirect | `pkg/agent/task_executor.go::createTaskSessionSyncAs`; `pkg/agent/task_executor_judge.go::writeJudgeVerdictTranscript`; `pkg/agent/task_run_loop.go::saveRunTurnAnswer`, `::appendRunErrorTranscript`, `::appendRunSystemTranscript`; `pkg/agent/stop_redirect_root.go::continueOrdinaryAfterStopPending`; `pkg/agent/stop_redirect_turn_end.go::saveRedirectChatLine` |

**One worker per store.** Before admitting live or boot work, start the worker. Wake on the first mark (no timer); freeze the ready chats and their completed cuts at round start, bounded by each earliest registered fence. Pick a chat with a waiter first, oldest-ready within each class, one pass per chat in that round. Finish the frozen round before serving newly ready chats or growth in a serviced chat. Thus new waiters cannot starve an unwaited chat if sync calls return. A kernel sync that never returns can still block all confirmations with one worker, not ordinary access to other chats. No second queue or preemption of an in-flight sync. Keep pinned cuts and exact images at fences; coalesce the unfenced tail.

Confirm archive bytes and necessary names first, then order rows and name, then confirm the window temp file **before** replacement and confirm the directory where supported. Check close and directory errors; durable sidecars follow their sources. Do not credit later bytes that happen to flush in the same sync. Page index and offsets are not confirmation prerequisites. Only start page publication when no chat has unconfirmed lines waiting; run one captured page update and recheck before the next. Publish a live backlog in steps of at most 64 confirmed facts. While live publication is queued or a save is unconfirmed, a reader uses the published tree and applies facts through the original captured ends in chunks of at most 64, keeping at most 8 MiB of held nodes across all chunks in one read-only tree. In that budget it does not wait for later saves or for publication, and reading staged data does not confirm it. If the held-node budget is exceeded or a changed retained set needs a new published root, the reader waits without holding a lock or preparation slot. On a save refusal it trims and reuses the original cut and returns only the confirmed part plus the known error. Without confirmed live work queued before refusal, apply the existing 64-fact recovery limit; a refused write is not evidence that an older gap is live. If the confirmed suffix exceeds the applicable limit, return the last published page plus that error, never a rebuild for live lag. Keep repair (c) for cold recovery. `pkg/session/chat_history_index.go::historyAccepted`, `::historyDispositionAccepted` and `::prepareHistoryAppend` must not publish/reconcile on ordinary appends. A page error is not proof an earlier confirmed cut failed. A refused sync, including a page sync, invokes the latch.

## FR-002 · Strict writes, Stop and first final signals

`WaitSaved(ctx, sessionID) error` captures one fixed prefix under the gate and waits outside it. Strict mutations use their own cut. A healthy empty/covered cut succeeds; missing/deleted chat or a refused cut errors. A canceled request can leave without canceling the worker. Turn-end and Stop-completion waits have **no time limit**: resolve on confirmation or refusal, not on a canceled compute context. On refusal latch the chat until restart. The current waiting turn or next save (if nobody was waiting) sees the existing save error with instructions to repair storage and restart Omnipus, not a successful result. No more confirmation of that chat's files, even through page work or cleanup; no retroactive success. `pkg/session/transcript_effects.go::truncateBack` calls a second `f.Sync()`; do not run it in the refused-sync arm of `pkg/session/archive_day_store.go::appendLineLocked`. A failed write alone keeps its undo, and refusal of the undo sync also latches.

While a save is pending the person still sees the written answer/progress, without final done or stopped status or a save error for slowness. Stop first interrupts compute and shows existing stopping/accepted status. A second Stop, sending another message, requesting delete, and closing Omnipus stay actionable without joining the first turn's save wait or old tool. A new message or delete still has its own strict storage requirements; there is no promise their disk work can finish while the device is hung. Closing Omnipus keeps the 5 s save allowance: log “not confirmed” if it expires, not a failed save, and do not wait forever for a worker stuck in the kernel.

**Keep today's closing order.** Leave the `pkg/agent/loop.go::runTurn` defers, inline `pkg/agent/loop_run_turn.go::finalizeTurn` publication and `pkg/agent/turn_exit.go::Finish` order in place. Do not merge them. Gate the first final signal on the already-written required cut once; later signals reuse its outcome, and later writes (including `pkg/agent/fallback_note.go::writePendingFallbackNotes`) stay strict in their current place. Refusal must not become a successful frame, external reply or stopped result. No unrecorded run needs a save wait. Leave the existing store `Save` no-ops alone.

| Path | Single wait position (not an extra wait for a later signal on that path) |
|---|---|
| Normal streamed (including live Stop when `done` is first) | `pkg/gateway/websocket_streamer.go::Finalize`: after `::persistTranscript` and its `beforeDone` callback (`pkg/agent/turn_exit_notice.go::persistExitNoticeThenCancel`), immediately before `pkg/gateway/websocket_streamer.go::publishDone`. Use that file's `::publishSaveFailureNotice` and failed `done` on refusal. |
| Early native / headless | In the existing `pkg/agent/loop.go::runTurn` end-event defer just before `EventKindTurnEnd`. It covers everything already written when that signal is due. Later text is saved strictly in its original place and a failure there still shows the existing save error. As today, turn end can precede saving the last text on this path. |
| Connector, parent or task result with no earlier gate | Before the first final send/return: `pkg/agent/loop_publish.go::runTurnForReply` before handing back a successful result, `pkg/agent/steer_launcher.go::disposeSteeredTurnResult` before delivery, or the completion boundary after `pkg/agent/task_run_loop.go::saveRunTurnAnswer`. Earlier-gated results are not waited on again; a new strict destination receipt confirms itself. |
| External CLI | Use the streamed gate if `pkg/agent/external_live_view.go::finishExternalLiveView` or `pkg/agent/task_external_live_done.go::endTaskExternalLiveView` emits the first `done`; with no streamer, wait before handing off successful result, including `pkg/agent/task_executor_run.go::processTaskDirectExternalCLI`. Do not filter a refusal through `pkg/agent/external_live_view.go::withoutSaveFailure`. |
| Stop with no running turn | No extra barrier. Save the Stop entry strictly in its existing place. Another Stop is still accepted while a save is hung in another chat. The internal `Finished()` signal is not a save boundary. Where a barrier would fall inside the once-only Stop-entry block, leave the entry strict and add no barrier there. |
| Delete, chat close, app close | `pkg/gateway/rest_sessions.go::stopBeforeDeleteAs` keeps its compute-only `pkg/agent/stop_session.go::AwaitStoppedTurns` budget. Do not join turn completion. In `pkg/session/unified_list.go::DeleteSession`, drain the chat before removal; in `pkg/agent/session_end.go::CloseSession`, confirm before eviction/recap. Last shared-store `pkg/session/unified.go::Close` drains within the existing 5 s shutdown reserve, before store disposal; preserve owned handles/registry state if the worker has not returned. No replacement worker over that store. |

**Midnight and protected changes.** Without holding a mutex across the wait: confirm everything open → rename → confirm directory → write and confirm the new day mark → write the first new-day entry in its normal mode. One blocking transition per chat/day, no entry stamp. Old mark + missing active + matching rolled file resolves old addresses there; finish the checked transition before reusing active name. New mark with no active means no new entry yet; preserve collision and backwards-clock rules (`pkg/session/archive_day_store.go::partitionForAppendLocked`, `::partitionPathForKeyLocked`). Clear, take-back and expiry drain first, then keep existing synchronous order and failure handling: reversible window then clear divider, distinct model rollback and display retraction, or expiry sweep then cursor advance. No intent, extra predecessor or replay scheme.

## Locks and migration checklist

Replace the global backend mutex. Registry for lookup/pin only; shard → chat gate for identity bookkeeping only; chat gate → day mutex for bounded capture/write. Release before confirmations, checked replacement, page acquisition or callbacks; use pins, not locks, across waits. Never wait inside a mutex or a once-only execution block.

| Path | Release → wait → retake and check |
|---|---|
| `pkg/session/unified_list.go::DeleteSession` / `pkg/session/retention_sweep.go::RetentionSweep` → `::expireArchiveSessions` | Drop shard/chat/day locks before drain, no all-shard hold. Retake only this chat's locks to recheck identity/existence/generation and expiry age/catalog as applicable. Do not recreate a deleted chat through late writes. |
| `pkg/session/transcript_indexed.go::AppendTranscriptOnce`; legacy/model/provenance writers | Release actual shard/gate/day lock after admission → wait if strict → retake to verify identity, address/sequence and prior image before any follow-on. Window wrappers that only forward are not shard owners. |
| `pkg/agent/execution_disposition.go::finishExecutionDisposition`, `::retainSelectedStop` | Keep existing selection checks and Stop-entry order; do not add a confirmation barrier under `entryMu`. |
| `pkg/agent/started_tool_outcome.go::writeStartedReceipt`, `::cancel`, `::complete`; image admission | Release `o.mu`/admission gate after bounded write → wait only if strict → retake applicable lock and verify occurrence/ownership/status. No join of the tool body. |
| `pkg/session/archive_backend.go::ScanEvictedArchive` | Pin a single cut, release gate before range read and callback, no save wait. |

**14 existing backend mutex takers:** `pkg/session/archive_backend.go::Projection`, `::SetProjectionState`, `::commitWindow`, `::RollbackWindow`, `::WindowView`, `::AppendModelMessage`, `::placeSavedInput`, `::ReadModelSlots`, `::ScanArchive`, `::ScanEvictedArchive`, `::appendMessage`, `::payloadLines`; `pkg/session/archive_locate.go::locateToolResult`; `pkg/session/archive_expiry.go::expireSession`. Migrate to chat-local validation/capture and read or flush outside the gate.

## FR-003 · First open: five repairs (S6)

One `repairChatOnOpen` pass per chat per start before mutation, model use or page selection. Verify a pinned physical partition/byte order, complete records, exact addresses and dependencies; distinguish missing bytes from I/O errors. Preserve existing offset and boot interruption behavior; midnight is handled above.

| Copied state | Repair |
|---|---|
| (a) Durable tail lines without rows | Rebuild the missing suffix rows in physical order at original addresses using `pkg/session/ordinal_index.go::holdsModelSlot`, `::appendIndexed` and `::appendOrdinalRowLocked`. Use exact source/issuer and normal role/call IDs/time/counters; no placement for plain chat, effects or unplaced input. No renumbering. |
| (b) Older valid window, newer rows | Derive `Count`; keep valid exclusions, check exact anchors/projections and keep the old image until replacement temp is confirmed. Test nonzero floor and retractions. |
| (c) Page beyond catch-up limit | Reuse bounded `catchup_limit` rebuild (`pkg/session/chat_history_index.go::reconcileChatHistoryIndexOnDemand`, `pkg/session/chat_history_heal.go::healChatHistoryOwned`). Preserve page order, effects, visibility and dispositions; no general missing/damaged-generation promise. |
| (d) Torn or zero-filled end | Cut only a proved invalid terminal suffix; search for a valid later entry first, and if one exists cut nothing. Keep existing errors for interior damage. |
| (e) Tail rows without whole chat lines | After (d), remove only the consecutive trailing rows whose addressed lines are proved missing/incomplete. A valid later row prevents an interior cut; interior faults keep today's visible error. Do not infer absence from I/O failure or known retention. Rebuild offsets and `Count` from surviving rows, preserve valid addresses/exclusions and confirm repair before new writes. |

`Count` derives from rows; ordinary `Skip` and `AnchorLine` may lag (validate the retained user slot and reapply limits). Keep protected `ClearFloor`, `ExpiryNote` and `Retracted` save order. Keep exact projection ID/ordinal/address/state/source-rune association and `ConvSourceTorn`; do not guess a result/receipt pairing (`pkg/session/archive_backend.go::archiveBackendMeta`, `::archiveProjectionRow`).

## FR-004 · Kept window lines (S7)

`pkg/session/archive_backend.go::viewLocked` reads retained slots, lead and anchor. Under the chat gate reuse the immutable in-memory view during the turn; append extends it, every non-add change discards it. Drop at turn end or restart; do not cache lifetime history or clip model input. Count the bytes of kept lines only: **8 MiB per chat, 80 MiB in all**. No special buffer layout or overhead charge. Use uncached reads above budget; confirm these initial numbers with long-chat measurements.

## Sampled waits (19, not the whole inventory)

| # | Current confirmation and new place |
|---|---|
| 1, 5, 14 | `pkg/session/archive_day_store.go::appendLineLocked`: running receipt, exact model result, display settle. Canonical round; cannot recreate lost receipts/results. |
| 2, 7, 15 | `pkg/session/chat_history_storage.go::historyPublish`: three derived trees. Idle page work; rebuild from surviving source. |
| 3, 8, 16 | `pkg/fileutil/atomic_sync_dir.go::writeFileAtomicSyncDir`: three page checkpoint temp files. Idle page work. |
| 4, 9, 17 | `pkg/fileutil/atomic_rename_unix.go::syncParentDir`: three page checkpoint names. Idle page work. |
| 6 | `pkg/session/ordinal_index.go::appendOrdinalRowLocked`: model order. After archive; repair only the proved missing suffix. |
| 10, 11, 12, 13, 18, 19 | `pkg/fileutil/file.go::writeFileAtomic`: window temp and directory for append, checkpoint and transcript link. Window round; Count is derivable, exact trim/link are not. |

## Confirmation test seam

Use `WaitSaved(ctx, sessionID) error` and one per-instance `SetSyncChatFileForTest(func(*os.File) error)` for real file/required directory confirmations. The installed function may record, hold or fail one call; otherwise use the existing full sync. No separate rename hook. A held or refused real confirmation is the test boundary; a missing or unwired seam is not evidence of correct ordering.

## Acceptance evidence and reachability

Order and recovery tests use isolated stores, planted bytes, bounded signal-driven holds, and actual frame or transport recorders. No product wait inherits the harness timeout. Keep existing rollover, placement, page parity, read isolation and projection coverage.

| Test file | Behavior checked |
|---|---|
| Order tests · `pkg/session/chat_saving_order_test.go` | Fixed cut and opt-in (S1/S5) — a pre-release waiter must not return and later marks must not extend the cut; own writes return early, strict and cross-chat writes do not; a valid late own write needs no waiter or tool join. |
| Order tests · same | Refusal and undo (S4) — one held/refused sync must be reached, no retry or successful cut, next save errors with repair/restart guidance; separately preserve write-only disk-full undo. |
| Order tests · same | Priority, midnight and close (S1/S2/S5) — recorded calls must show waiting chat first, fair round, pages only when no chat lines wait, old-file/dir/mark order and held close logging “not confirmed” inside its reserve. |
| Order tests · `pkg/agent/chat_saving_terminal_test.go` | Terminal and Stop (S3) — release a held sync only after observing immediate interruption, another Stop, input/delete handling and no successful terminal signal even past 5 s; assert first-signal order, later strict notes and no connector/parent/task success on refusal. Exercise normal, early, detached and external paths; later strict save failures remain visible. |
| Order tests · `pkg/gateway/chat_saving_done_test.go` | Wire completion (S3/S4) — no successful `done` before confirmation; refusal gives one error and failed `done`, not a client replay terminator. |
| Recovery tests · `pkg/session/chat_saving_recovery_isolation_test.go` | Chat isolation (S2) — hold one store confirmation, then prove other chats read/write before release with 4/10 chats and a shard collision; also hold a page repair and prove another chat appends. |
| Recovery tests · `pkg/session/chat_saving_recovery_repair_test.go` | Missing order rows (a) — reopen omits a proved surviving model tail because rows are not rebuilt from the archive; assert exact slot/ordinal and continued append. |
| Recovery tests · same | Older window and page/suffix variants (b/c/d) — cut at real publication boundaries; older exclusions and exact index/page contents must survive; invalid terminal bytes are trimmed but valid later records are untouched. Include midnight split and reopen twice. |
| Recovery tests · same | Dangling tail row (e) — plant a final order row with no line; reopen must give the exact surviving view/count, rebuild offsets and accept the next ordinal. |
| Recovery tests · same | Torn line with surviving row (d/e) — plant a cut final line and its row; reopen must cut the line and remove the row, then continue. An interior row with a later valid row stays and still errors. |
| Recovery tests · `pkg/session/chat_saving_recovery_window_test.go` | Kept-line reuse (S7) — warmed re-read opens an old slot; assert zero old opens in budget, same view over budget and correct invalidation/restart. Check exact bytes at both caps. |

Hands-on on the exact cut: switch/reopen amid 4/10 chats; observe saving and Stop while interacting with the waiting chat; confirm normal and failed connector/parent delivery; reopen midnight/damaged/long chats with exact tool/turn order. Independently re-drive these paths; measure product and separate cache gain. Update `docs/using-omnipus-ui.md` for progress vs finish and `docs/troubleshooting.md` for repair/restart guidance and shutdown's unconfirmed result.

## Storage limits

A power cut can lose the last entries, including the record that a tool started. Windows power-cut behavior is not proven; a process kill and planted copies are not a physical power cut. On a Mac a plain write can wait about 18 ms during another confirmation; 17 ms is not reachable for a whole call. Opening an old chat on a full disk stays as in the release.
