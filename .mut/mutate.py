"""Apply one #2054 mutation by exact text replacement (each old text must occur exactly once).
usage: python3 .mut/mutate.py <id>   (run from the worktree root)
"""
import sys

SM = 'src/components/library/mark-ask/submitMarkAsk.ts'
OL = 'src/store/chat/slices/outbound-lifecycle.ts'
BS = 'src/lib/bound-send.ts'
DR = 'src/store/chat/drafts.ts'

MUTATIONS = {
    'a1': ('submitMarkAsk no longer sends the file workspace as the asserted workspace', [
        (SM, '    assertedWorkspaceId: workspaceId,\n', ''),
    ]),
    'a2': ('sendTargetOf ignores the asserted workspace (uses the chat workspace)', [
        (OL, '  const workspaceId = assertedWorkspaceOf(submission)\n    ??', '  const workspaceId = (undefined as string | undefined)\n    ??'),
    ]),
    'b': ('Retry uses the chat workspace instead of the stored submission asserted one', [
        (OL, "  const asserted = targetSid === '__pending' ? undefined : assertedWorkspaceOf(submissionForMessage(messageId))",
             "  const asserted = undefined as string | undefined"),
    ]),
    'c1': ('restoreSubmission puts the text back without the asserted workspace', [
        (BS, '  restoreIntoDraft(key, { ...input, ...(sub.assertedWorkspaceId ? { assertedWorkspaceId: sub.assertedWorkspaceId } : {}) }, reason)',
             '  restoreIntoDraft(key, input, reason)'),
    ]),
    'c2': ('keepInDraft drops the asserted workspace of the kept text', [
        (BS, '    ...withRecoveredAsk(draft, text, assertedWorkspaceId),', '    ...withRecoveredAsk(draft, text, undefined),'),
    ]),
    'd': ('an ask counts only while its exact recovered text is whole in the box (File-line key replaced by exact-text match)', [
        (DR, '    const n = left.get(ask.fileLine) ?? 0\n', '    const n = whole(ask) ? 1 : 0\n'),
    ]),
    'e': ('occurrence count removed: one File line in the box keeps every ask with that line', [
        (DR, '    left.set(ask.fileLine, n - 1)\n', ''),
    ]),
    'f': ('local refusal removed: a box naming two workspaces is sent', [
        (BS, '  if (draftNamesTwoWorkspaces(draft)) {', '  if (false && draftNamesTwoWorkspaces(draft)) {'),
    ]),
    'g': ('restoreMoved does not copy the recovered-ask list to the new chat', [
        (DR, '    ...(moving.recoveredAsks ? { recoveredAsks: [...moving.recoveredAsks, ...(draft.recoveredAsks ?? [])] } : {}),\n', ''),
    ]),
    'h': ('the old client guard is back (submitMarkAsk refuses a chat of another workspace, as before 7d127adfc)', [
        (SM, "import { useSessionStore } from '@/store/session'\n",
             "import { useSessionStore } from '@/store/session'\n"
             "import { useDraftStore } from '@/store/chat/drafts'\n"
             "import { loadedSessionWorkspaceId } from '@/store/chat/slices/outbound-lifecycle'\n"
             "function sessionWorkspaceId(sessionId: string): string | null | undefined {\n"
             "  const loaded = loadedSessionWorkspaceId(sessionId)\n"
             "  if (loaded !== undefined) return loaded\n"
             "  const { keyBySession, newChats } = useDraftStore.getState()\n"
             "  const key = keyBySession[sessionId]\n"
             "  const created = key ? newChats[key] : undefined\n"
             "  return created ? created.workspaceId : undefined\n"
             "}\n"),
        (SM, "  if (!useConnectionStore.getState().isConnected) throw new Error(MARK_ASK_TEXT.notConnected)\n",
             "  const chatWorkspace = sessionWorkspaceId(sessionId)\n"
             "  if (chatWorkspace !== undefined && chatWorkspace !== workspaceId) throw new Error('The open chat belongs to a different workspace than this file. Open a chat in this workspace, then send.')\n"
             "  if (!useConnectionStore.getState().isConnected) throw new Error(MARK_ASK_TEXT.notConnected)\n"),
    ]),
    'q': ('the queued submission loses its asserted workspace (passGate enqueues it without the id)', [
        (BS, '    submission: sub,\n  })\n  if (!queued) restoreSubmission(sub, SEND_TEXT.notConnected)',
             '    submission: { ...sub, assertedWorkspaceId: undefined },\n  })\n  if (!queued) restoreSubmission(sub, SEND_TEXT.notConnected)'),
    ]),
    'r': ('a Retry button is mounted again on the finished (non-streaming) assistant row; it re-sends the last user text', [
        ('src/components/chat/ChatScreen.tsx', "            <StaticCopyButton text={message.content ?? ''} />\n",
             "            <StaticCopyButton text={message.content ?? ''} />\n"
             "            {message.status === 'error' && (\n"
             "              <Button variant=\"ghost\" aria-label=\"Retry \u2014 resend the last user message\" onClick={() => { const u = [...useChatStore.getState().messages].reverse().find((m) => m.role === 'user'); if (u) useChatStore.getState().sendMessage(u.content) }}>Retry</Button>\n"
             "            )}\n"),
    ]),
}

if __name__ == '__main__':
    mid = sys.argv[1]
    if mid == 'list':
        print(' '.join(MUTATIONS))
        sys.exit(0)
    desc, edits = MUTATIONS[mid]
    for path, old, new in edits:
        src = open(path, encoding='utf-8').read()
        count = src.count(old)
        if count != 1:
            print(f'MUTATION-APPLY-FAILED {mid}: {path} has {count} matches', flush=True)
            sys.exit(3)
        open(path, 'w', encoding='utf-8').write(src.replace(old, new))
    print(f'mutation {mid}: {desc}', flush=True)
