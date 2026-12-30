#!/usr/bin/env python3
"""Fault catalog for #2487 fault check. Text-anchored patches; no line numbers."""
import json
import os
import re
import sys

FAULTS = [
    dict(id=1, job="gateway", name="gateway-done-before-confirm", pkg="gateway",
         tests=["TestDoneWaitsForTheFinalAnswerConfirmation",
                "TestRefusedConfirmationGivesOneSaveErrorAndFailedDone"],
         patches=[dict(
             file="pkg/gateway/websocket_streamer.go",
             old="""\tresult := wsf.confirmChatSave(persistErr)
\twsf.publishDone()
\treturn result
""",
             new="""\twsf.publishDone()
\tresult := wsf.confirmChatSave(persistErr)
\treturn result
""")]),
    dict(id=2, job="gateway", name="gateway-drop-persist-failed", pkg="gateway",
         tests=["TestRefusedConfirmationGivesOneSaveErrorAndFailedDone"],
         patches=[dict(
             file="pkg/gateway/websocket_chat_save.go",
             old="""\tif result == nil {
\t\treturn nil
\t}
\twsf.persistFailed = true
\t// An earlier turn.end already reported this same refusal. A new strict
""",
             new="""\tif result == nil {
\t\treturn nil
\t}
\t// An earlier turn.end already reported this same refusal. A new strict
""")]),
    dict(id=3, job="agent", name="agent-confirm-turn-save-skips-wait", pkg="agent",
         tests=["TestEarlyEndedTurnWaitsForWrittenErrorBeforeEndSignal",
                "TestStopInterruptsARunningToolWhileItsReceiptIsUnconfirmed"],
         patches=[dict(
             file="pkg/agent/turn_chat_save.go",
             old="""\tif ts.transcriptStore != nil && ts.transcriptSessionID != "" {
\t\tts.saveBoundaryErr = ts.transcriptStore.WaitSaved(context.Background(), ts.transcriptSessionID)
\t}
\treturn ts.saveBoundaryErr, true
""",
             new="""\tif ts.transcriptStore != nil && ts.transcriptSessionID != "" {
\t\tts.saveBoundaryErr = nil
\t}
\treturn ts.saveBoundaryErr, true
""")]),
    dict(id=4, job="agent", name="agent-stop-waits-for-disk", pkg="agent",
         tests=["TestStopInterruptsARunningToolWhileItsReceiptIsUnconfirmed"],
         patches=[dict(
             file="pkg/agent/stop_session.go",
             old="""\tif al == nil || strings.TrimSpace(req.SessionID) == "" {
\t\treturn StopResult{}, fmt.Errorf("Stop requires a session")
\t}
""",
             new="""\tif al == nil || strings.TrimSpace(req.SessionID) == "" {
\t\treturn StopResult{}, fmt.Errorf("Stop requires a session")
\t}
\tif us := al.GetSessionStore(); us != nil {
\t\t_ = us.WaitSaved(context.Background(), req.SessionID)
\t}
""")]),
    dict(id=5, job="session-isolation-window", name="session-global-chat-gate", pkg="session",
         tests=["TestOneHeldConfirmationDoesNotBlockOtherChats"],
         patches=[dict(
             file="pkg/session/archive_backend.go",
             old="""func (b *archiveBackend) chatGate(key string) *sync.Mutex {
\tid := owningSessionID(key)
""",
             new="""func (b *archiveBackend) chatGate(key string) *sync.Mutex {
\tid := "all-chats"
"""),
             dict(
             file="pkg/session/chat_saver.go",
             old="""\terr := s.confirm(state.store, batch)
\ts.mu.Lock()
""",
             new="""\tgate := s.us.backend.chatGate(state.store.sessionID)
\tgate.Lock()
\terr := s.confirm(state.store, batch)
\tgate.Unlock()
\ts.mu.Lock()
""")]),
    dict(id=6, job="session-isolation-window", name="session-old-shard-gate", pkg="session",
         tests=["TestOneHeldConfirmationDoesNotBlockOtherChats"],
         patches=[dict(
             file="pkg/session/archive_backend.go",
             old="""func (b *archiveBackend) chatGate(key string) *sync.Mutex {
\tid := owningSessionID(key)
""",
             new="""func (b *archiveBackend) chatGate(key string) *sync.Mutex {
\tid := fmt.Sprint(u4ShardFor(owningSessionID(key)))
"""),
             dict(
             file="pkg/session/chat_saver.go",
             old="""\terr := s.confirm(state.store, batch)
\ts.mu.Lock()
""",
             new="""\tgate := s.us.backend.chatGate(state.store.sessionID)
\tgate.Lock()
\terr := s.confirm(state.store, batch)
\tgate.Unlock()
\ts.mu.Lock()
""")]),
    dict(id=7, job="session-order", name="session-refusal-latch-cleared", pkg="session",
         tests=["TestRefusedConfirmationLatchesChatAndReportsTheSaveErrorWithoutRetry",
                "TestRefusedConfirmationWithNoWaiterReportsOnNextSave"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\tif state := s.chats[store]; state != nil && state.failure != nil {
\t\treturn state.failure
\t}
""",
             new="""\tif state := s.chats[store]; state != nil && state.failure != nil && !IsChatSaveRefused(state.failure) {
\t\treturn state.failure
\t}
"""),
             dict(
             file="pkg/session/chat_saver.go",
             old="""\tif state.failure != nil {
\t\tstate.exclude(batch)
\t\treturn nil, 0, state.failure
\t}
""",
             new="""\tif state.failure != nil {
\t\tif batch.empty() {
\t\t\treturn nil, 0, state.failure
\t\t}
\t\tstate.failure = nil
\t}
""")]),
    dict(id=8, job="session-order", name="session-waiter-follows-later-writes", pkg="session",
         tests=["TestWaiterDoesNotFollowLaterOwnWritesAndOwnWriteReturnsEarly"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\t\tif cut <= state.confirmed {
\t\t\treturn nil // a later refusal does not undo this confirmation
\t\t}
""",
             new="""\t\tif state.accepted <= state.confirmed {
\t\t\treturn nil // a later refusal does not undo this confirmation
\t\t}
""")]),
    dict(id=9, job="session-order", name="session-unmarked-write-returns-early", pkg="session",
         tests=["TestStrictAndOtherChatWritesWaitForTheirOwnConfirmation",
                "TestRefusedSyncDoesNotRunUndoWithASecondConfirmation"],
         patches=[dict(
             file="pkg/session/chat_save_admission.go",
             old="""\twait := w.strict || ctx.Value(turnWaitsLaterOptionKey{}) != true || writeErr != nil
""",
             new="""\twait := false
""")]),
    dict(id=10, job="session-order", name="session-refused-second-confirm", pkg="session",
         tests=["TestRefusedSyncDoesNotRunUndoWithASecondConfirmation",
                "TestRefusedConfirmationLatchesChatAndReportsTheSaveErrorWithoutRetry"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\tif err != nil {
\t\tstate.exclude(batch)
\t\tstate.refuse(err)
\t} else {
""",
             new="""\tif err != nil {
\t\tstate.exclude(batch)
\t\t_ = s.confirmPath(filepath.Join(state.store.dir(), archiveCurrentFile))
\t\tstate.refuse(err)
\t} else {
""")]),
    dict(id=11, job="session-order", name="session-refusal-reply-loses-guidance", pkg="session",
         tests=["TestRefusedConfirmationLatchesChatAndReportsTheSaveErrorWithoutRetry",
                "TestRefusedConfirmationWithNoWaiterReportsOnNextSave",
                "TestRefusedConfirmationDoesNotBlockOtherChats"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""const ChatSaveRefusedReply = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
""",
             new="""const ChatSaveRefusedReply = "Sorry, I couldn't save this chat. Please send your message again."
""")]),
    dict(id=12, job="session-repair", name="repair-cuts-valid-later-line", pkg="session",
         tests=["TestReopenKeepsErrorForDamagedLineBeforeGoodLines",
                "TestReopenKeepsGoodLaterDayAfterDamagedOlderDay"],
         patches=[dict(
             file="pkg/session/archive_recovery.go",
             old="""\t\tswitch {
\t\tcase !valid && !last, valid && tail.cut >= 0:
\t\t\ttail.interiorDamage = true
\t\t\treturn nil
\t\tcase !valid && tail.cut < 0:
\t\t\ttail.cut = offset
\t\tcase valid && rec.holdsModelSlot():
""",
             new="""\t\tswitch {
\t\tcase !valid && tail.cut < 0:
\t\t\ttail.cut = offset
\t\tcase valid && rec.holdsModelSlot():
""")]),
    dict(id=13, job="session-repair", name="repair-omits-rebuilt-order-rows", pkg="session",
         tests=["TestReopenRebuildsOrderForSavedModelTail"],
         patches=[dict(
             file="pkg/session/archive_recovery.go",
             old="""\tfor _, row := range rows {
\t\tif _, err := s.appendOrdinalRowLocked(row); err != nil {
\t\t\treturn err
\t\t}
\t}
\treturn fileutil.SyncDir(s.dir())
""",
             new="""\treturn fileutil.SyncDir(s.dir())
""")]),
    dict(id=14, job="session-repair", name="window-repair-drops-protected-fields", pkg="session",
         tests=["TestReopenRepairsOlderWindowImageKeepingExclusions",
                "TestReopenDropsOrderWhoseModelLineIsMissing"],
         patches=[dict(
             file="pkg/session/archive_backend.go",
             old="""\tif repairCount {
\t\t// Confirm the replacement before publishing it. Neither the cursor nor
\t\t// protected exclusions and projections are inferred from the row count.
\t\tif batch == nil {
""",
             new="""\tif repairCount {
\t\tmeta.Retracted = nil
\t\tmeta.ClearFloor = 0
\t\t// Confirm the replacement before publishing it. Neither the cursor nor
\t\t// protected exclusions and projections are inferred from the row count.
\t\tif batch == nil {
""")]),
    dict(id=15, job="session-repair", name="window-replacement-unconfirmed", pkg="session",
         tests=["TestOlderWindowImageStaysUntilItsReplacementIsConfirmed",
                "TestOlderWindowReplacementChecksDirectoryConfirmation"],
         patches=[dict(
             file="pkg/session/archive_backend.go",
             old="""\t\tif batch == nil {
\t\t\tif err := b.writeMetaLocked(key, meta, fileutil.WriteFileAtomicSyncDir); err != nil {
\t\t\t\treturn WindowView{}, err
\t\t\t}
""",
             new="""\t\tif batch == nil {
\t\t\tif err := b.writeMetaLocked(key, meta, fileutil.WriteFileAtomic); err != nil {
\t\t\t\treturn WindowView{}, err
\t\t\t}
""")]),
    dict(id=16, job="session-isolation-window", name="kept-window-stale-after-non-add", pkg="session",
         tests=["TestWindowKeptViewIsDroppedOnNonAddChangesAndRestart"],
         patches=[dict(
             file="pkg/session/archive_backend.go",
             old="""func (b *archiveBackend) stageMetaLocked(store *ArchiveDayStore, m archiveBackendMeta, batch *chatSaveBatch) error {
\tb.kept.drop(store)
\treturn b.stageMetaImageLocked(store, m, batch)
}
""",
             new="""func (b *archiveBackend) stageMetaLocked(store *ArchiveDayStore, m archiveBackendMeta, batch *chatSaveBatch) error {
\treturn b.stageMetaImageLocked(store, m, batch)
}
""")]),
    dict(id=17, job="session-isolation-window", name="kept-window-stale-after-projection", pkg="session",
         tests=["TestWindowKeptViewIsDroppedOnNonAddChangesAndRestart"],
         patches=[dict(
             file="pkg/session/transcript_effects.go",
             old="""\taddr, err := w.appendRecord(rec)
\tif err == nil {
\t\tw.us.backend.kept.drop(w.store)
\t}
\tif err = w.finish(ctx, err); err != nil {
""",
             new="""\taddr, err := w.appendRecord(rec)
\tif err = w.finish(ctx, err); err != nil {
""")]),
    dict(id=18, job="session-isolation-window", name="kept-eight-mib-budget-off-by-line", pkg="session",
         tests=["TestWindowKeepsLinesUpToEightMiBPerChat",
                "TestWindowKeepsEightyMiBAcrossChats"],
         patches=[dict(
             file="pkg/session/window_kept.go",
             old="""\tc.seen[addr] = struct{}{}
\tc.bytes += n
}
""",
             new="""\tc.seen[addr] = struct{}{}
\tc.bytes += n + 1
}
""")]),
    dict(id=19, job="session-isolation-window", name="kept-window-not-grown-on-append", pkg="session",
         tests=["TestWarmWindowReusesKeptLinesWithoutReadingDisk",
                "TestOneHeldConfirmationDoesNotBlockOtherChats"],
         patches=[dict(
             file="pkg/session/window_kept.go",
             old="""\tentry, epoch, warm := b.kept.get(store)
\tif !warm {
\t\treturn nil
\t}
\tif entry.view.State.Count != slot.Ordinal || bytes <= 0 {
""",
             new="""\tentry, epoch, warm := b.kept.get(store)
\tif !warm || bytes > 0 {
\t\treturn nil
\t}
\tif entry.view.State.Count != slot.Ordinal || bytes <= 0 {
""")]),
    dict(id=20, job="session-order", name="close-logs-saved-on-timeout", pkg="session",
         tests=["TestCloseLogsNotConfirmedWhenAConfirmationIsStillHeld"],
         patches=[dict(
             file="pkg/session/unified.go",
             old="""\t\tcase <-us.saver.done:
\t\t\tslog.Warn("chat storage cleanup did not finish within the shutdown allowance")
\t\tdefault:
\t\t\tslog.Warn("chat saves not confirmed within the shutdown allowance")
""",
             new="""\t\tcase <-us.saver.done:
\t\t\tslog.Info("chat saved")
\t\tdefault:
\t\t\tslog.Info("chat saved")
""")]),
    dict(id=21, job="session-order", name="pages-built-before-waiting-lines", pkg="session",
         tests=["TestWaitingReaderIsServedBeforeAChatWithNoWaiter"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\t\tif len(states) != 0 || s.publishOnePage() {
\t\t\tcontinue
\t\t}
""",
             new="""\t\tif s.publishOnePage() || len(states) != 0 {
\t\t\tcontinue
\t\t}
"""),
             dict(
             file="pkg/session/chat_save_pages.go",
             old="""\ts.mu.Lock()
\tdefer s.mu.Unlock()
\tif s.hasPendingLocked() {
\t\treturn nil, pageSaveHooks{}, 0
\t}
\tvar first *pendingChatSave
""",
             new="""\ts.mu.Lock()
\tdefer s.mu.Unlock()
\tvar first *pendingChatSave
"""),
             dict(
             file="pkg/session/chat_save_pages.go",
             old="""\tif background {
\t\tif s.hasPendingLocked() {
\t\t\treturn nil
\t\t}
\t} else if s.closed {
\t\treturn nil
\t}
""",
             new="""\tif !background && s.closed {
\t\treturn nil
\t}
""")]),
    dict(id=22, job="session-order", name="no-waiter-priority-order", pkg="session",
         tests=["TestWaitingReaderIsServedBeforeAChatWithNoWaiter"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\tsort.Slice(ready, func(i, j int) bool {
\t\ta, b := ready[i], ready[j]
\t\taWaiting, bWaiting := a.hasPendingWaiter(), b.hasPendingWaiter()
\t\tif aWaiting != bWaiting {
\t\t\treturn aWaiting
\t\t}
\t\treturn a.pending[0].ready < b.pending[0].ready
\t})
""",
             new="""\tsort.Slice(ready, func(i, j int) bool {
\t\ta, b := ready[i], ready[j]
\t\treturn a.pending[0].ready < b.pending[0].ready
\t})
""")]),
    dict(id=23, job="session-order", name="midnight-skips-directory-confirm", pkg="session",
         tests=["TestMidnightRolloverConfirmsInOrderAndKeepsOldBytes"],
         patches=[dict(
             file="pkg/session/chat_save_admission.go",
             old="""\tdir := store.dir()
\t// The old mark with an absent active file is a valid intermediate state.
\t// A previous process may have performed the rename but not confirmed it.
\tif err := s.confirmDirectory(dir); err != nil {
\t\treturn err
\t}
\treturn fileutil.WriteFileAtomicConfirmed(filepath.Join(dir, archiveDayMarkFile), []byte(roll.to+"\\n"), 0o600, s.syncFile)
""",
             new="""\tdir := store.dir()
\treturn fileutil.WriteFileAtomicConfirmed(filepath.Join(dir, archiveDayMarkFile), []byte(roll.to+"\\n"), 0o600, s.syncFile)
""")]),
    dict(id=24, job="session-order", name="waitsaved-missing-chat-succeeds", pkg="session",
         tests=["TestWaitSavedErrorsForMissingOrDeletedChat"],
         patches=[dict(
             file="pkg/session/chat_save_drain.go",
             old="""func (us *UnifiedStore) captureChatSaveLocked(id string, store *ArchiveDayStore) (*pendingChatSave, uint64, error) {
\tif _, err := us.readMetaLocked(id); err != nil {
\t\treturn nil, 0, err
\t}
\treturn us.saver.admit(store, chatSaveBatch{}, true)
}
""",
             new="""func (us *UnifiedStore) captureChatSaveLocked(id string, store *ArchiveDayStore) (*pendingChatSave, uint64, error) {
\treturn us.saver.admit(store, chatSaveBatch{}, true)
}
""")]),
    dict(id=25, job="session-order", name="canceled-wait-stays-blocked", pkg="session",
         tests=["TestCanceledWaitLeavesWithoutCancelingTheWrite"],
         patches=[dict(
             file="pkg/session/chat_saver.go",
             old="""\t\tchanged := state.changed
\t\ts.mu.Unlock()
\t\tselect {
\t\tcase <-ctx.Done():
\t\t\ts.mu.Lock()
\t\t\treturn ctx.Err()
\t\tcase <-changed:
\t\t\ts.mu.Lock()
\t\t}
""",
             new="""\t\tchanged := state.changed
\t\ts.mu.Unlock()
\t\t<-changed
\t\ts.mu.Lock()
""")]),
]

JOBS = ["session-order", "session-isolation-window", "session-repair", "agent", "gateway"]


def by_id(fid):
    for f in FAULTS:
        if f["id"] == fid:
            return f
    raise SystemExit("unknown fault id %s" % fid)


def job_faults(job):
    return [f for f in FAULTS if f["job"] == job]


def all_files():
    files = []
    for f in FAULTS:
        for p in f["patches"]:
            if p["file"] not in files:
                files.append(p["file"])
    return files


def cmd_files(_args):
    for p in all_files():
        print(p)


def cmd_check(_args):
    bad = 0
    for f in FAULTS:
        for i, p in enumerate(f["patches"]):
            if not os.path.exists(p["file"]):
                print("MISSING %s fault %d" % (p["file"], f["id"]))
                bad += 1
                continue
            text = open(p["file"], encoding="utf-8").read()
            n = text.count(p["old"])
            if n != 1:
                print("BADCOUNT fault %d patch %d %s count=%d" % (f["id"], i, p["file"], n))
                bad += 1
    print("CHECK faults=%d files=%d bad=%d" % (len(FAULTS), len(all_files()), bad))
    return 1 if bad else 0


def cmd_apply(args):
    f = by_id(int(args[0]))
    for p in f["patches"]:
        text = open(p["file"], encoding="utf-8").read()
        n = text.count(p["old"])
        if n != 1:
            print("APPLY-REFUSED fault %d %s count=%d" % (f["id"], p["file"], n), file=sys.stderr)
            return 3
        open(p["file"], "w", encoding="utf-8").write(text.replace(p["old"], p["new"], 1))
    return 0


def cmd_show(args):
    f = by_id(int(args[0]))
    print(json.dumps(dict(id=f["id"], name=f["name"], pkg=f["pkg"], job=f["job"], tests=f["tests"])))


def cmd_plan(args):
    job = args[0]
    out = []
    for f in job_faults(job):
        out.append(dict(id=f["id"], name=f["name"], pkg=f["pkg"], tests=f["tests"]))
    print(json.dumps(out))


def cmd_classify(args):
    log, rc = args[0], int(args[1])
    try:
        text = open(log, encoding="utf-8", errors="replace").read()
    except OSError:
        text = ""
    build_failed = ("[build failed]" in text or "[setup failed]" in text
                    or "build constraints exclude" in text)
    if build_failed:
        print("BUILD-FAILED -")
        return 0
    passed = re.search(r"^--- PASS: (Test\w+)", text, re.M)
    failed = re.search(r"^--- FAIL: (Test\w+)", text, re.M)
    if rc == 0 and passed and "FAIL\t" not in text and "\nFAIL\n" not in text:
        print("GREEN -")
        return 0
    if failed:
        print("red %s" % failed.group(1))
        return 0
    if "test timed out" in text:
        print("red (timeout)")
        return 0
    print("red (run-failed rc=%d)" % rc)
    return 0


def main():
    cmds = {"check": cmd_check, "files": cmd_files, "apply": cmd_apply,
            "plan": cmd_plan, "show": cmd_show, "classify": cmd_classify}
    if len(sys.argv) < 2 or sys.argv[1] not in cmds:
        raise SystemExit("usage: faults.py check|files|plan <job>|show <id>|apply <id>|classify <log> <rc>")
    sys.exit(cmds[sys.argv[1]](sys.argv[2:]) or 0)


if __name__ == "__main__":
    main()
