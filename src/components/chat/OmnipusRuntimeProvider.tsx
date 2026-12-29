// Wraps the app with AssistantUI's runtime context and manages the WebSocket lifecycle.
// Lives in AppShell so the WebSocket stays connected across all screens.

import { lazy, Suspense, useEffect, useRef } from "react";
import { AssistantRuntimeProvider } from "@assistant-ui/react";
import { useOmnipusRuntime } from "@/lib/omnipus-runtime";
import { useChatStore } from "@/store/chat";
import { getPendingFirstSend } from "@/store/chat/first-send";
import { readSessionListWithChatAnswer, refreshSessionListForOpenedConnection } from "@/store/chat/routing";
import { useConnectionStore } from "@/store/connection";
import { useUiStore } from "@/store/ui";
import { startMemoryObserver, addMemoryObserver } from "@/lib/memory-observer";
import { enterBlockedNoChat } from "@/store/session/newChatKey";
import { useSessionStore, attachSessionCursorFields, attachAlreadyInFlight, noteAttachSent } from "@/store/session";
import { trackAttachAnswer } from "@/store/attachRefusal";
import { WsConnection } from "@/lib/ws";
import { queryClient } from "@/lib/queryClient";
import type { Session, SessionDetail } from "@/lib/api";
import {
  BashOutputUI,
  ExecLegacyUI,
  WorkspaceShellLegacyUI,
  WorkspaceShellDotLegacyUI,
  WorkspaceShellBgLegacyUI,
  WorkspaceShellBgDotLegacyUI,
} from "./tools/BashOutput";
import { FileReadPreviewUI, FileReadAliasDotUI } from "./tools/FileReadPreview";
import { FileWriteConfirmUI, FileWriteAliasDotUI, EditFileConfirmUI, AppendFileConfirmUI } from "./tools/FileWriteConfirm";
import { FileTreeViewUI, FileListAliasDotUI, FileTreeDirectoryUI } from "./tools/FileTreeView";
import { WebSearchResultUI, WebSearchCanonicalUI } from "./tools/WebSearchResult";
import { WebFetchPreviewUI, WebFetchLegacyUI } from "./tools/WebFetchPreview";
import { BrowserNavigateUI, BrowserNavigateUnderscoreUI } from "./tools/BrowserNavigate";
import { WebServeUI, ServeWebUI } from "./tools/WebServeUI";
import { ServeWorkspaceUI } from "./tools/ServeWorkspaceUI";
import { RunInWorkspaceUI } from "./tools/RunInWorkspaceUI";
import { SetGoalToolUI } from "./tools/SetGoalToolUI";
import { CreateTaskToolUI, UpdateTaskToolUI, RunTaskToolUI, DeleteTaskToolUI } from "./tools/TaskToolUI";
import { ConnectChannelToolUI } from "./tools/ConnectChannelToolUI";
import { CreateImageToolUI } from "./tools/CreateImageToolUI";
import { startConnectionOutageReporting } from "@/lib/connection-outage-report";
import {
  BrowserClickUI, BrowserClickUnderscoreUI,
  BrowserTypeUI, BrowserTypeUnderscoreUI,
  BrowserScreenshotUI, BrowserScreenshotUnderscoreUI,
  BrowserGetTextUI, BrowserGetTextUnderscoreUI,
  BrowserWaitUI, BrowserWaitUnderscoreUI,
  BrowserEvaluateUI, BrowserEvaluateUnderscoreUI,
} from "./tools/BrowserTool";

// Email draft cards are the only mail-specific code in the always-mounted
// runtime provider. Keep their registrations live, but load the implementation
// after the entry graph has rendered so the Mail feature does not inflate the
// production entry bundle.
const LazyDraftLinkToolUIs = lazy(async () => {
  const module = await import("./tools/DraftLink");
  return { default: module.DraftLinkToolUIs };
});

// Manages the memory pressure observer lifecycle.
// Starts the polling loop on mount and wires heap-level transitions into the connection store.
function MemoryObserverLifecycle() {
  const setLiteMode = useConnectionStore((s) => s.setLiteMode)

  useEffect(() => {
    const observer = startMemoryObserver()
    const unsubscribe = addMemoryObserver((snap) => {
      // Activate lite mode at 250 MiB; deactivate if heap drops back below 200 MiB.
      if (snap.level === 'lite_mode' || snap.level === 'critical') {
        setLiteMode(true)
      } else if (snap.level === 'ok') {
        setLiteMode(false)
      }
      // dev_warn: no liteMode change — just the console.info already emitted
      // by the observer itself (in memory-observer.ts).
    })
    return () => {
      observer.dispose()
      unsubscribe()
    }
    // setLiteMode is a stable Zustand reference.
     
  }, [])

  return null
}

// Resolves the last-active agent id for a session when re-seeding the
// header/composer on WS (re)connect. Always prefers active_agent_id
// (post-handover) over the creating agent_id, and never downgrades a known
// live value to the creating agent.
//
// Resolution order:
//   1. The LIVE store value when the session matches — it already reflects the
//      attached session's owner. Preferring it first means a transient
//      reconnect can never be clobbered by a stale session-detail cache.
//   2. The cached ['session-detail', id] — set fresh by the route loader on a
//      full reload (the case this fix targets); active_agent_id ?? agent_id.
//   3. The cached ['sessions'] list entry; active_agent_id ?? agent_id.
//   4. null — leave the live store untouched.
export function resolveLastActiveAgentId(sessionId: string): string | null {
  const session = useSessionStore.getState();
  if (session.activeSessionId === sessionId && session.activeAgentId) {
    return session.activeAgentId;
  }

  const detail = queryClient.getQueryData<SessionDetail>(['session-detail', sessionId]);
  if (detail?.session) {
    return detail.session.active_agent_id ?? detail.session.agent_id ?? null;
  }

  const list = queryClient.getQueryData<Session[]>(['sessions']);
  const fromList = list?.find((s) => s.id === sessionId);
  if (fromList) {
    return fromList.active_agent_id ?? fromList.agent_id ?? null;
  }

  return null;
}

// Minimal surface of WsConnection used by reattachActiveSession — just the
// send method — so the reattach logic can be unit-tested without a real
// WebSocket. Pick keeps the signature exactly in sync with WsConnection.send
// (typed against ClientFrame) so a real connection is assignable.
export type ReattachSender = Pick<WsConnection, 'send'> & Partial<Pick<WsConnection, 'socketGeneration'>>;

// Re-binds the active session to a freshly-opened WS connection (the onConnected
// path). Extracted from the inline handler so the failed-reattach branch can be
// tested directly: a FAILED send must PRESERVE the existing transcript bucket
// (no replay will rebuild it), while a SUCCESSFUL send resets the bucket so the
// gateway's replay repopulates it from scratch.
//
// setConnectionError is injected so the helper can surface the "please reload"
// error without reaching into the connection store directly.
// Returns true when the attach frame was sent (replay in flight), false otherwise.
export function reattachActiveSession(
  conn: ReattachSender,
  setConnectionError: (msg: string | null) => void,
): boolean {
  const activeSessionId = useSessionStore.getState().activeSessionId;
  if (!activeSessionId) {
    return false;
  }
  // '__pending' is a local sentinel, never an attachable session ID.
  // An ordinary first send keeps its user bubble and waits for explicit
  // delivery Retry; any other stuck '__pending' is reset to "no session".
  if (activeSessionId === "__pending") {
    const chat = useChatStore.getState();
    if (getPendingFirstSend(chat)) {
      return false; // Keep the user's bubble; reconnect is not permission to resend.
    }
    enterBlockedNoChat("stuck-pending");
    return false;
  }
  const chat = useChatStore.getState();
  if (getPendingFirstSend(chat)?.sessionId === activeSessionId) {
    // A recovered acknowledgement has no cursor. Reconnect checks that chat;
    // it never retransmits the first message or restores old permission choices.
    return chat.reattachFirstSend(conn);
  }
  // Re-seed the header/composer agent from the authoritative last-active agent
  // BEFORE replay starts. After a handover (e.g. Mia → Jim) a full reload must
  // keep the header on Jim (active_agent_id), not revert to the creating agent.
  //
  // This re-binds the SAME, already active session; it is not an open
  // (agent-first navigation spec, "Foreground commitment and bounded read" 2).
  // So it only fills an owner the store does not know yet. It must not go
  // through setActiveSession: that clears the attached type and title (a main
  // chat would lose its participant control) and records the session under the
  // CURRENT workspace - which, while the user is entering another workspace or
  // after that entry failed, is not this session's workspace, and would replace
  // that workspace's remembered chat (#1449). A live owner is already the value
  // resolveLastActiveAgentId returns, so there is nothing to re-seed then.
  if (useSessionStore.getState().activeAgentId == null) {
    const seedAgentId = resolveLastActiveAgentId(activeSessionId);
    if (seedAgentId) useSessionStore.setState({ activeAgentId: seedAgentId });
  }
  // #823 catch-up redesign (BE-DESIGN.md §6.1): send this bucket's own
  // numbered cursor (if any) so the gateway can answer with an incremental
  // catch-up instead of a full replay — the same wiring attachToSession uses
  // (src/store/session.ts::attachSessionCursorFields). A first-ever attach
  // (no cursor yet) sends the bare frame, same as before Step 0 removed the
  // legacy `since` field.
  // One owner of the initial attach: workspace entry may already have sent
  // this session's attach_session and its replay is in flight — a second one
  // would replay the whole transcript again.
  if (attachAlreadyInFlight(activeSessionId, conn)) return true;
  const sent = conn.send({
    type: "attach_session",
    session_id: activeSessionId,
    ...attachSessionCursorFields(activeSessionId),
  });
  if (!sent) {
    // send() returned false — socket closed between onopen and here. Preserve
    // local state (do not wipe bucket) and surface an error. The replaying
    // flag is only set after a successful send, so there is nothing to roll
    // back and the composer stays enabled.
    setConnectionError('Failed to reattach session — please reload');
    return false;
  }
  // The gateway will confirm catch-up completion (or send a session_snapshot)
  // — mark the session's BUCKET as replaying (same as attachToSession) until
  // that lands. The bucket flag, not the flat foreground one, is what the
  // session-list refresh gate and the in-flight check read.
  noteAttachSent(activeSessionId, conn);
  useChatStore.getState().setReplaying(true);
  // #823 catch-up redesign (BE-DESIGN.md §6.1): the bucket is NO LONGER
  // wiped here on success either — the cursor just sent carries it across
  // the reattach. Only an explicit `session_snapshot` frame wipes history
  // now (src/store/chat/slices/catchup-frames.ts). See this file's own
  // reattach.test.ts for the rewritten test and its full Q3 provenance.
  return true;
}

// Manages WebSocket connection lifecycle — renders nothing, only side effects.
function WsLifecycle() {
  const handleFrame = useChatStore((s) => s.handleFrame);
  const setConnection = useConnectionStore((s) => s.setConnection);
  const setConnected = useConnectionStore((s) => s.setConnected);
  const setConnectionError = useConnectionStore((s) => s.setConnectionError);
  const setReconnectState = useConnectionStore((s) => s.setReconnectState);
  const connectionRef = useRef<WsConnection | null>(null);

  useEffect(() => {
    // Notifications spec §14.4: report a lost connection once it is back.
    const stopOutageReporting = startConnectionOutageReporting();
    const conn = new WsConnection({
      onFrames: (frames) => {
        for (const frame of frames) {
          trackAttachAnswer(frame)
          handleFrame(frame)
        }
      },
      onConnected: async () => {
        setConnected(true);
        setConnectionError(null);
        // Notifications §8.4.3 rule 4: every successful (re-)authentication
        // refetches the centre list, so a delete or clear missed while
        // offline is applied on reconnect (US-2 AC-4).
        void queryClient.invalidateQueries({ queryKey: ['notifications'] });
        // Re-bind any in-flight session to the freshly-opened WS so the
        // gateway's per-connection sessionID is restored. Without this, a
        // browser-suspended WS that auto-reconnects on focus would cause the
        // next user message to spawn a new session and the agent loses
        // transcript context. The reattach logic (seed agent, success/failure
        // bucket handling) lives in reattachActiveSession so it can be unit
        // tested directly.
        //
        // Reattach BEFORE draining: settle a dead kickoff before another send
        // can reuse __pending, or attach a known session before sending into it.
        // An unconfirmed ordinary first send deliberately remains __pending;
        // its explicit record keeps that slot occupied and pauses queue draining.
        // Reconnect alone never retransmits that first message.
        const chatIsRestored = reattachActiveSession(conn, setConnectionError);
        // Lifecycle recovery must not wait for replay publication: the list is
        // read when the chat's answer starts, not at a catch_up_complete that
        // may be held back. Without a chat it is read right away.
        refreshSessionListForOpenedConnection({ chatIsRestored });
        // Drain any messages that were buffered while the connection was down.
        useChatStore.getState().drainOutboundQueue();
      },
      onDisconnected: () => {
        // A retired effect connection must not overwrite its replacement's state.
        if (connectionRef.current !== conn) return;
        const chatState = useChatStore.getState();
        useConnectionStore.getState().recordDisconnect(
          chatState.isStreaming ? chatState.lastAssistantMessageId : null,
        );
        // C8: a socket close mid-turn means the terminal (done/error) frame for
        // any in-flight turn will never arrive on THIS connection. Clear the
        // streaming/in-flight state now so the composer re-enables and the
        // "thinking" spinner resolves instead of wedging. If the turn is still
        // alive server-side, the reconnect + attach_session replay rebuilds the
        // correct state (and the gateway re-emits a terminal frame).
        useChatStore.getState().clearStreamingState();
      },
      onChatAnswer: readSessionListWithChatAnswer,
      onError: setConnectionError,
      onReplayNotice: (sessionId, message) => {
        const ui = useUiStore.getState();
        // Reopening the same large chat must not stack persistent notices.
        if (ui.toasts.some(toast => toast.sessionId === sessionId && toast.message === message)) return;
        ui.addToast({ sessionId, message, variant: 'default', duration: 0 });
      },
      // Fix 2: wire reconnect phase changes into the connection store so the
      // chat header banner can show live progress (attempt N / gave_up CTA).
      onReconnectStateChange: (phase, attempt) => setReconnectState(phase, attempt),
    });
    conn.connect();
    connectionRef.current = conn;
    setConnection(conn);

    return () => {
      conn.disconnect();
      stopOutageReporting();
      connectionRef.current = null;
      setConnection(null);
    };
    // Store methods are stable Zustand references — intentional empty deps
     
  }, []);

  return null;
}

export function OmnipusRuntimeProvider({ children }: { children: React.ReactNode }) {
  const runtime = useOmnipusRuntime();

  return (
    <AssistantRuntimeProvider runtime={runtime}>
      {/*
       * Tool UI registrations — each component calls useAssistantToolUI on mount.
       * Tool name → UI component mapping. Underscore names match pkg/sysagent/tools/ exports
       * (Omnipus convention); dot-notation names match BRD C.6.1.4 spec. Both registered
       * to handle either naming convention from the agent.
       *   bash              → BashOutputUI              (canonical, unified shell tool — ADR-036)
       *   exec / workspace_shell / workspace.shell / workspace_shell_bg /
       *   workspace.shell_bg → *LegacyUI              (legacy aliases, old transcripts only)
       *   read_file         → FileReadPreviewUI         (canonical, pkg/tools/filesystem.go)
       *   file.read         → FileReadAliasDotUI        (BRD alias, old transcripts only)
       *   write_file        → FileWriteConfirmUI        (create/overwrite file)
       *   file.write        → FileWriteAliasDotUI       (BRD alias, old transcripts only)
       *   edit_file         → EditFileConfirmUI         (targeted string replacement)
       *   append_file       → AppendFileConfirmUI       (append to file)
       *   list_directory    → FileTreeDirectoryUI       (canonical, pkg/tools/filesystem.go — #898)
       *   list_dir          → FileTreeViewUI            (legacy alias, old transcripts only)
       *   file.list         → FileListAliasDotUI        (BRD alias, old transcripts only)
       *   search_web        → WebSearchCanonicalUI      (canonical, pkg/tools/web.go — #898)
       *   web_search        → WebSearchResultUI         (legacy alias, old transcripts only)
       *   fetch_url         → WebFetchPreviewUI         (canonical, fetch a URL)
       *   web_fetch         → WebFetchLegacyUI          (legacy alias)
       *   serve_web         → ServeWebUI                (canonical, pkg/tools/web_serve.go::ToolNameWebServe — static or dev, kind field)
       *   web_serve         → WebServeUI                (legacy form, old transcripts only)
       *   serve_workspace   → ServeWorkspaceUI          (back-compat alias → WebServeUI)
       *   run_in_workspace  → RunInWorkspaceUI          (back-compat alias → WebServeUI)
       *   browser_navigate  → BrowserNavigateUnderscoreUI (underscore alias)
       *   browser.navigate  → BrowserNavigateUI         (registered dotted name)
       *   browser_click     → BrowserClickUnderscoreUI  (underscore alias)
       *   browser.click     → BrowserClickUI            (registered dotted name)
       *   browser_type      → BrowserTypeUnderscoreUI   (underscore alias)
       *   browser.type      → BrowserTypeUI             (registered dotted name)
       *   browser_screenshot → BrowserScreenshotUnderscoreUI (underscore alias)
       *   browser.screenshot → BrowserScreenshotUI      (registered dotted name)
       *   browser_get_text  → BrowserGetTextUnderscoreUI (underscore alias)
       *   browser.get_text  → BrowserGetTextUI          (registered dotted name)
       *   browser_wait      → BrowserWaitUnderscoreUI   (underscore alias)
       *   browser.wait      → BrowserWaitUI             (registered dotted name)
       *   browser_evaluate  → BrowserEvaluateUnderscoreUI (underscore alias)
       *   browser.evaluate  → BrowserEvaluateUI         (registered dotted name)
       *   set_goal          → SetGoalToolUI             (ADR-082 D9: goal record card, anchored at the call)
       *   create_task       → CreateTaskToolUI          (#1683: readable task card)
       *   update_task       → UpdateTaskToolUI          (#1683: readable task card)
       *   run_task          → RunTaskToolUI             (#1683: readable task card)
       *   delete_task       → DeleteTaskToolUI          (#1683: readable task card)
       *   connect_channel   → ConnectChannelToolUI      (BDD-8.4: WhatsApp pairing QR in the requesting chat)
       */}
      <BashOutputUI />
      <ExecLegacyUI />
      <WorkspaceShellLegacyUI />
      <WorkspaceShellDotLegacyUI />
      <WorkspaceShellBgLegacyUI />
      <WorkspaceShellBgDotLegacyUI />
      <FileReadPreviewUI />
      <FileReadAliasDotUI />
      <FileWriteConfirmUI />
      <FileWriteAliasDotUI />
      <EditFileConfirmUI />
      <AppendFileConfirmUI />
      <FileTreeDirectoryUI />
      <FileTreeViewUI />
      <FileListAliasDotUI />
      <WebSearchCanonicalUI />
      <WebSearchResultUI />
      <WebFetchPreviewUI />
      <WebFetchLegacyUI />
      <ServeWebUI />
      <WebServeUI />
      <ServeWorkspaceUI />
      <RunInWorkspaceUI />
      <BrowserNavigateUI />
      <BrowserNavigateUnderscoreUI />
      <BrowserClickUI />
      <BrowserClickUnderscoreUI />
      <BrowserTypeUI />
      <BrowserTypeUnderscoreUI />
      <BrowserScreenshotUI />
      <BrowserScreenshotUnderscoreUI />
      <BrowserGetTextUI />
      <BrowserGetTextUnderscoreUI />
      <BrowserWaitUI />
      <BrowserWaitUnderscoreUI />
      <BrowserEvaluateUI />
      <BrowserEvaluateUnderscoreUI />
      <SetGoalToolUI />
      <CreateTaskToolUI />
      <UpdateTaskToolUI />
      <RunTaskToolUI />
      <DeleteTaskToolUI />
      <ConnectChannelToolUI />
      <CreateImageToolUI />
      <Suspense fallback={null}>
        <LazyDraftLinkToolUIs />
      </Suspense>
      <MemoryObserverLifecycle />
      <WsLifecycle />
      {children}
    </AssistantRuntimeProvider>
  );
}
