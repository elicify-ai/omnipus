/**
 * delegation-hidden.spec.ts — E2E regression net for the DEFAULT (non-verbose)
 * chat display policy introduced by commit 8e1bf1b9 (Fix 2, user-approved
 * 2026-07-16): a completed delegation turn's SubagentBlock card is hidden
 * from the chat thread unless "Verbose chat" is turned on
 * (`shouldRenderSubagentSpan`, src/lib/toolVisibility.ts — gates on
 * `verboseChatEnabled`, default false, src/store/chatPreferences.ts's
 * `useChatPreferencesStore`).
 *
 * The four sibling specs affected by 8e1bf1b9 (subagent.spec.ts,
 * handoff.spec.ts, replay-fidelity.spec.ts test (b), and
 * cancel-cross-channel.spec.ts) all opt INTO verbose chat
 * (tests/e2e/fixtures/verbose-chat.ts's `enableVerboseChat`) so their own
 * sub-turn MECHANICS assertions (spawn/expand/nesting/step-count/cancel/
 * replay) keep working against the thread-based
 * `[data-testid="subagent-collapsed"]` signal. None of them assert the
 * DEFAULT policy itself — this file is that test: no card by default, card
 * appears once verbose chat is turned on.
 *
 * UPDATE (2026-09-24, lane sq-gwfix): the "then shows one once verbose chat
 * is turned on" half above is now FALSE and was the confirmed CI failure
 * (GitHub run 35997069836): `expect(locator('[data-testid="subagent-collapsed"]')
 * .filter({ hasText: 'delegation-hidden-<ts>' })).toHaveCount(1)` received 0.
 * Root cause, verified against current `src/`: ADR-091 D7/D10 (commit
 * 66362240d, "delete the nested child-step rendering — SubagentBlock, its
 * ChatScreen mounts, and shouldRenderSubagentSpan") deleted `SubagentBlock`
 * and its gate UNCONDITIONALLY — not just its default-hidden behaviour.
 * `shouldRenderSubagentSpan` no longer exists in `src/lib/toolVisibility.ts`
 * at all, so there is nothing left for `verboseChatEnabled` to gate for this
 * card at ANY setting; a repo-wide grep finds zero producers of
 * `data-testid="subagent-collapsed"` in `src/`. The everything-BEFORE the
 * toggle (live delegate call, zero-card-by-default assertion, the Settings
 * toggle itself) is unaffected and — per the same CI run — passed; only the
 * final "card reappears" assertion is wrong. Fixed by re-pointing that tail
 * at the surface ADR-091 D7/AC-7 actually gives a reader instead: the
 * `delegate` tool-call chip (visible in the thread unconditionally, not
 * gated by verbose chat either — see `shouldRenderToolCall`'s `delegate`
 * case) plus the ActivityPanel row and its open control into the child's
 * own session (ActivityPanel.tsx, ADR-091 D7/FR-E-004). See the test body's
 * own comments for the replacement assertions. This mirrors the fix already
 * applied to replay-fidelity.spec.ts test (b) for the identical root cause.
 *
 * UPDATE (2026-09-25, e2efix lane, CI run 36026415761): CI exposed a
 * LIFETIME bug in this test's own structure — the panel is unreachable at
 * idle. ActivityBar.tsx mounts NOTHING when hasOpenAgentChildren ||
 * panelOpen || hasFailedRecent is false (shouldMount, ActivityBar.tsx:94);
 * after the settings round-trip the panel state is gone, the delegation is
 * complete, and the old post-goBack openActivityPanel could only ever pass
 * by racing the child's completion. The panel is now opened IN FLIGHT
 * (right after the delegate chip renders) and held open through the
 * completedDelegation wait; the row/status/open-control assertions run
 * there, BEFORE the toggle. The post-toggle tail keeps the assertions that
 * need no panel (zero subagent-collapsed, exactly one delegate chip);
 * closeActivityPanel is gone with its only call site.
 *
 * UPDATE (2026-09-28, delegation-hidden-224 lane, CI run 36373062469 job
 * 108773503946): the child's task asked for a bash `echo` — but the parent
 * prompt names no target agent, so the child ran as Jim, whose explicit
 * ADR-090 bash Deny made it refuse; the parent then woke on the hand-back,
 * re-delegated the command to General Purpose and polled twice more — 5
 * delegate calls where the tail pins exactly one (badge count 1 vs 5). The
 * child's task now needs no tool at all ("reply with the single word done,
 * use no tool"), which is agent-independent. Assertions, timeouts and the
 * count(1) pin are unchanged.
 *
 * UPDATE (2026-07-17): the two root causes the history block below
 * documents are now BOTH fixed.
 *   (1) `src/routes/_app/sessions.$sessionId.tsx`'s loader no longer
 *       pre-sets `activeSessionId`, so `SessionRoute`'s attach effect sees a
 *       genuine mismatch on deep-link navigation and actually sends
 *       `attach_session` — the missing `"ws: replay_start"` log line
 *       reproduction #2 (below) reported should no longer occur.
 *   (2) `tests/e2e/fixtures/session-setup.ts`'s `openSession()` — the
 *       button-click flow reproduction #2 blames for masking
 *       replay-fidelity.spec.ts test (b) from ever reaching this code path —
 *       has been replaced with `openSessionByDeepLink`, which navigates
 *       straight to `/#/sessions/{id}`; every caller (including
 *       replay-fidelity.spec.ts test (b)) now reaches the real attach/replay
 *       path again.
 * Despite both fixes, this file deliberately KEEPS the live-delegation
 * approach it was rewritten around (see the section below) rather than
 * reverting to a transcript-seeded span: the original blocking finding —
 * reproduction #1, a seeded `spawn` + nested-tool-call transcript rendering
 * as flat top-level bubbles instead of reconstructing a
 * `subagent-collapsed` card — was never confirmed to be CAUSED by either
 * root cause above (the read of `replay.go`'s own span-bracketing logic
 * "looks correct for this exact dataset", per the original note below), so
 * re-deriving this spec from seeded replay would be a new, unverified
 * change, not a re-application of either fix. Left as a follow-up rather
 * than attempted here.
 *
 * ── Why this is a LIVE-delegation test, not a transcript-seeded one ────────
 *
 * The original design for this file used the same deterministic,
 * transcript-seeded WS-replay seam replay-fidelity.spec.ts's test (b)
 * established (write transcript.jsonl directly with a `spawn` call bracketing
 * a nested `shell` call via `parent_tool_call_id`, then open the session so
 * pkg/gateway/replay.go's streamReplay reconstructs the subagent span).
 *
 * That seam was tried and DID NOT reconstruct a span in this checkout, verified
 * two independent ways against a real scratch gateway (build/omnipus,
 * commit 8e1bf1b9, 2026-07-16):
 *   1. DOM inspection after opening a session seeded with the exact dataset
 *      replay-fidelity.spec.ts test (b) uses: the nested entry
 *      (`entry-nested-1`, empty content, one `shell` tool call carrying
 *      `parent_tool_call_id: "c1"`) rendered as its OWN top-level
 *      `[data-testid="assistant-message"]` bubble with its own "Copy message"
 *      button — not as a nested step inside a
 *      `[data-testid="subagent-collapsed"]` card. No `subagent-collapsed`,
 *      `subagent-expanded`, or `activity-bar` testid appeared anywhere in the
 *      DOM.
 *   2. Gateway `--debug` logs: navigating directly from `/` to
 *      `/#/sessions/{id}` (the same deep-link seam tool-order.spec.ts's
 *      `openSessionByDeepLink` uses) never produced a `"ws: replay_start"`
 *      structured log line — i.e. `pkg/gateway/websocket.go`'s
 *      `handleAttachSession` (and therefore `streamReplay`'s span-bracketing
 *      logic) was never invoked for that navigation at all. The rendered
 *      content most likely came from `fetchSessionDetail`'s REST response via
 *      the route loader (`src/routes/_app/sessions.$sessionId.tsx`), not from
 *      WS replay — plausibly because the loader's own `setActiveSession` call
 *      makes `SessionRoute`'s attach-effect guard
 *      (`activeSessionId !== session.id`) see the session as "already
 *      attached" and skip sending `attach_session` entirely.
 *
 * This reproduced identically across three separate sessions/attempts, and
 * `pkg/gateway/replay.go`'s own `buildSpawnIDsWithChildren` /
 * `streamReplay` source (read directly) looks correct for this exact
 * dataset — so the gap is not in that function, and not something this
 * spec's data could route around. Root-causing further (whether the
 * fix belongs in `SessionRoute`'s attach guard or elsewhere) is out of
 * qa-lead scope (test-only, no src/pkg changes) — flagged as a finding in
 * this run's report instead of worked around, per this task's explicit
 * instruction to "report the limitation honestly" if replay doesn't rebuild
 * spans reliably. Notably, replay-fidelity.spec.ts's own test (b) — which
 * depends on this exact mechanism — has never been observed to actually pass
 * end-to-end in this checkout: it's independently blocked before reaching
 * this code path by session-setup.ts's `openSession()` clicking a button
 * ("Open sessions panel") that no longer exists in current `src/` (the same
 * drift tool-order.spec.ts's header documents), so this replay gap was never
 * surfaced by CI.
 *
 * Given that, this spec uses the LIVE delegation code path instead (the same
 * one subagent.spec.ts / handoff.spec.ts already rely on and that this
 * whole task treats as trustworthy) — but only ONE live delegate call, not
 * two: it never reloads or re-opens the session. A live delegation's span
 * lives in `useChatStore`'s in-memory state the instant `subagent_start`/
 * `subagent_end` arrive over the WS (`pkg/gateway/websocket.go`'s
 * `eventForwarder`, a different code path from replay's `streamReplay` and
 * unaffected by the gap above). Toggling verbose chat via Settings and
 * navigating back is a same-page, client-side HashRouter route change (no
 * `page.reload()`, no re-navigation to `/#/sessions/{id}`) — the Zustand
 * store's in-memory `message.spans` survives untouched, so the SAME
 * already-completed live span is what `shouldRenderSubagentSpan` re-evaluates
 * against on each side of the toggle. This isolates exactly the variable
 * under test (the verbose-chat gate) without re-exercising the broken replay
 * path a second time.
 *
 * Cost note: like subagent.spec.ts / handoff.spec.ts / cancel-cross-channel.spec.ts,
 * this test requires OPENROUTER_API_KEY_CI and a real delegate round-trip
 * (observed 150-300s under suite load per those files' own comments) — it is
 * NOT a cheap/deterministic test despite living next to ones that are. Not
 * run as part of this change's verification pass for the same reason the
 * four live-LLM specs above weren't re-run — `npx playwright test
 * delegation-hidden.spec.ts --list` was used instead to confirm it parses.
 */

import { expect, type Page } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { chatInput, assistantMessages } from './fixtures/selectors';
import { freshChat, type FreshChat } from './fixtures/session-setup';
import { completedDelegation, type DelegationFrame } from './fixtures/delegation-completion';
import { requireLiveModelKeys } from './fixtures/e2e-model-keys';

// Global storageState provides pre-authenticated session (see playwright.config.ts + global-setup.ts).
// Deliberately does NOT call enableVerboseChat — this spec asserts the
// DEFAULT (verbose-off) policy for its first half.

// Open the Activity panel — mirrors replay-fidelity.spec.ts's own helper of
// the same name (ADR-091 D7/FR-E-004 surface). (Its closeActivityPanel
// companion was removed 2026-09-25 with its only call site: after the
// settings round-trip the bar is not mounted at idle to receive an Escape
// — see the test tail's comment.) Idempotent open
// avoids steered-session-stop.spec.ts's documented trap: a second
// unconditional click while the panel is already open lands on the Radix
// Sheet's own overlay/backdrop (a modal), not the bar, and the click is lost.
async function openActivityPanel(page: Page): Promise<void> {
  const bar = page.locator('[data-testid="activity-bar"]');
  await expect(bar).toBeVisible({ timeout: 15_000 });
  if ((await bar.getAttribute('aria-expanded')) !== 'true') {
    await bar.click();
  }
  await expect(bar).toHaveAttribute('aria-expanded', 'true', { timeout: 15_000 });
}


const framesByPage = new WeakMap<Page, DelegationFrame[]>();

test.beforeEach(async ({ page }) => {
  const frames: DelegationFrame[] = [];
  framesByPage.set(page, frames);
  page.on('websocket', socket => {
    if (!new URL(socket.url()).pathname.endsWith('/chat/ws')) return;
    socket.on('framereceived', ({ payload }) => {
      let frame: DelegationFrame;
      try { frame = JSON.parse(payload.toString()) as DelegationFrame; } catch { return; }
      if (['subagent_start', 'subagent_end', 'done', 'tool_call_start'].includes(String(frame.type))) frames.push(frame);
    });
  });
  await page.goto('/');
});

// Helper: assert the live-model keys are present (mirrors subagent.spec.ts's
// requireApiKey — this test drives a real LLM delegate call).
function requireApiKey(): void {
  requireLiveModelKeys('delegation-hidden.spec.ts')
}

// Helper: start a fresh chat session and route to Jim (delegate-capable —
// mirrors subagent.spec.ts's startFreshChat; Mia's guide persona refuses to
// delegate, see that file's own comment).
async function startFreshChat(page: import('@playwright/test').Page): Promise<FreshChat> {
  // The banner "New Chat" button this guarded click targeted is REMOVED
  // (founder decision D7 — no New-chat UI entry anywhere), so the
  // isVisible guard had stopped firing and this helper had silently lost
  // its empty-thread guarantee. freshChat (public REST create + the SPA's
  // own deep-link route) restores it unconditionally.
  //
  // 2026-10-18 (release run 39029558027): create the empty chat FOR the
  // delegating agent, exactly as subagent.spec.ts's startFreshChat does. The
  // old shape — freshChat for the selected agent, THEN selectAgent(Jim) —
  // checked the empty thread on the fresh session and then clicked Jim's row,
  // which navigates to Jim's MAIN chat (selectors.ts::selectAgent), so the test
  // ran in a long-lived thread shared with every earlier attempt: retry #1
  // counted 4 delegate badges (attempt 0's two plus its own two). The
  // empty-transcript assertion now runs on the session the test sends into.
  const chat = await freshChat(page, process.env.E2E_DELEGATION_AGENT_NAME || /Jim/i);
  await expect(assistantMessages(page)).toHaveCount(0, { timeout: 10_000 });
  return chat;
}

test(
  // RENAMED 2026-09-24 (lane sq-gwfix, CI run 35997069836): the old title
  // ("...then shows one once verbose chat is turned on") described behaviour
  // ADR-091 D7/D10 deleted — see the file's 2026-09-24 UPDATE comment above.
  'default policy: a completed live delegation never shows a subagent-collapsed card (deleted by ADR-091); the Activity panel row + open control are verified while the panel is held open from in-flight through completion, and the delegate line + zero-card rule persist across the verbose-chat toggle (no reload)',
  async ({ page }) => {
    requireApiKey();
    // 300s budget: one live delegate round-trip (parent delegate + a no-tool
    // child reply) plus the Settings toggle + reopen. Matches the sibling
    // specs' documented 150-300s range for a single delegate call under
    // suite load (see handoff.spec.ts's (b) comment for the same figure).
    test.setTimeout(300_000);

    const chat = await startFreshChat(page);

    const label = `delegation-hidden-${Date.now()}`;
    const frames = framesByPage.get(page)!;
    // Discard prior-session replay before submitting this test's request.
    frames.length = 0;
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });

    // Given: verbose chat is OFF — the default for a fresh browser context.
    // playwright.config.ts's storageState (tests/e2e/fixtures/.auth/admin.json)
    // seeds only auth-related localStorage keys; it carries no
    // "omnipus-chat-preferences" entry, and each Playwright test runs in its
    // own fresh browser context, so useChatPreferencesStore.verboseChatEnabled
    // rehydrates to its default, `false` (src/store/chatPreferences.ts).

    // When: a real delegation completes. Deterministic prompt mirrors
    // handoff.spec.ts's (b) — explicit tool name, exact arguments, no prose.
    // The child's task deliberately needs NO tool (changed 2026-09-28, CI run
    // 36373062469 job 108773503946): the prompt names no target agent, so the
    // child ran as Jim, whose explicit ADR-090 bash Deny made the old echo
    // task refuse — the parent then woke on the hand-back, re-delegated the
    // command to General Purpose and polled twice more, emitting 5 delegate
    // calls where this test pins exactly one. A no-tool task is
    // agent-independent: any child can reply "done" unaided.
    //
    // agent_id is named explicitly (2026-10-18, release run 39029558027):
    // since 7ed881cbf (2026-10-09) delegate REQUIRES an explicit target
    // (pkg/tools/delegate_run.go::validateRequest — "agent_id is required and
    // must be a non-empty string"); there is no implicit caller substitution
    // any more. The old argument list named no target, so the model's first
    // call was refused, it retried with an agent_id of its own choosing, and
    // the thread carried two delegate calls where this test pins exactly
    // one. The delegating agent's OWN id keeps the child the same agent the
    // old untargeted call ran (the seeded self-edge,
    // pkg/coreagent/seed.go), so the child's no-tool task is unchanged.
    // The child writes about 200 words first (no tool), so the Activity bar stays open
    // long enough for the test to open it (CI run 51703692446; a one-word reply could end first).
    await input.fill(
      [
        'Call the `delegate` tool exactly once, right now, with these arguments:',
        `  agent_id: "${chat.agentId}"`,
        `  label: "${label}"`,
        '  task: "You are the subagent. Write a plain text of about 200 words about the weather, then end it with the single word \\"done\\". Do not use any tool."',
        'Do not reply in prose. Do not call any other tool. Call delegate now.',
      ].join('\n'),
    );
    await input.press('Enter');

    // IN-FLIGHT ANCHOR: the delegated event line renders the moment the
    // child's span lands (subagent_start arrives ~immediately after the
    // parent emits the call) — while the span is still open. It is the
    // earliest reliably-mountable moment for the Activity bar: subagent_start
    // puts an agent item in `running`, satisfying ActivityBar.tsx's
    // mount gate (showAgents = agentOpen || failedAgents ||
    // panelOpen-retention — `if (!showAgents && !showCommands) return null`,
    // ActivityBar.tsx::ActivityBar). The no-tool child completes fast (one LLM turn, no
    // tool round-trip — faster than the old "echo hello" child), but the
    // panel open does not race the child's duration: it fires from this
    // anchor within a render of the span's birth, and panelOpen (React state
    // on the unchanged ChatScreen mount) holds the bar up through completion
    // regardless of when subagent_end lands. The historical race this
    // reordering removed was against the OLD post-settings panel open (CI run
    // 36026415761: attempt 1 lost at 28.9s, retry #1 won it at 27.2s) — a
    // race a faster child would only make worse, which is why the anchor, not
    // the child's runtime, is what the open rests on.
    //
    // UPDATE 2026-09-27: fe1e2406a (delegation-chat-surface spec D2) hid the
    // delegate tool-call badge from the default non-verbose thread, so the
    // old `[data-testid="tool-call-badge"][data-tool="delegate"]` anchor was
    // a dead locator. The grey event line IS the default-thread delegation
    // surface now — and it is the line's OWN birth that proves "the call
    // happened" while the delegation is still in flight. Birth-kind list +
    // label filter, for the reasons subagent.spec.ts test (a) states in full.
    const delegateLine = page
      .locator(
        '[data-testid="delegation-event-line"][data-event-kind="delegated"], [data-testid="delegation-event-line"][data-event-kind="started"]',
      )
      .filter({ hasText: label });
    await expect(delegateLine.first()).toBeVisible({ timeout: 60_000 });

    // And the other half of this file's charter, pinned directly now that
    // fe1e2406a made it the actual policy: in the DEFAULT (verbose-off)
    // thread the delegate tool-call badge is HIDDEN — zero badges, even while
    // this test's own delegation is demonstrably in flight (the line above
    // proves it is). Visibility here is computed per render from the same
    // records the line derives from (shouldRenderToolCall's `delegate` case
    // returns false when verbose chat is off), so a single count is exact,
    // not a race.
    await expect(page.locator('[data-testid="tool-call-badge"][data-tool="delegate"]')).toHaveCount(0);

    // Open the panel WHILE the delegation is in flight; panelOpen (React
    // state on this unchanged ChatScreen mount) then keeps the bar mounted
    // through the completedDelegation wait below and up to the settings
    // navigation.
    await openActivityPanel(page);

    // One background delegation can produce multiple parent prose messages.
    // Require the matching child to succeed and its parent turn to complete;
    // neither model prose nor a bubble count proves that contract.
    await expect.poll(() => completedDelegation(frames, label), { timeout: 240_000 }).not.toBeNull();
    // The turn may still be closing after a longer child text: 30 s, still red if the button stays (CA ruling 25 Dec 03:57Z).
    await expect(page.getByTestId('stop-btn')).not.toBeVisible({ timeout: 30_000 });

    // Then: the thread renders no subagent-collapsed card by default, even
    // though a real delegation genuinely happened (the differentiation this
    // whole file exists to prove — not "nothing rendered because nothing was
    // constructed"). Assert-then-hold rules out a late-arriving card.
    const collapsedBlocks = page.locator('[data-testid="subagent-collapsed"]');
    await expect(collapsedBlocks).toHaveCount(0);
    await page.waitForTimeout(1_000);
    await expect(collapsedBlocks).toHaveCount(0);

    // And: the surface that actually replaced the deleted card — the
    // Activity panel's row for this delegation, plus its open control into
    // the child's own session (ActivityPanel.tsx, ADR-091 D7/FR-E-004) — is
    // reachable and reports success. The panel is ALREADY OPEN: it was
    // opened in flight (right after the delegate chip first rendered, while
    // the child's span was open) and stays open across the
    // completedDelegation wait above — panelOpen is component-local React
    // state on an unchanged ChatScreen mount, and nothing between the open
    // and this check navigates. The row is retained through completion by
    // useRunningActivity's recentlyFinished (successes included, cap 8).
    // Verifying the row BEFORE the toggle (not after) is the structural fix
    // for CI run 36026415761 — see the tail comment below for why the panel
    // is unreachable after the settings round-trip.
    const row = page.locator('[data-testid="activity-row"]', { hasText: label });
    await expect(row).toBeVisible({ timeout: 15_000 });
    await expect(row).toHaveAttribute('data-status', 'success', { timeout: 15_000 });
    await expect(row.locator('[data-testid="activity-row-open"]')).toBeVisible();

    // When: verbose chat is turned ON via the real user-facing toggle. The
    // old Settings "Chat" tab is Profile → Chat display now (Settings
    // redesign D-3 row 10): the legacy /#/settings?tab=chat link the spec
    // itself keeps ("also the chat leave-search link") makes the router
    // redirect to /profile#chat-display (src/routes/_app/settings.tsx::
    // Route beforeLoad). Still a client-side HashRouter route change, NOT a
    // page.reload(): the hash-only navigation and the in-app redirect leave
    // the Zustand chat store's in-memory spans for the turn above untouched
    // (see file header).
    await page.goto('/#/settings?tab=chat');

    const verboseSwitch = page.getByRole('switch', { name: 'Verbose chat' });
    await expect(verboseSwitch).toBeVisible({ timeout: 10_000 });
    await expect(verboseSwitch).toHaveAttribute('aria-checked', 'false');
    await verboseSwitch.click();
    await expect(verboseSwitch).toHaveAttribute('aria-checked', 'true');

    // And when: navigating back to the SAME chat (browser back — restores
    // the chat route this test's session was opened at by freshChat's deep
    // link; no re-open by the test).
    await page.goBack();
    await expect(input).toBeVisible({ timeout: 15_000 });
    // The counts below are about THIS test's session, so pin that the back
    // navigation landed on it (the same binding attribute freshChat's deep
    // link waits on — fixtures/session-setup.ts::openSessionByDeepLink).
    await expect(page.locator(`[data-active-session-id="${chat.sessionId}"]`)).toBeVisible({ timeout: 15_000 });

    // Then: the deleted subagent-collapsed card does NOT come back under
    // verbose chat either (CONFIRMED CI FAILURE, GitHub run 35997069836 —
    // see this file's 2026-09-24 UPDATE above). ADR-091 D7/D10 (66362240d)
    // deleted SubagentBlock and shouldRenderSubagentSpan unconditionally —
    // there is no verbose/non-verbose branch left for this element at all,
    // so re-asserting zero here (not just assuming it from the pre-toggle
    // check) is the whole point: a card that quietly came back ONLY under
    // verbose chat would slip past the earlier assertion alone.
    await expect(collapsedBlocks).toHaveCount(0);

    // And: the delegate tool-call badge — the VERBOSE-chat delegation surface
    // (shouldRenderToolCall's `delegate` case returns true only under verbose
    // chat since fe1e2406a, delegation-chat-surface spec D2/AC-9) — is there
    // exactly once, because this test made exactly one delegate call. This is
    // the mirror of the default-half's count(0) above: together they pin the
    // toggle actually flipping the badge surface OFF→ON; the grey event line
    // renders in BOTH halves (independent of the toggle), which is why the
    // line carries the default-view guarantee on its own.
    //
    // The count is the number of DIFFERENT delegate calls the agent made in
    // this chat (distinct call_id on tool_call_start), at least 1: after its
    // one delegation the agent may legitimately call delegate again to ask for
    // the status (CI run 51703692446, job 159831882433: "completed, done"), and
    // each call is its own badge. The delegation itself stays pinned to exactly
    // one: one distinct span_id on subagent_start. The 0 before the toggle is
    // unchanged.
    // Both sets are read from the CURRENT frames each time they are used (the
    // agent's status call can arrive late), only from this chat's session, and
    // only valid non-empty ids count.
    const validId = (v: unknown): v is string => typeof v === 'string' && v.length > 0;
    const delegateCallIds = (): Set<string> =>
      new Set(
        frames
          .filter(f => f.type === 'tool_call_start' && f.tool === 'delegate' && f.session_id === chat.sessionId)
          .map(f => f.call_id)
          .filter(validId),
      );
    // Exactly one child in this chat, whatever its label (a second child with
    // another label must fail too).
    const delegateSpanIds = (): Set<string> =>
      new Set(
        frames
          .filter(f => f.type === 'subagent_start' && f.session_id === chat.sessionId)
          .map(f => f.span_id)
          .filter(validId),
      );
    const delegateBadges = page.locator('[data-testid="tool-call-badge"][data-tool="delegate"]');
    // At least one delegate call, exactly one child in this chat, and one badge
    // per different delegate call. The badges are counted first, the calls
    // after, so a call that arrives late just makes the poll try again.
    await expect
      .poll(
        async () => {
          const badges = await delegateBadges.count();
          const calls = delegateCallIds().size;
          return { atLeastOne: calls >= 1, badgesEqualCalls: badges === calls, spans: delegateSpanIds().size };
        },
        { timeout: 30_000 },
      )
      .toEqual({ atLeastOne: true, badgesEqualCalls: true, spans: 1 });

    // The panel is deliberately NOT re-opened after the toggle: the
    // settings round-trip is a cross-pattern route swap that unmounts
    // ChatScreen, so panelOpen is reset — and with the delegation complete,
    // no open child and no failure, ActivityBar.tsx's shouldMount
    // (= hasOpenAgentChildren || panelOpen || hasFailedRecent,
    // ActivityBar.tsx:94) is false: the bar mounts NOTHING at idle and the
    // panel has no other entry point in the SPA (ActivityBar.tsx's panel
    // render is its only one). The old tail (openActivityPanel + row checks
    // + closeActivityPanel here) could only pass by racing the child's
    // completion before the settings round-trip — exactly the flakiness CI
    // run 36026415761 exposed (attempt 1 lost at 28.9s, retry #1 won at
    // 27.2s). The row + status + open-control assertions above now hold the
    // panel open from in-flight through completion, BEFORE the toggle; this
    // tail keeps the two post-toggle assertions that need no panel.
  },
);
