# Spec: the Library shows only the active workspace (epic #2082)

| Field | Value |
|---|---|
| Epic | elicify-ai/omnipus#2082 "Library active workspace only" (P2, area:spa) |
| Spec writer | Claude Sonnet 5.5 (lane: spec writing, 10 Dec 2026) |
| Code read | engine-upstream `release/v0.1.1` at `f3b441f5597ce0ccb8952f6a054058db51fa5b39` (worktree `/workspace/wt-2082-spec`) |
| Governing rulings | `decisions/2026-12-04-ca-library-workspace-bound.md` (rules 1 to 6, addenda 02:20Z, 05:20Z, 07:30Z, 07:40Z, 10:05Z); CA brief, issue comment 7597570442, 10 Dec (final; the 4 Dec ruling is the base); CA message 10 Dec 19:19Z (R2 allowance, section 3) |
| Related rulings | `decisions/2026-12-05-ca-2054-attach-from-library-shape.md` (#2054 picker); `decisions/2026-12-04-founder-2085-chats-delete-with-workspace.md` (not in this code) |
| Contract change | None (CA brief; section 14) |
| Status | Draft for checkpoint 1 (CA spec check), then the founder-questions page. Open questions: section 16 |

Labels used below: **[V cmd]** verified by the named command or file read in this session; **[I]** inferred, not run or not traced.

---

## 1. What changes, in plain words

Today the Library can show every workspace as a top-level folder, and a person can move between workspaces inside it. After this epic the Library shows exactly one workspace, the active one. The "all workspaces" top level is switched off (the code stays, founder 4 Dec 02:14Z: "disable, not delete"). A link to a file of another workspace is not refused: it switches the active workspace and the chat to that workspace (the way the sidebar does when you pick a workspace) and then opens the file. Two things must not get lost on the way: text the person typed but did not send, and the Attach-from-Library picker of #2054 must not become a second way out of the workspace.

Simplest path (CA brief): front end only, no second switching mechanism, no new route, no server change.

## 2. Existing codebase context

### 2.1 Symbols

| Symbol | File:line (base f3b441f55) | Role in this work |
|---|---|---|
| `LibraryAddress.workspaceId` doc "undefined = the virtual root" | `src/components/library/LibraryExplorer.tsx:132` | modify (doc and meaning) [V sed] |
| `initialWorkspaceId` prop | `LibraryExplorer.tsx:150-154` | modify |
| `onWorkspaceChange` "null for the virtual root" | `LibraryExplorer.tsx:177-186` | modify |
| `workspaceId` derived (`address?.workspaceId ?? null`) | `LibraryExplorer.tsx:296-300` | modify |
| `workspacesQuery` (`fetchLibraryWorkspaces`) | `LibraryExplorer.tsx:427-432` | keep (still backs the workspace name and the Move/Copy destination list) |
| `handleOpenWorkspaceNode` | `LibraryExplorer.tsx:931-935` | keep code, unreachable by default |
| `handleGoRoot` and crumb `library-crumb-root` | `LibraryExplorer.tsx:936-940`, `1005-1020` | disable (no move up past the workspace root) |
| root list render (`workspaceId === null ? ...`) | `LibraryExplorer.tsx:1247-1285` | keep code, unreachable by default |
| `LibraryTransferDialog` (Move/Copy across workspaces, D-9) | `LibraryExplorer.tsx:1433-1449`; `LibraryTransferDialog.tsx:1-12`; after a transfer the explorer stays (`goTo(workspaceId, null)`, line 803) | NOT changed (file operation, not navigation); see Q3 |
| `LibraryPanel` (`key={suppliedContext.workspaceId ?? 'root'}`, `onWorkspaceChange`) | `src/components/library/LibraryPanel.tsx:99-120` | modify |
| `/library` route (omitted `workspace` = virtual root, header comment lines 11-13; presence announce line 73; `navigate` line 103) | `src/routes/_app/library.tsx` | modify |
| Sidebar Library button `openPanel('library', {})` | `src/components/layout/Sidebar.tsx:720`; `activeWorkspaceId` already read at line 81 | modify [V sed] |
| `useWorkspacesStore.activeWorkspaceId` (`null` = "All workspaces"), `setActiveWorkspaceId` | `src/store/workspacesStore.ts:9-13,44` | reuse, unchanged |
| Workspace pick path: `setActiveWorkspaceId(id)` then `navigate({to:'/workspaces/$workspaceId/chat', params:{workspaceId:id}})` | `Sidebar.tsx:595-596` and `648-649` | reuse as THE switch path [V sed]; the chat of Y is whatever `enterWorkspaceChat(Y)` opens (remembered chat), `WorkspaceTabContainer.tsx:196-232` |
| Header Library toggle `openPanel(panelId, {workspaceId})` | `src/components/workspaces/WorkspaceTabBar.tsx:153` | unchanged, already scoped [V sed] |
| `openLibraryAt(target)` (chat links, sent-file card, open notice, auto-open) | `src/components/library/openLibraryAt.ts:47-52`; callers `ChatLibraryLink.tsx:47`, `AssistantMediaItem.tsx:41`, `LibraryOpenNotice.tsx:66`, `store/chat/slices/open-in-library-frames.ts:65` | modify: the one place that learns to switch [V grep] |
| Mail callers already passing a workspace | `mail/MailPanel.tsx:1761`, `mail/MailAttachmentViewer.tsx:175` (the mail panel's own workspace) | unchanged [I] |
| `libraryPageHref` (`/#/library?workspace=&path=`) | `src/lib/chatLinks.ts:151` | unchanged (existing link shape, no new route) |
| SP-29 panel follow on route workspace change | `WorkspaceTabContainer.tsx:114-181`; `panel-shell/workspaceSwitch.ts:9-29` | interaction to protect (R-1, section 15) |
| `clearLibraryAttachments()` on route workspace change | `WorkspaceTabContainer.tsx:188-197`; `lib/library-attachment.ts:90-92` (clears the OPEN draft's staged picks) | interaction to protect (draft trap) |
| Per-chat draft store (page lifetime, keyed by chat key) | `src/store/chat/drafts.ts:1-12,80,161` | the draft the trap is about |
| `getLibraryErrorMessage` (server reason on any status) | `src/components/library/libraryErrorMessage.ts:69-79` | modify |
| Attach-from-library picker on base | `src/components/chat/ComposerMediaLibrary.tsx:88-93` (lists `GET /workspaces/{activeWorkspaceId}/media`) | check only (trap 2) [V sed] |

### 2.2 Impact

| Symbol modified | Risk | Direct dependents (d=1) | Indirect (d=2) |
|---|---|---|---|
| `LibraryExplorer` root/crumb/address meaning | HIGH (1,679-line file, many test files mount it) | `LibraryPanel`, `/library` route; tests in section 3 | `useLibraryCrossTabRefresh`, `LibrarySearchBar`, `LibraryCreateMenu`, `KnowledgePanel` (accept `workspaceId: null`; unchanged) |
| `openLibraryAt` | MEDIUM | 4 chat callers (above) | `ChatLibraryLink` tests, `LibraryOpenNotice` tests |
| Sidebar Library button | LOW | `Sidebar.test.tsx`, `Sidebar.panelGuard*.test.tsx` | the other Sidebar test files that mock the workspace store (CA: run all) |
| `/library` route | MEDIUM | `-library.test.tsx`, `-library.deep-link.test.tsx`, `side-panel-deeplink.spec.ts` | `panelTabPresence` |
| `getLibraryErrorMessage` | LOW | 7 call sites in `LibraryExplorer.tsx` (lines 672-787), `LibraryNewVaultDialog`, `XlsxPreview`, `LibraryPdfPreview`, `useLibraryFileEditor` [V grep] | none |

### 2.3 Execution flows

| Flow | Relevance |
|---|---|
| Chat link click -> `ChatLibraryLink.onClick` -> `openLibraryAt` -> `leaveGateThen` -> `openPanel('library',{workspaceId,path})` -> `LibraryPanel` -> `LibraryExplorer` | where the cross-workspace switch is inserted |
| Sidebar workspace pick -> `setActiveWorkspaceId` -> navigate to `/workspaces/Y/chat` -> `WorkspaceTabContainer` binds workspace, `enterWorkspaceChat(Y)`, SP-29 panel follow, `clearLibraryAttachments()` | the "header path" the CA says to reuse |
| Panel Expand / new tab -> `/library?workspace=&path=&folder=&popout=` -> `LibraryRoute` | route handling changes |

## 3. R2 allowance: the tests that pin the "all workspaces" root

Source: CA message in `#cross-team`, 10 Dec 19:19Z, relayed by the lead. **No new founder yes is needed** (so this is not a founder question). The founder ruled on 4 Dec (`#delivery` 02:14Z): the root is disabled, not deleted. Under R2: a test that asserts the root is REACHABLE may be re-aimed to assert it is NOT reachable from any entry point; a test of the kept code itself stays. **Every changed test carries this comment line:** `// Re-aimed per decisions/2026-12-04-ca-library-workspace-bound.md ruling 1 (founder #delivery 4 Dec 02:14Z) and the R2 allowance of the CA, 10 Dec 19:19Z: the all-workspaces root is disabled, not deleted.` The test author writes it; the developer edits no test file (section 13).

All lines are from base `f3b441f55` [V grep -n over `src` and `tests`, then sed of each block].

### 3.1 RE-AIMED (assert "reachable"; become "not reachable / opens the active workspace"): 9 test cases in 4 files

| # | File:line | Test | What it pins today | New assertion |
|---|---|---|---|---|
| 1 | `src/components/library/LibraryExplorer.test.tsx:262` | "lists every workspace as a top-level node when opened with no initial workspace" (describe at 261) | root list of all workspaces renders | no `library-workspace-node-*` buttons render; no workspace list; no entries call for a null workspace |
| 2 | `LibraryExplorer.test.tsx:284` | "renders the search bar DISABLED at the virtual root, wrapping the workspace list" | disabled search bar over the workspace list | with an active workspace the one search bar is ENABLED and no workspace list is wrapped |
| 3 | `LibraryExplorer.test.tsx:303` | "drills into a workspace on click, scoping subsequent listing calls to it" | click a workspace node | no node to click; opening the active workspace lists its entries (`fetchLibraryEntries('ws-1','',false)`) |
| 4 | `LibraryExplorer.test.tsx:829` | "does NOT render the New Folder action at the virtual root" | waits for `library-workspace-node-ws-1` (line 834) | wait line changes; the "no New Folder when no workspace resolves" assertion stays true |
| 5 | `LibraryExplorer.test.tsx:1522` | "does not render the panel at the virtual root" | waits for `library-workspace-node-ws-1` (line 1525) | wait line changes; "knowledge info is not asked when no workspace resolves" stays |
| 6 | `src/components/layout/Sidebar.test.tsx:296` (assert 305: `openPanel('library', {})`) | "the Library nav entry opens the Library panel at the virtual root" | empty context | `openPanel('library', { workspaceId: <active> })` |
| 7 | `src/components/layout/Sidebar.panelGuard.matrix.test.tsx:185` (assert 198) and `:204` (assert 211); header comment lines 7-19 | DISCARD confirm and clean-immediate open `{ id:'library', context:{} }` | empty context | `context: { workspaceId: 'ws-1' }` (the same value `Sidebar.panelGuard.test.tsx:196-205` already expects) |
| 8 | `src/routes/_app/-library.test.tsx:138` (assert 143) | "renders LibraryExplorer at the virtual root when the workspace param is absent" | `address: { workspaceId: undefined, path: undefined }` | absent param resolves to the active workspace (default workspace if none, Q1) |

(Row 7 is two test cases, so 5 + 1 + 2 + 1 = 9 cases.)

### 3.2 STAY unchanged (test the kept code itself, or are not about the root): 8 groups

| File:line | Test | Why it stays |
|---|---|---|
| `src/components/library/LibraryCreateMenu.test.tsx:71` | "hides every action at the virtual root" | tests the kept menu component with `workspaceId: null` [I: component code unchanged] |
| `src/components/library/knowledge/KnowledgePanel.test.tsx:237` | "renders nothing ... when no workspace is open" | kept component, `workspaceId: null` |
| `src/components/library/search/LibrarySearchBar.test.tsx:376, 406` | disabled bar at null workspace; one search input | kept component; also keeps the disabled-bar code alive |
| `src/components/library/search/useFileSearch.test.ts:65`, `useVaultSearch.test.ts:147` | no request when `workspaceId` is null | kept hooks |
| `src/components/library/useLibraryCrossTabRefresh.test.tsx:86` | null workspace still refreshes the workspace list | kept hook; the list still backs names and Move/Copy destinations |
| `src/store/ui.panelShell.test.ts:102` | `openPanel('library', {})` keeps a width bucket | tests the panel STORE with an arbitrary context, not the root [I] |
| `src/lib/panelPopoutLifecycle.workspaceFollow.test.ts:64` | `context: {}` | generic panel lifecycle |
| `tests/e2e/chat-links.spec.ts:38`, `side-panel-deeplink.spec.ts`, `workspace-header-standalone.spec.ts:143-171` | links and the header toggle already name a workspace | not about the root; run them |

New in this spec to keep the code provably kept: **T-U-08** (section 10) renders the explorer with the test-only prop `allowWorkspaceRoot` and shows the old root list still works.

### 3.3 Not re-aimed, only re-run

`LibraryExplorer.address.test.tsx`, `LibraryPanel.test.tsx`, `.docked`, `.redock`, `.chatLinkPreview`, `.staleChatLink`, `.missingRefresh`, `.refreshFailure`, `.discardOpen`, `-library.deep-link.test.tsx`, and the other Sidebar test files (`exportImport`, `kb5`, `m5`, `agentRows`, `focus-trap`, `overlayEscape`, `retry`, `shortcuts.editor`, `omnipus`, `workspace-lookup-abort`). They name a workspace already or mock the store [I; read from the file list and the grep, not every body]. The test author runs them before and after and lists any that fail for a reason other than the root. Those are new R2 questions to the lead, never edited silently.

## 4. User stories

### US-1 (P0) The sidebar Library opens the active workspace

A person with a chat open in workspace A clicks **Library** in the sidebar. They expect the files of A, not a list of every workspace.
*Why P0:* the main entry point and the founder's exact complaint.
*Independent test:* render `Sidebar` with `activeWorkspaceId='ws-1'`, click, read the `openPanel` arguments.

1. **Given** the active workspace is `ws-1`, **When** the person clicks the sidebar Library button, **Then** the Library panel opens with context `{ workspaceId: 'ws-1' }` and shows the root folder of `ws-1`.
2. **Given** a Library panel with unsaved edits is open, **When** the person clicks the sidebar Library button, **Then** the existing leave gate asks first, and after Discard the panel is replaced by the Library of the active workspace.
3. **Given** the Library is docked on `ws-1`, **When** the person uses the Library toggle of the workspace header, **Then** it opens or closes the Library of that same workspace (unchanged behaviour).

### US-2 (P0) The standalone `/library` page with no workspace in the address

Bookmarks, a new tab from Expand or an old link `/#/library` may omit `workspace`. They used to land on the all-workspaces root.
*Why P0:* otherwise the disabled root stays reachable by address.
*Independent test:* route test with `mockSearch = {}`.

1. **Given** the active workspace is `ws-1`, **When** `/library` opens with no `workspace`, **Then** the explorer address is `ws-1`.
2. **Given** `/library?workspace=ws-1&path=a.md` and the active workspace is `ws-1`, **When** the page opens, **Then** the file opens and no workspace or chat is switched.
3. **Given** `/library?workspace=ws-2&path=a.md` opens in a fresh tab where no workspace is active yet, **When** the page opens, **Then** the active workspace becomes `ws-2` (same setter) and the file opens. No chat navigation happens (no chat is on this page).

### US-3 (P0) The explorer cannot leave the workspace

*Why P0:* it is the rule itself (ruling point 1).
*Independent test:* render the explorer on a workspace; look for any control or call that reaches another workspace.

1. **Given** the explorer shows `ws-1`, **When** the breadcrumb renders, **Then** no control goes above the workspace root: the first crumb is the workspace root, and clicking it only returns to the top folder of `ws-1`.
2. **Given** the explorer is mounted with no resolvable workspace, **When** it renders, **Then** it shows one plain "no workspace" state and never the list of workspaces.
3. **Given** the code was kept, **When** a developer passes `allowWorkspaceRoot` (test-only, default false, no production caller), **Then** the old root list still renders (proof the code was disabled, not deleted).
4. **Given** the explorer shows `ws-1`, **When** the person uses Move or Copy and picks another workspace as destination, **Then** the dialog works as today and the person stays in `ws-1` (unchanged; Q3).

### US-4 (P0) A link to another workspace's file switches workspace and chat

*Why P0:* ruling point 3 and the CA's first red test.
*Independent test:* click a link to a file of Y while a chat of X is open; read the store and the route.

1. **Given** the active workspace is `ws-X` with a chat open, **When** the person clicks a chat link to a file in `ws-Y`, **Then** the active workspace becomes `ws-Y`, the chat shown is a chat of `ws-Y` (the one the sidebar pick opens today), the Library shows `ws-Y` and the file is open.
2. **Given** the link target is in the active workspace, **When** clicked, **Then** nothing is switched; the file opens as today.
3. **Given** the Library panel has unsaved edits when a cross-workspace link is clicked, **When** the leave gate asks and the person cancels, **Then** nothing is switched.
4. **Given** the person Ctrl/Cmd/middle-clicks a link, **When** the browser opens a new tab on `/#/library?workspace=ws-Y&path=...`, **Then** the new tab follows US-2 (3) and the first tab is not switched.
5. **Given** a switch to `ws-Y` whose chat attach fails because the connection is lost, **When** the failure happens, **Then** the workspace is rolled back and the existing "Connection lost" toast shows, as the sidebar and search paths do (`useSelectSession.ts:147-156`). [I: applies only if the implementation attaches through that path; question C2] C2 settled 16 Dec: Sidebar pattern; scenario 5 becomes parity with the sidebar pick.

### US-5 (P0) An unsent message is not lost silently when a link switches chats (trap 1)

Context [V `src/store/chat/drafts.ts:1-12`]: the draft of each chat (text, files, staged library picks) is held per chat key for the page lifetime and never persisted. Switching away does not clear it, so the text is back when the person returns to that chat. What is new for the person: they cannot see it any more. And one existing rule drops staged library picks on a workspace change (`WorkspaceTabContainer.tsx:188-197`; it clears the OPEN draft's picks, so which chat's picks it clears at that moment is [I] and T-I-25 pins it).
*Why P0:* a person's typed text is the thing they care most about.
*Independent test:* type in chat X, click a Y link, check the store, check the notice, return to X.

1. **Given** chat X (workspace A) has typed text in its composer, **When** a cross-workspace link switches to workspace B, **Then** X's draft text and files remain stored under X's chat key, unchanged.
2. **Given** the switch happened with a non-empty draft in X, **When** the switch completes, **Then** one notice (toast, variant `default`) says: "Switched to <B name>. Your unsent message in <X title> is kept there." The notice appears only when X had text, files or staged picks.
3. **Given** the person goes back to chat X (sidebar or search), **When** X opens, **Then** the composer holds exactly the text typed before.
4. **Given** X had staged Attach-from-Library picks (refs scoped to workspace A), **When** the workspace changes, **Then** those picks are dropped, as the existing header rule does (`media://workspace/A/...` must not leak into B), and the notice adds that the attached library files were removed.
5. **Given** X's draft is empty, **When** the switch happens, **Then** no notice appears.

### US-6 (P1) Empty active workspace (ruling point 2)

`activeWorkspaceId` is `null` when no workspace has been opened in this page yet (store doc: "null = All workspaces") [V workspacesStore.ts:9-11]. CA starting point: the default workspace. Team C proposal (this spec): the same, using the order of `DefaultWorkspaceRedirect.tsx` (is_default, then the first workspace), and the Library does NOT change the active workspace by itself.
*Why P1:* a rare state, but without a rule the Library would show nothing.
*Independent test:* null active workspace, list with a default workspace.

1. **Given** `activeWorkspaceId` is `null` and the list has a default workspace `ws-D`, **When** the sidebar Library is clicked, **Then** the Library shows `ws-D`.
2. **Given** `activeWorkspaceId` is `null`, no default is flagged but workspaces exist, **When** opened, **Then** the first workspace of the list is shown.
3. **Given** there are no workspaces, **When** opened, **Then** one plain empty state "No workspace yet" shows; no list, no error.
4. **Given** the workspace list is still loading, **When** opened, **Then** a loading skeleton shows and no entries request goes out.
5. **Given** the workspace list fails to load, **When** opened, **Then** the existing error state with Retry shows (the `library-workspaces-error` behaviour) [I].

### US-7 (P1) A link to a workspace that does not exist (#2085)

Ruling 4 Dec 05:20Z: flag only; no auto-repair, no render-time check.
*Why P1:* a wrong message today; rides in this landing by PM plan.
*Independent test:* a link with `workspace=ws-ghost`.

1. **Given** the active workspace is `ws-1` and the list does not contain `ws-ghost`, **When** the person opens a link to `ws-ghost`, **Then** the active workspace and the chat stay as they were.
2. **Given** that, **Then** the Library stays on `ws-1` and shows one plain state naming the id from the link ("This link points to workspace ws-ghost, which does not exist."), with one button "Open the Library of <ws-1 name>".
3. **Given** that state, **When** the person clicks the button, **Then** the Library shows the root folder of `ws-1`.
4. **Given** the server answers 404 for a workspace on the file read (a known id that went stale), **Then** the same state shows (no second wording). [I]
5. **Given** a near-miss id (`ws-1x`), **Then** it is never repaired to a similar workspace.
6. **Given** the workspace list could not load at all, **When** a link is clicked, **Then** this is NOT shown as "does not exist"; the list error state shows instead. [I]

### US-8 (P2) One Library error rule (ruling 07:30Z and 07:40Z)

*Why P2:* consistency; rides in this landing if it fits (CA: otherwise the 7 Dec list; Team C says which).
*Independent test:* the table test of dataset D-3.

1. **Given** a Library call fails with 4xx and a body `error`, **Then** the person sees that server reason.
2. **Given** a 5xx with a body, **Then** the person sees the generic text, not the body.
3. **Given** a network error (no body), **Then** the generic text.
4. **Given** the knowledge-box local 4xx check exists (from the #2085 pack), **Then** it is removed so the rule is written only in `getLibraryErrorMessage`. [It is not on base f3b441f55: grep of `src/components/library` for `status >= 500` and of `knowledge/` for `userMessage` found nothing. This item applies only if the #2085 pack is in the base when work starts (C4).]

### US-9 (P1) The Attach-from-Library picker stays inside the active workspace (#2054, trap 2)

Base state [V `ComposerMediaLibrary.tsx:88-93`]: the picker lists `GET /workspaces/{activeWorkspaceId}/media`, so it is single-workspace already and disabled without one ("No active workspace"). After #2054 (ruling 5 Dec, shape item 4) it lists the Library through the existing Library list route. That version is not on base `f3b441f55` and not in the monorepo landing worktree either [V grep of both trees], so what follows is a requirement the #2054 owner and this epic's tests must hold, not a verified fact.
*Why P1:* a file of workspace X attached to a chat of workspace Y is the mix-up the founder ruled out.
*Independent test:* open the picker with files in two workspaces.

1. **Given** the active workspace is `ws-1`, **When** the picker opens, **Then** it lists only the Library of `ws-1`; no control moves up, no workspace list, no workspace selector.
2. **Given** the picker reuses `LibraryExplorer` (a pick mode), **Then** `allowWorkspaceRoot` is never true there.
3. **Given** the workspace changes while the picker is open (a link switch), **Then** the picker closes or relists for the new workspace; it never shows old-workspace files under the new workspace's chat.
4. **Given** a pick is made, **Then** the send carries `media://workspace/<active>/<id>` of the active workspace only (the server check of #2054 Q3 A stays as second line).
5. If the picker ever has to cross workspaces, that is a new ruling, not an implementation choice.

### US-10 (P2) The design document and user page say it

*Why P2:* ruling point 6 and CA rule 5; no behaviour.
*Independent test:* grep of the two files.

1. **Given** the work is done, **Then** `docs/internal/specs/library-spec.md` D-3 (line 54) carries a dated line citing the founder's 4 Dec 02:14Z message and the 4 Dec ruling.
2. **Given** the work is done, **Then** `docs/library.md` no longer says the panel "opens with every workspace listed as a top-level folder" (lines 7, 27, 28) and describes the one-workspace rule and the switch on a cross-workspace link.

## 5. Edge cases

| Edge | Expected | Traces |
|---|---|---|
| `workspace` param empty string | the route schema rejects it (`z.string().min(1)`), treated as absent | US-2.1 |
| active workspace archived | Library shows it (same known-set as the sidebar pick) [I], C3 | US-6 |
| link `workspace` equals active but the open chat is a group chat | no switch | US-4.2 |
| two link clicks in a row while a leave decision is pending | the second is dropped (existing `isLeaveDecisionPending`) | US-4.3 |
| cross-workspace link while chat X streams a reply | switching does not stop the run (same as a sidebar pick) [I] | US-4.1 |
| path with unicode or `..` | unchanged server confinement; no client change | non-behaviors |

## 6. Behavioral contract

- When the sidebar Library is clicked, the system opens the Library of the active workspace.
- When no workspace is active, the system opens the default workspace's Library (the first workspace if none is flagged, an empty state if there are none).
- When the Library is open, the system offers no control that shows another workspace or all workspaces.
- When a link names another existing workspace, the system switches the active workspace and the chat to that workspace, then opens the file.
- When it does and the open chat had an unsent message, the system keeps the message under its chat and says so once.
- When a link names a workspace that does not exist, the system switches nothing and says which id it could not find.
- When a Library call fails, the system shows the server's reason only for a 4xx answer.
- When the Attach-from-Library picker is open, it lists only the active workspace.

## 7. Explicit non-behaviors

| The system must not | Because |
|---|---|
| delete the all-workspaces root code or its components | founder 4 Dec: "disable, not delete" |
| refuse a cross-workspace link | breaks mail, backlinks and chat links (ruling point 3) |
| add a second switching mechanism | CA ruling and brief: reuse the sidebar path |
| close the chat, or leave chat X beside Library Y | rejected options (b) and (c), 02:20Z addendum |
| auto-repair a near-miss workspace id | would switch the person into a workspace they did not choose (05:20Z) |
| check a link's workspace at render time | not needed, kept out (05:20Z) |
| delete, clear or move the unsent draft of chat X | trap 1; the draft is the person's text |
| make the Library change the active workspace on its own when none is active | avoids a chat/Library switch nobody asked for (US-6) |
| change any server file, route, OpenAPI file or generated type | no contract; if a server check seems needed, stop and ask the CA |
| change Move/Copy across workspaces | file operation, not navigation (Q3) |
| add Library search or touch search behaviour | no issue yet; search sees one workspace only as a consequence |
| add a new route or link shape | CA reuse note |
| change the workspace-delete cascade, or the 5xx text outside `getLibraryErrorMessage` | #2085 pack |
| edit a test file (developer) or a product file (test author) | R2, section 13 |

## 8. Integration boundaries

| System | In / out | Failure behaviour | Dev approach |
|---|---|---|---|
| Workspaces store | read `activeWorkspaceId`; write via `setActiveWorkspaceId` | none (in memory) | real store |
| Workspace list (`fetchLibraryWorkspaces`, `activeWorkspacesQueryOptions`) | read | error -> existing error state; never "does not exist" | mocked at the api module in unit tests; real gateway in e2e on Fly |
| Router (`navigate` to `/workspaces/$id/chat`) | write | attach failure -> rollback and toast (US-4.5) | real router in route tests |
| Chat draft store | read only (to decide the notice); never written by this epic | none | real store |
| Panel shell (`openPanel`, leave gate, SP-29 follow) | write | pending leave decision -> drop | real stores |
| Library REST (`/library/{ws}/...`) | unchanged | 4xx text, 5xx generic (US-8) | mocked in unit tests |

## 9. BDD scenarios

Format per `bdd-template.md`: one action per When, category in brackets. 36 scenarios, BS-1 to BS-36.

### Feature: sidebar entry

**BS-1 Sidebar opens the active workspace** [Happy]
Given the active workspace is `ws-1`. When the person clicks the sidebar Library button. Then `openPanel` is called with `('library', {workspaceId:'ws-1'})`. And no workspace list renders.
Traces to: US-1 AS-1

**BS-2 Dirty Library asks before the sidebar replaces it** [Alternate]
Given a Library with unsaved edits. When the sidebar Library is clicked. Then the discard dialog opens. And on Discard the panel context is `{workspaceId:'ws-1'}`. And on Cancel nothing changes.
Traces to: US-1 AS-2

**BS-3 Header toggle unchanged** [Alternate]
Given a chat of `ws-1`. When the header Library toggle is used. Then `openPanel('library',{workspaceId:'ws-1'})` is called.
Traces to: US-1 AS-3

### Feature: standalone route

**BS-4 Absent workspace param means the active workspace** [Happy]
Given active `ws-1`. When `/library` has no `workspace`. Then the explorer address workspace is `ws-1`.
Traces to: US-2 AS-1

**BS-5 Param equals active: no switch** [Alternate]
Given active `ws-1`. When `/library?workspace=ws-1&path=a.md` opens. Then the file opens. And `setActiveWorkspaceId` is not called. And there is no navigation to a chat route.
Traces to: US-2 AS-2

**BS-6 New tab with no active workspace adopts the link's workspace** [Alternate]
Given `activeWorkspaceId` is null. When `/library?workspace=ws-2&path=a.md` opens. Then the active workspace becomes `ws-2`. And no chat navigation happens.
Traces to: US-2 AS-3

**BS-7 Absent param, nothing active, a default exists** [Edge]
Given null active workspace and default `ws-D`. When `/library` opens with no param. Then the address workspace is `ws-D`. And the store stays null.
Traces to: US-2 AS-1, US-6 AS-1

### Feature: no way out

**BS-8 No up-control above the workspace root** [Happy]
Given the explorer on `ws-1`. When the breadcrumb renders. Then no all-workspaces control exists. And the first crumb returns to the root folder of `ws-1`.
Traces to: US-3 AS-1

**BS-9 No workspace list for a resolvable explorer** [Alternate]
Given `fetchLibraryWorkspaces` returns two workspaces. When the explorer opens with no address. Then no `library-workspace-node-*` renders. And the listing of the active or default workspace renders.
Traces to: US-3 AS-2

**BS-10 Unresolvable workspace shows one plain state** [Error]
Given no workspaces exist. When the explorer opens. Then "No workspace yet" shows. And no entries request is made.
Traces to: US-3 AS-2, US-6 AS-3

**BS-11 Disabled root code is still there** [Edge]
Given `allowWorkspaceRoot` true (test only). When the explorer opens with no address. Then the workspace list renders. And clicking a node drills in.
Traces to: US-3 AS-3

**BS-12 Move/Copy across workspaces unchanged** [Alternate]
Given the transfer dialog is open on `ws-1`. When destination `ws-2` is chosen and submitted. Then the transfer call goes out. And the explorer stays on `ws-1`.
Traces to: US-3 AS-4

### Feature: cross-workspace link

**BS-13 Link to another workspace switches workspace, chat and Library** [Happy] (the CA's first red test)
Given active `ws-X`, a chat of X open and a file in `ws-Y`. When the link is clicked. Then the active workspace is `ws-Y`. And the chat route is `/workspaces/ws-Y/chat` showing a chat of `ws-Y`. And the Library panel context is `{workspaceId:'ws-Y', path}` with the file open.
Traces to: US-4 AS-1

**BS-14 The panel keeps the file path through the SP-29 follow** [Edge]
Given the switch of BS-13. When the route change runs the panel follow. Then the Library context still has `path` (not wiped to the workspace root).
Traces to: US-4 AS-1 (risk R-1)

**BS-15 Same-workspace link does not switch** [Alternate]
Given active `ws-X` and a link into `ws-X`. When it is clicked. Then no setter call and no navigation happen. And the file opens.
Traces to: US-4 AS-2

**BS-16 Cancelled leave gate switches nothing** [Error]
Given a Library with unsaved edits. When a cross-workspace link is clicked and the person cancels. Then the active workspace, the chat and the panel are unchanged.
Traces to: US-4 AS-3

**BS-17 Modified click opens a new tab; the first tab is untouched** [Alternate]
Given a Ctrl-click on a link. When the link is followed. Then the href is `/#/library?workspace=ws-Y&path=...`. And the first tab's store is unchanged.
Traces to: US-4 AS-4

**BS-18 Attach failure rolls the workspace back** [Error]
Given the socket is down. When the switch's attach fails. Then the previous workspace is restored. And the "Connection lost" toast shows.
Traces to: US-4 AS-5

### Feature: unsent draft

**BS-19 Draft text and files stay under their chat** [Happy] (trap 1)
Given chat X has text "draft" and one file. When the link switches to `ws-Y`. Then `getDraft(X)` text is "draft" and still has the file.
Traces to: US-5 AS-1

**BS-20 One notice names where the draft is kept** [Happy]
Given the same state. When the switch completes. Then exactly one toast "Switched to <Y>. Your unsent message in <X title> is kept there." shows.
Traces to: US-5 AS-2

**BS-21 Back in X the text is there** [Happy]
Given BS-19 happened. When the person selects chat X again. Then the composer text equals "draft".
Traces to: US-5 AS-3

**BS-22 Staged library picks are dropped and the notice says so** [Alternate]
Given chat X has one staged pick `media://workspace/ws-X/m1`. When the switch happens. Then X's picks are cleared (existing rule). And the toast adds that attached library files were removed. And Y's draft gets no pick.
Traces to: US-5 AS-4

**BS-23 Empty draft gives no notice** [Edge]
Given chat X has empty text, no files and no picks. When the switch happens. Then no toast shows.
Traces to: US-5 AS-5

### Feature: empty active workspace

**BS-24 Default workspace is used** [Happy]
Given null active and default `ws-D`. When the Library opens. Then the listing is for `ws-D`.
Traces to: US-6 AS-1

**BS-25 First workspace when none is flagged default** [Alternate]
Given null active, no default flag, workspaces `ws-1`, `ws-2`. When the Library opens. Then the listing is for `ws-1`.
Traces to: US-6 AS-2

**BS-26 Workspace list loading** [Edge]
Given the list request is pending. When the Library opens. Then a skeleton shows. And no entries request is made.
Traces to: US-6 AS-4

**BS-27 Workspace list fails** [Error]
Given the list request fails. When the Library opens. Then the error state with Retry shows. And a link click is not reported as "does not exist".
Traces to: US-6 AS-5, US-7 AS-6

### Feature: unknown workspace (#2085)

**BS-28 Unknown workspace link: no switch, plain state with the id** [Error]
Given active `ws-1` and a list without `ws-ghost`. When a link to `ws-ghost` opens. Then the active workspace and the chat are unchanged. And the state names `ws-ghost`. And a button "Open the Library of <name>" exists.
Traces to: US-7 AS-1, AS-2

**BS-29 The way-back button opens the active workspace** [Happy]
Given the state of BS-28. When the button is clicked. Then the Library shows the root folder of `ws-1`.
Traces to: US-7 AS-3

**BS-30 A near-miss id is never repaired** [Edge]
Given a link to `ws-1x` and an existing `ws-1`. When the link opens. Then `ws-1` is not opened because of it and not switched to.
Traces to: US-7 AS-5

### Feature: error text

**BS-31 Library error rule table** [Happy, Scenario Outline]
Examples: 4xx with body gives the server reason; 404 workspace-not-found body gives the server reason; 5xx with body gives the generic text; 500 without body gives the generic text; network error gives the generic text.
Traces to: US-8 AS-1, AS-2, AS-3

### Feature: attach picker

**BS-32 Picker lists only the active workspace** [Happy]
Given active `ws-1`. When the picker opens. Then the list request is for `ws-1` only. And the dialog has no workspace control.
Traces to: US-9 AS-1

**BS-33 Picker never enables the root** [Edge]
Given the picker reuses the explorer. When it mounts. Then `allowWorkspaceRoot` is not true.
Traces to: US-9 AS-2

**BS-34 Workspace changes under an open picker** [Edge]
Given the picker is open for `ws-X`. When a link switches to `ws-Y`. Then the picker closes or shows `ws-Y` files. And `ws-X` entries are not offered.
Traces to: US-9 AS-3

**BS-35 A pick carries the active workspace's ref** [Happy]
Given active `ws-1`. When a file is picked and sent. Then the media ref is `media://workspace/ws-1/<id>`.
Traces to: US-9 AS-4

### Feature: docs

**BS-36 Docs and design line** [Happy]
Given the merged branch. When the two files are read. Then `library-spec.md` D-3 has a dated line with "4 Dec 2026" and "02:14Z". And `docs/library.md` contains no "every workspace listed as a top-level folder".
Traces to: US-10 AS-1, AS-2

## 10. TDD plan (failing tests first)

Order: unit, then integration (React Testing Library with real stores), then e2e. The test author writes everything in this section before the developer starts product code and saves the failing receipts (the first line of each log is `git rev-parse HEAD`). Test names are the names that should appear in the files.

### 10.1 Unit (9)

| ID | Test name | File | Traces |
|---|---|---|---|
| T-U-01 | `resolveLibraryWorkspace: returns the active workspace when it is in the list` | new `src/components/library/resolveLibraryWorkspace.test.ts` | BS-1, BS-4 |
| T-U-02 | `resolveLibraryWorkspace: null active gives the default workspace` | same | BS-7, BS-24 |
| T-U-03 | `resolveLibraryWorkspace: null active and no default gives the first workspace` | same | BS-25 |
| T-U-04 | `resolveLibraryWorkspace: no workspaces gives none` | same | BS-10 |
| T-U-05 | `resolveLibraryWorkspace: an active id not in the list is reported unknown with the id, no fallback` | same | BS-28 |
| T-U-06 | `resolveLibraryWorkspace: a near-miss id is never matched` | same | BS-30 |
| T-U-07 | `getLibraryErrorMessage table: status and body give text` (dataset D-3) | `src/components/library/libraryErrorMessage.test.ts` (new if absent) | BS-31 |
| T-U-08 | `LibraryExplorer: with allowWorkspaceRoot the root list still renders (code kept)` | new `LibraryExplorer.root-kept.test.tsx` | BS-11 |
| T-U-09 | `docs: library-spec D-3 has the dated 4 Dec line and library.md has no all-workspaces sentence` | new `src/components/library/docsRule.test.ts` (reads the two md files) | BS-36 |

### 10.2 Integration (37)

| ID | Test name | File | Traces |
|---|---|---|---|
| T-I-01 | `Sidebar Library button opens the active workspace's Library` | edit `Sidebar.test.tsx:296` (re-aim 6) | BS-1 |
| T-I-02 | `Sidebar Library: dirty Library asks, Discard opens the active workspace, Cancel keeps it` | edit `Sidebar.panelGuard.matrix.test.tsx:185,204` (re-aim 7) | BS-2 |
| T-I-03 | `Header Library toggle opens the same workspace` | the workspace tab bar test (new case) | BS-3 |
| T-I-04 | `/library without workspace resolves to the active workspace` | edit `-library.test.tsx:138` (re-aim 8) | BS-4 |
| T-I-05 | `/library with workspace equal to active does not switch` | `-library.test.tsx` new case | BS-5 |
| T-I-06 | `/library with workspace and no active workspace adopts it, no chat navigation` | `-library.test.tsx` new case | BS-6 |
| T-I-07 | `/library with no param and null active uses the default and leaves the store null` | `-library.test.tsx` new case | BS-7 |
| T-I-08 | `LibraryExplorer: no all-workspaces control above the workspace root` | `LibraryExplorer.test.tsx` new case | BS-8 |
| T-I-09 | `LibraryExplorer: no workspace nodes when opened with no address` | edit `LibraryExplorer.test.tsx:262` (re-aim 1) | BS-9 |
| T-I-10 | `LibraryExplorer: search bar enabled in the resolved workspace` | edit `:284` (re-aim 2) | BS-9 |
| T-I-11 | `LibraryExplorer: no node to click, listing of the active workspace` | edit `:303` (re-aim 3) | BS-9 |
| T-I-12 | `LibraryExplorer: no New Folder when no workspace resolves` | edit `:829` (re-aim 4) | BS-10 |
| T-I-13 | `LibraryExplorer: knowledge info not asked when no workspace resolves` | edit `:1522` (re-aim 5) | BS-10 |
| T-I-14 | `LibraryExplorer: No workspace yet state and no entries request` | `LibraryExplorer.test.tsx` new case | BS-10 |
| T-I-15 | `LibraryExplorer: Move/Copy to another workspace works and stays in the source workspace` | `LibraryExplorer.test.tsx` new case (pins unchanged behaviour) | BS-12 |
| T-I-16 | `openLibraryAt: link to workspace Y while X is active ends with Y active, Y chat route, Y Library with path` | new `openLibraryAt.switch.test.tsx` | BS-13 |
| T-I-17 | `openLibraryAt: the panel keeps the file path after the SP-29 follow` | same | BS-14 |
| T-I-18 | `openLibraryAt: same-workspace link does not switch or navigate` | same | BS-15 |
| T-I-19 | `openLibraryAt: cancelled discard switches nothing` | same | BS-16 |
| T-I-20 | `ChatLibraryLink: modified click leaves the store untouched and the href is the page address` | `ChatLibraryLink.test.tsx` new case | BS-17 |
| T-I-21 | `openLibraryAt: failed attach rolls the workspace back and shows the toast` | `openLibraryAt.switch.test.tsx` | BS-18 |
| T-I-22 | `link switch keeps the draft text and files of the chat left behind` | new `openLibraryAt.draft.test.tsx` | BS-19 |
| T-I-23 | `link switch with a non-empty draft shows one notice naming the workspace and the chat` | same | BS-20 |
| T-I-24 | `returning to the left chat restores the typed text` | same | BS-21 |
| T-I-25 | `link switch drops the old chat's staged library picks and says so; the new chat gets none` | same | BS-22 |
| T-I-26 | `link switch with an empty draft shows no notice` | same | BS-23 |
| T-I-27 | `Library resolves the default workspace when none is active` | `LibraryPanel.test.tsx` new case | BS-24 |
| T-I-28 | `Library resolves the first workspace when none is flagged default` | same | BS-25 |
| T-I-29 | `Library shows a skeleton and requests nothing while the workspace list loads` | same | BS-26 |
| T-I-30 | `Library list failure shows Retry and a link click is not "does not exist"` | same | BS-27 |
| T-I-31 | `unknown workspace link: no switch, message names the id, way-back button` | new `LibraryPanel.unknownWorkspace.test.tsx` | BS-28 |
| T-I-32 | `way-back button opens the active workspace root` | same | BS-29 |
| T-I-33 | `near-miss id is not repaired` | same | BS-30 |
| T-I-34 | `attach picker (base): lists only the active workspace, no workspace control` | `ComposerMediaLibrary.test.tsx` new case | BS-32 |
| T-I-35 | `attach picker: never mounts the explorer with allowWorkspaceRoot` | same (skipped with a named reason until #2054 is in the base; never deleted) | BS-33 |
| T-I-36 | `attach picker closes or relists when the active workspace changes` | same | BS-34 |
| T-I-37 | `attach picker: a pick carries media://workspace/<active>/<id>` | same | BS-35 |

### 10.3 E2E (4; one targeted file, run through `heavy`, on the Fly UAT gateway per the 5 Dec rule)

| ID | Test name | File | Traces |
|---|---|---|---|
| T-E-01 | `library-active-workspace: a link to a file of workspace Y from a chat of X ends in Y with a Y chat and the file open` | new `tests/e2e/library-active-workspace.spec.ts` | BS-13 |
| T-E-02 | `library-active-workspace: sidebar Library shows no workspace list and no way above the root` | same | BS-1, BS-8 |
| T-E-03 | `library-active-workspace: typed text survives the link switch and comes back` | same | BS-19, BS-21 |
| T-E-04 | `library-active-workspace: an unknown workspace link shows the plain state` | same | BS-28 |

Totals: 9 unit, 37 integration, 4 e2e = 50 tests. Of these, the 9 re-aimed existing test cases of section 3.1 are T-I-01 (1 case), T-I-02 (2 cases), T-I-04 (1 case) and T-I-09 to T-I-13 (5 cases); the rest are new.

### 10.4 Test datasets

**D-1 Workspace resolution** (T-U-01 to 06, T-I-27 to 33)

| Row | active | list | expected | Traces |
|---|---|---|---|---|
| 1 | `ws-1` | ws-1, ws-2 | ws-1 | BS-1 |
| 2 | null | ws-1, ws-D (default) | ws-D | BS-24 |
| 3 | null | ws-1, ws-2 (no default) | ws-1 (first) | BS-25 |
| 4 | null | empty | none (empty state) | BS-10 |
| 5 | `ws-ghost` | ws-1 | unknown(ws-ghost), stay on ws-1 | BS-28 |
| 6 | `ws-1x` | ws-1 | unknown(ws-1x) | BS-30 |
| 7 | `""` | ws-1 | treated as absent | edge |
| 8 | `WS-1` (case) | ws-1 | unknown (ids are exact) [I] | BS-30 |
| 9 | unicode id `ws-é` | ws-é | ws-é | edge |
| 10 | any | list request errored | list error state, not unknown | BS-27 |

**D-2 Draft before the switch** (T-I-22 to 26)

| Row | text | files | picks | notice | Traces |
|---|---|---|---|---|---|
| 1 | "" | 0 | 0 | none | BS-23 |
| 2 | "draft" | 0 | 0 | draft kept | BS-20 |
| 3 | "" | 1 | 0 | draft kept | BS-19 |
| 4 | "" | 0 | 1 | picks removed | BS-22 |
| 5 | 10,000 characters | 3 | 2 | both parts | BS-19 |
| 6 | whitespace only | 0 | 0 | none (treated as empty) [I] | BS-23 |
| 7 | emoji and right-to-left text | 0 | 0 | draft kept; chat title shown as plain text | BS-20 |

**D-3 Library error rule** (T-U-07)

| Row | status | body | expected | Traces |
|---|---|---|---|---|
| 1 | 400 | `{"error":"bad path"}` | "bad path" | BS-31 |
| 2 | 404 | `{"error":"workspace not found"}` | server reason | BS-31 |
| 3 | 404 | `{"error":"destination directory \"x\" does not exist - create it first with POST /library/{workspace_id}/mkdir"}` | reworded text (existing `rewordServerGuidance`) | BS-31 |
| 4 | 500 | `{"error":"internal path /srv/x"}` | generic | BS-31 |
| 5 | 503 | none | generic | BS-31 |
| 6 | network error | none | generic | BS-31 |
| 7 | 400 | not JSON | generic | BS-31 |
| 8 | 499 | `{"error":""}` | generic | BS-31 |

**D-4 Link shapes** (T-I-16 to 21, T-I-04 to 07)

| Row | link | active | expected | Traces |
|---|---|---|---|---|
| 1 | ws-Y file | ws-X | switch | BS-13 |
| 2 | ws-X file | ws-X | no switch | BS-15 |
| 3 | ws-Y, path with `..` | ws-X | the server refuses as today; no client change | edge |
| 4 | ws-ghost | ws-X | no switch | BS-28 |
| 5 | ws-Y, path with unicode and space | ws-X | switch, path intact | edge |
| 6 | ws-Y, empty path | ws-X | not a chat link (existing parser) | regression |
| 7 | ws-Y while the Library has unsaved edits | ws-X | the gate asks first | BS-16 |

## 11. Regression

Existing behaviours that must stay (the test author runs them before and after): the header toggle opens the right workspace; chat links in the same workspace open as before (`chat-links.spec.ts:38`); mail "Open in Library" keeps its workspace; the Library unsaved-edit leave gate on every entry; Expand and pop-out carry workspace and path (`side-panel-*.spec.ts`); Move/Copy across workspaces; search bar, create menu and knowledge panel inside a workspace; the other Sidebar test files pass unchanged.
New regression tests: T-I-03, T-I-15, T-I-18, T-I-20. Regression dataset: D-4 rows 2 and 6; D-1 row 1.

## 12. Functional requirements, success criteria, traceability

| ID | Requirement |
|---|---|
| FR-001 | The sidebar Library button MUST open the Library of the active workspace. |
| FR-002 | The `/library` route with no `workspace` MUST show the active workspace. |
| FR-003 | With no active workspace the Library MUST show the default workspace, else the first, else a plain empty state, and MUST NOT change the active workspace. |
| FR-004 | The explorer MUST NOT render any control or list that shows other workspaces or all workspaces, and MUST NOT allow moving above the workspace root. |
| FR-005 | The all-workspaces root code MUST remain, reachable only through the test-only `allowWorkspaceRoot` prop (default false, no production caller). |
| FR-006 | A link to a different existing workspace MUST switch the active workspace and the chat through the sidebar path, then open the file with its path intact. |
| FR-007 | A link to the active workspace MUST NOT switch anything. |
| FR-008 | A cancelled leave gate MUST switch nothing. |
| FR-009 | A switch MUST NOT delete or change the draft text or files of the chat left behind. |
| FR-010 | When the left chat had a non-empty draft, the system MUST show one notice that names the new workspace and where the draft is kept. |
| FR-011 | Staged library picks of the left chat MUST be dropped on a workspace change (existing rule) and the notice MUST say so. |
| FR-012 | A link to a workspace that does not exist MUST NOT switch anything, MUST name the id, and MUST offer the way back to the active workspace Library. |
| FR-013 | A near-miss workspace id MUST NOT be repaired. |
| FR-014 | `getLibraryErrorMessage` MUST show the server reason only for 4xx and the generic text for 5xx and network errors; no second copy of this check may exist. |
| FR-015 | The Attach-from-Library picker MUST list only the active workspace and MUST NOT offer a way to another workspace. |
| FR-016 | `docs/internal/specs/library-spec.md` MUST carry a dated line citing the founder's 4 Dec 02:14Z message; `docs/library.md` MUST describe the one-workspace rule. |
| FR-017 | No server, contract or generated file MAY change. |
| FR-018 | Every test changed under the R2 allowance MUST carry the citation line of section 3. |
| FR-019 | A failed attach during the switch SHOULD roll the workspace back and show the existing toast. |

| ID | Success criterion |
|---|---|
| SC-001 | T-E-01 passes on the Fly UAT gateway: after the click, the active workspace id, the chat route and the open file all name workspace Y. |
| SC-002 | Zero `library-workspace-node-*` elements exist in any rendered Library entry point (sidebar, header, route, link) in the test run. |
| SC-003 | After a switch with text typed in X, `getDraft(X).text` is byte-identical to before (T-I-22). |
| SC-004 | `git diff --stat origin-base...HEAD` lists no file under `pkg/`, `contracts/` or `src/lib/api/generated/`. |
| SC-005 | All Sidebar test files and all `LibraryPanel*.test.tsx` pass on the final head. |
| SC-006 | Front-end work finishes inside the window of section 13; if over, the reason is stated the same day. |

### Traceability matrix

| Requirement | Story | BDD | Tests |
|---|---|---|---|
| FR-001 | US-1 | BS-1, BS-2, BS-3 | T-I-01, T-I-02, T-I-03, T-E-02 |
| FR-002 | US-2 | BS-4, BS-5, BS-7 | T-I-04, T-I-05, T-I-07 |
| FR-003 | US-6, US-2 | BS-7, BS-10, BS-24, BS-25, BS-26, BS-27 | T-U-01 to 04, T-I-07, T-I-14, T-I-27 to 30 |
| FR-004 | US-3 | BS-8, BS-9, BS-10, BS-12 | T-I-08 to 15, T-E-02 |
| FR-005 | US-3 | BS-11 | T-U-08 |
| FR-006 | US-4, US-2 | BS-6, BS-13, BS-14, BS-17 | T-I-06, T-I-16, T-I-17, T-I-20, T-E-01 |
| FR-007 | US-4, US-2 | BS-5, BS-15 | T-I-05, T-I-18 |
| FR-008 | US-4 | BS-16 | T-I-19 |
| FR-009 | US-5 | BS-19, BS-21, BS-23 | T-I-22, T-I-24, T-I-26, T-E-03 |
| FR-010 | US-5 | BS-20, BS-23 | T-I-23, T-I-26 |
| FR-011 | US-5 | BS-22 | T-I-25 |
| FR-012 | US-7 | BS-27, BS-28, BS-29 | T-U-05, T-I-30, T-I-31, T-I-32, T-E-04 |
| FR-013 | US-7 | BS-30 | T-U-06, T-I-33 |
| FR-014 | US-8 | BS-31 | T-U-07 |
| FR-015 | US-9 | BS-32, BS-33, BS-34, BS-35 | T-I-34 to 37 |
| FR-016 | US-10 | BS-36 | T-U-09 |
| FR-017 | all | none by design (a diff property) | SC-004, run by the checker lane |
| FR-018 | US-3 | BS-9 | T-I-01, T-I-02, T-I-04, T-I-09 to 13 (the checker greps the citation line) |
| FR-019 | US-4 | BS-18 | T-I-21 |

Every BDD scenario BS-1 to BS-36 appears above.

## 13. Parallel map (standing rule 2) and landing date

Models are proposals for the lead under rule 28c: the checker never runs on the author's model; the test author is not the developer; the checker is a third lane. Replace them with the lead's ladder state.

| Lane | Owner (model) | Files it writes (exclusive) | Starts after |
|---|---|---|---|
| T test author | normal ladder tier 1, for example GLM (`claudez`); not the developer's model | every test file: edits to `LibraryExplorer.test.tsx`, `Sidebar.test.tsx`, `Sidebar.panelGuard.matrix.test.tsx`, `-library.test.tsx`; new `resolveLibraryWorkspace.test.ts`, `libraryErrorMessage.test.ts` (if absent), `LibraryExplorer.root-kept.test.tsx`, `openLibraryAt.switch.test.tsx`, `openLibraryAt.draft.test.tsx`, `LibraryPanel.unknownWorkspace.test.tsx`, `docsRule.test.ts`, `tests/e2e/library-active-workspace.spec.ts`; new cases in `LibraryPanel.test.tsx`, `ChatLibraryLink.test.tsx`, `ComposerMediaLibrary.test.tsx`, the workspace tab bar test | CA spec check (checkpoint 1) and the founder answers (the recommendations apply if none arrive) |
| F frontend developer | 1 Opus 5.5 (single-sided work gets one Opus, rule 28c; standing rule 3 asks for a BE+FE pair on lanes with screens: ask the PM to confirm the exception, since no backend work exists) | product files: `src/components/library/LibraryExplorer.tsx`, `LibraryPanel.tsx`, `openLibraryAt.ts`, `libraryErrorMessage.ts`, new `resolveLibraryWorkspace.ts`; `src/routes/_app/library.tsx`; `src/components/layout/Sidebar.tsx` (one block near line 720); `docs/library.md`; `docs/internal/specs/library-spec.md` | the failing tests are red and their logs saved |
| K checker | a third model (for example ChatGPT gpt-6.1-sol, max effort), never the author of tests or code | writes nothing in the repo; writes the check report with lane, both models and the commit checked at the top (R3) | developer reports done |
| H hands-on | Sonnet subagent with a private browser against the Fly UAT gateway; the epic needs no model reply, so the cost is the machine only | none | green CI |
| A audit | `test-integrity-audit` on the final head before the landing request (R5); a security review is not triggered (no auth, no server) [I; the lead may add one on Sonnet if the CA says the switch touches mark-and-ask isolation] | none | developer done |

No two writers in one file: T owns every `*.test.*` and `tests/e2e` file; F owns every other file. `ComposerMediaLibrary.tsx` (product) belongs to the #2054 lane and is not edited here; a needed picker change goes to that owner as a named request. Contract file owner: none (no contract).

Sequencing and date (sizing note, 20 productive hours a day): T red tests Fri 11 Dec 08:00Z to 12:00Z; F code 12:00Z to about 22:00Z (10 to 14 hours); K, A, CI and H until Sat 12 Dec 08:00Z to 14:00Z; **one landing request: Sat 12 Dec, about 14:00Z**. Conditions: Landing A (#2054) is in the base (the same explorer files change; otherwise conflicts); the answers to Q1 to Q3 (recommendations apply if none arrive by 11:00Z, flagged in the request). Size reason (CA: "half a day to a day; a larger number needs a reason"): the later addenda add parts to the first scope: the unknown-workspace state, the error helper, the chat switch, the draft notice and 9 re-aimed test cases [I; sizing note section A.5].

Near overlap [I, not diffed]: the switch touches nothing in `useSelectSession.ts` or `sessions.$sessionId.tsx` if it follows the Sidebar pattern (setter plus navigate); if the owner reuses `useSelectSession`, the merge order with #1604 and Landing B matters. `frames.ts` is not touched.

## 14. "No contract change" (FR-017)

Files this spec touches: only `src/**`, `tests/e2e/**` and `docs/**`. The server's `/library/{workspace}` and `/workspaces` routes are used as they are. The server's workspace check on a file read is the #2054 second line and stays [I]. If the developer finds a case that needs a server change, they stop and ask the CA.

## 15. Risks and ambiguity self-audit

| Item | Risk or ambiguity | Resolution |
|---|---|---|
| R-1 | The SP-29 panel follow (`WorkspaceTabContainer.tsx:114-181`) could wipe `path` if the Library panel is opened AFTER the route changes workspace | open the panel first, then set the workspace and navigate: the follow only moves a panel that was opened in the previous workspace (`workspaceSwitch.ts:20`), so a panel opened for Y stays [I]; T-I-17 and T-E-01 pin the outcome |
| R-2 | `clearLibraryAttachments()` (`WorkspaceTabContainer.tsx:196`) clears the OPEN draft's picks; which chat is open when it runs is not traced | T-I-25 pins: X's picks cleared (existing rule), no leak to Y, text and files never touched |
| R-3 | The "header's path" is not one function | the Sidebar pattern is named in 2.1; question C2 |
| R-4 | `allowWorkspaceRoot` could be read as a new mechanism | one boolean prop, default false, no production caller; question C1 |
| R-5 | Archived workspaces as "known" | question C3 |
| R-6 | `activeWorkspaceId` null and the chat | do not change it (non-behavior) |

Assumptions accepted: toast variant `default`; the chat title in the toast comes from the existing session title, "Untitled chat" when missing [I].

## 16. Questions for the founder

For the lead's `founder-questions` page. (The earlier question "may the root tests be changed" is removed: the CA settled it, section 3.)

**Q1. Nothing is active yet: which workspace does the Library open?**
Context: right after the app opens, before any workspace is chosen, the app holds "no workspace". With the all-workspaces list gone, the Library needs one answer. The CA's starting point is the default workspace, the rule the Tasks page uses.
- A. Show the default workspace (the first one if none is marked default; a plain "No workspace yet" if there are none). It does not change which chat you are in. **Recommended.**
- B. Show a "pick a workspace" screen with buttons. Clear, but it is the all-workspaces list again in another shape.
- C. Show the default workspace and also make it the active one. Library and chat then match, but opening the Library changes your chat.

**Q2. You typed a message, then clicked a link into another workspace. What should you see?**
Context: the link switches workspace and chat. Your unsent text is kept inside the old chat and is back when you return, but you cannot see it any more. Files you attached from the Library are dropped (they belong to the old workspace).
- A. Switch, keep the text, show one short notice: "Switched to <workspace>. Your unsent message in <chat> is kept there." **Recommended;** no extra click.
- B. Ask first with a dialog ("Leave this chat? Your message is kept") when text exists. Safest; one more click for a normal action.
- C. Switch silently. Simplest; a person who forgets may think the text vanished.

**Q3. Move/Copy to another workspace from the Library: keep or remove?**
Context: the Library's Move and Copy dialog lets you send a file to another workspace (decision D-9). That is not browsing, so the 4 Dec ruling does not name it. The founder's words were "the library currently also allows to navigate through workspaces".
- A. Keep it as it is: you stay in the current workspace; the file lands elsewhere. **Recommended;** removing it takes away a working feature.
- B. Limit the dialog to the current workspace. Matches "workspace bound" literally; moving a file between workspaces then needs download and upload.

### Questions for the CA or the owner (not for the founder)

- C1. Is a boolean prop `allowWorkspaceRoot` (default false) acceptable as the "disabled, not deleted" switch, or does the CA prefer a module constant? Recommendation: the prop (tests can reach the kept code).
- C2. Which exact function is "the header's path"? This spec uses setter plus `navigate` to `/workspaces/$id/chat` (`Sidebar.tsx:595-596`); `useSelectSession.ts:147-156` adds attach rollback. Recommendation: the Sidebar pattern, with the rollback of US-4.5 only if the chat attach is part of the switch.
- C3. Are archived workspaces "known" for a link (US-7)? Recommendation: yes, the same set as the workspace pick.
- C4. Does the #2085 pack (5xx text, knowledge-box local check) land before this work starts? Not on base f3b441f55; US-8 AS-4 depends on it.

## 17. Holdout evaluation scenarios (NOT in the TDD plan or the traceability matrix; for the lead or an outside evaluator after the build)

Happy
- H-1. Two workspaces "Alpha" and "Beta". Open a chat in Alpha. Click Library in the sidebar. You see only Alpha's folders and find no control that lists Beta.
- H-2. In an Alpha chat an agent writes a link to a Beta file. Click it. Within a few seconds the sidebar, the chat and the Library all say Beta, and the file is open.
- H-3. Type "keep me" in an Alpha chat, click a Beta link, then go back to the Alpha chat. "keep me" is in the box.
- H-4. In a fresh browser tab, paste `#/library?workspace=<Beta id>&path=<file>`. The Beta file shows, and a later visit to chat is in Beta.

Error
- H-5. A link to `ws-does-not-exist` leaves you where you are, and a sentence names that id and offers to open the current workspace's Library.
- H-6. Stop the gateway and click a Beta link: you get a connection message and are still in Alpha.

Edge
- H-7. Open the Library in a brand-new session before choosing any workspace: it shows the default workspace, and the chat header still says no workspace.
- H-8. Press the browser Back button after a cross-workspace link: nothing breaks, and no "all workspaces" screen appears at any time.
- H-9. Open Attach from library in an Alpha chat while Beta has files: only Alpha files are offered.

## 18. Counts and verification log

Counts: 10 user stories; 42 acceptance scenarios (3+3+4+5+5+5+6+4+5+2); 36 BDD scenarios (BS-1 to BS-36); 50 tests (9 unit, 37 integration, 4 e2e); 4 datasets (D-1 to D-4, 32 rows); 19 FR; 6 SC; 9 holdout; 3 founder questions; R2: 9 re-aimed test cases in 4 files, 8 kept groups.

Commands run (all read-only except the worktree and this file): `gh api repos/elicify-ai/omnipus/issues/comments/7597570442`; `gh issue view 2082 --comments`; `git fetch engine-upstream release/v0.1.1` (head `f3b441f55`); `git worktree add -b teamc/2082-spec-20261210 /workspace/wt-2082-spec FETCH_HEAD`; `sed -n` and `grep -n` over the files cited in sections 2 and 3; reads of `decisions/2026-12-04-ca-library-workspace-bound.md`, `2026-12-05-ca-2054-attach-from-library-shape.md`, `2026-12-04-founder-2085-chats-delete-with-workspace.md` and `reviews-teamc-planning-2026-12-10/size-2082-1969-2026-12-10.md`. The `origin` remote of `/workspace/omnipus-ai` is `omnipus-ai` and has no `release/v0.1.1`; `engine-upstream` (elicify-ai/omnipus) is the base, as in the sizing note.
Not done: no test or build was run; the #2054 picker code was not found in any readable tree; the full bodies of the re-run test files were not read.

---

## 19. Addendum: US-11 (#1157) an invalid Library path shows the not-found message

Added 16 Dec 2026 by Claude Sonnet 5.5 (lane: #2082 spec addendum #1157). PM ruling: #1157 rides in #2082. Issue: elicify-ai/omnipus#1157 "Library: two of four wrong paths show the root with no not-found message" (defect X13, UAT 1 Oct, build `a34b927c`; ask: "Show the same not-found message for every invalid path"). Amended 16 Dec 2026 (CA answers of 07:40Z: Q-C5 yes, Q-C6 no, Q-C7 nearest existing folder; new FR-024/025, see 19.8). Evidence: sweep validator `closing-sweep-2026-12-10/results/validator-opus-1157-2026-12-16.md` (FAIL) and tester `1157-tester-sonnet-2-2026-12-10.md` lines 8-12 on build `f3b441f55`. Code read at the worktree base `afaf215b9f` (same product code as `f3b441f55`; the RED pack only adds tests). The numbering continues sections 4 to 12: the existing US-9 is the Attach picker, so this story is **US-11**; the issue's wording "US-9" was not used to avoid two stories with one id.

### 19.1 What the code does today (the facts the story rests on)

**The existing not-found message.** Text: `"<path>" was not found. Showing the folder that would contain it.` [V `src/components/library/LibraryExplorer.tsx:558`]. Shown in a `LibraryErrorBanner` (`role="alert"`, test id `library-deeplink-unresolved`) above the listing, not dismissible [V `LibraryExplorer.tsx:1163-1172`; `LibraryErrorBanner.tsx:25-34`]. Two sibling texts exist and are NOT "not found": a hidden file says `"<path>" is a hidden file. Turn on Show hidden to open it.` [V `:556`], and a path that names a folder opens that folder with no banner [V `:541-548`]. The message is claimed only when: a path is selected, no entry matches, a workspace is open, the shown folder is the folder that would hold the path, and its listing loaded and is not refetching [V `:528-535`]. While loading, or when the listing failed, no claim is made [V comment `:519-523`].

**Which routes exist** (the router is a hash router [V `src/main.tsx:29`], so only what follows `#` is a route [I: standard TanStack hash history; the testers' non-hash URLs ending on the chat page agree]):

| Route (after `#`) | Real? | How `path` reaches the Library | Shows the message today |
|---|---|---|---|
| `/library?workspace=<id>&path=<p>` | Yes [V `routeTree.gen.ts:89-90`, `routes/_app/library.tsx:29-32`] | `address={{workspaceId, path}}` [V `library.tsx:84`] | Yes for a missing file or folder directly in a listed folder: test `LibraryExplorer.address.test.tsx:152-156` [V read, not run]. Not tested on the real route. |
| `/panel/library?workspace=<id>&path=<p>` (full-screen) | Yes [V `routeTree.gen.ts:145-146`, `_fullscreen.panel.$panelId.tsx`; `registry.tsx:147-162` `fromSearch` reads `workspace` and `path`] | panel context path | Same explorer, so yes by the same rule [I]. Not tested. |
| `/workspaces/<id>/chat?panel=library` (docked panel) | Yes | A URL `path` is **not read**: `validateSearch` sets every key but `panel`, `agent`, `open` to undefined [V `routes/_app/workspaces.$workspaceId.chat.tsx:25-38`] and `usePanelDeepLink` replaces the URL without it [V `usePanelDeepLink.ts:52-57, 244, 262`; adoption context carries only the workspace, `:136-146`]. The panel gets a path only from `openPanel('library', {workspaceId, path})` (chat links, `openLibraryAt.ts:51`) | Yes for a chat link to a missing file: `LibraryPanel.missingRefresh.test.tsx:133` [V read, not run] |
| `/library/nope`, `/workspaces/<id>/library`, `/workspaces/<id>/library/nope` | **No**: not in the route tree (only `/library` and `/panel/$panelId` name the Library) [V grep `routeTree.gen.ts`] | none | App 404 "This page drifted into the deep." [V `routes/__root.tsx:8-31`; tester line 8 and extras] |

**The four URLs of the issue, classified** (build `f3b441f55`, tester 2; the exact original four of lane-P D5 are only on the Mac, validator caveat 1):

| # | URL as tried | What it is | Seen | In scope of US-11 |
|---|---|---|---|---|
| 1 | `#/library/nope` | Not a route (`/library` takes no path segment) | app 404 | No: route question, section 19.6 Q-C5 |
| 2 | `/?panel=library&path=nope` | Query before the `#`: not read by a hash router [I]; the app opens the chat | normal chat, no panel | No: not an address of the product. The product address of a docked panel is row 3 of the table above |
| 3 | `/panel/library?path=nope` | A path without `#`: not a route [I]; the product route is `#/panel/library?...` | chat, no panel | No for this spelling. The real `#/panel/library?path=nope` was never tried: OPEN, covered by BS-37 and BS-38 |
| 4 | `/workspaces/<id>/library/nope` | Not a route | chat (non-hash) / app 404 (hash) | No: not a route |
| 5 | `#/workspaces/<id>/chat?panel=library&path=nope` | Real panel URL; `path` dropped by design | Library root "No files in this workspace yet." | See 19.6 Q-C6: the URL carries no path, so nothing "invalid" reaches the Library |

**Gaps inside the Library that the code shows** (these are what US-11 fixes):

- **G-1, no workspace in the address.** With no workspace the explorer holds `workspaceId = null`, so the "not found" claim cannot be made (`workspaceId !== null` is a condition [V `:531`]) and the person sees the all-workspaces root (the behaviour #2082 removes). `#/library?path=nope` and `#/panel/library?path=nope` therefore show the root with no message today [I from `:528-535`; not run]. After US-2 (the Library resolves the active workspace) the condition holds and the message appears; US-11 pins that this order of work is not skipped.
- **G-2, a missing parent folder.** For `a/b/nope.md` where `a/b` does not exist, the folder that would hold the path is `a/b`; its listing is requested [V `LibraryExplorer.tsx:316, 388-392, 434-436`], is refused (the server maps "not found" to 404 [V `pkg/gateway/rest_library.go:189-190`]; that the listing of a missing directory takes this branch is [I, not run]) and the screen shows `Could not load this folder.` with Retry [V `LibraryExplorer.tsx:1316-1322`], with no not-found message, because the claim needs a loaded listing. A missing folder is as invalid as a missing file (ask: "every invalid path").

### 19.2 Pass rule (observable)

An **invalid path** is any path in the Library address (file or folder, at any depth) that does not exist in the active workspace. The observable rule: **for every invalid path the person sees the existing not-found message, same text and same place (the `library-deeplink-unresolved` banner above the listing); never silently the root listing, never the generic "Could not load this folder." for a path that simply does not exist.** The text is the existing one (`LibraryExplorer.tsx:558`); this story adds no new wording. Not changed: the hidden-file wording, the folder-opens-the-folder rule, and the "say nothing until the listing has loaded" rule.

### US-11 (P1) An invalid Library path shows the not-found message (#1157)

*Why P1:* a person who follows a stale address or link sees the root as if nothing was asked; defect X13 (Minor) is on the release epic and the PM put it in this landing.
*Independent test:* open the Library on `path=nope` in the active workspace, on each Library address (standalone page, full-screen panel, docked panel by chat link).

1. **Given** the active workspace has no `nope.md`, **When** the person opens the Library page with `workspace=<active>&path=nope.md`, **Then** the not-found message `"nope.md" was not found. Showing the folder that would contain it.` is shown above the root listing.
2. **Given** the same, **When** the address has `path=nope.md` and **no** `workspace`, **Then** the Library resolves the active workspace (US-2) and shows the same message; it does not show the root without a message.
3. **Given** the same on the full-screen panel `#/panel/library?path=nope.md` (with and without `workspace`), **Then** the same message shows.
4. **Given** the docked panel is opened with a path that does not exist (a chat link to a deleted file), **Then** the same message shows (existing behaviour, kept).
5. **Given** a path whose direct parent folder does not exist (`gone/dir/nope.md`), **When** the Library opens on it, **Then** the Library lists the nearest existing folder (the nearest existing ancestor; the workspace root at the least) and shows the second sentence `"gone/dir/nope.md" was not found. Showing the nearest folder that exists.`; the person does not get "Could not load this folder." for it. (CA Q-C7, 07:40Z 16 Dec; replaces the earlier open question.) [I: depends on the listing of a missing folder returning 404.]
6. **Given** a path that names a folder that does not exist (`nope`), **Then** the not-found message shows (the existing sentence when the direct parent exists, the second sentence when it does not; AS-10); **Given** it names an existing folder, **Then** that folder opens with no message (D-36, kept); **Given** it names an existing hidden file, **Then** the hidden-file wording shows (kept).
7. **Given** the folder listing is still loading, or the listing itself failed for another reason (5xx, network), **Then** no not-found claim is made; the loading skeleton or the existing `Could not load this folder.` with Retry shows (kept).
8. **Given** the message is shown and the person opens another folder or file, **Then** the message goes away (kept).
9. **Given** an address that is not a Library route (`#/library/nope`, `#/workspaces/<id>/library/nope`), **Then** nothing in this story changes it: the generic app 404 stays. **DECIDED** (CA Q-C5 YES, 07:40Z 16 Dec); pinned by T-I-47 (section 19.5).
10. **Given** a missing folder-like path (a last segment with no file extension, e.g. `notes/nope` or `gone/dir`), **When** the Library opens on it, **Then** the not-found message shows, never a silent listing; the direct parent exists gives the existing sentence and that parent's listing, the direct parent missing gives the second sentence and the nearest existing folder's listing (FR-024, FR-025).
11. **Given** a missing path typed with a trailing slash (`nope/`), **Then** the path is trimmed first (one slash, once, FR-026) and FR-025 is applied to the trimmed path `nope`: its direct parent is the root, which exists, so the FIRST sentence shows, naming the trimmed path: `"nope" was not found. Showing the folder that would contain it.`, with the root listing. (DECIDED, CA 09:20Z 16 Dec: "TRIM FIRST, then apply FR-025 to the trimmed path"; OPEN-7 = A.)
12. **Given** an EXISTING folder typed with one trailing slash (`notes/`), **When** the Library opens on it, **Then** it opens the folder `notes` exactly like `notes` (the listing of `notes` shows, no not-found banner); one trailing slash is trimmed, once, where the path is read (FR-026). **And** a path with two trailing slashes (`notes//`) loses only one: it is NOT read as `notes` (decided, CA 09:20Z, OPEN-8: it trims once to `notes/`, a banner shows, `notes` is NOT opened, no wording pinned).

### 19.3 BDD scenarios

### Feature: invalid Library path (#1157)

**BS-37 Standalone page, missing file, workspace named** [Error]
Given the active workspace `ws-1` whose root has `plan.md` only. When `#/library?workspace=ws-1&path=nope.md` opens. Then the banner `library-deeplink-unresolved` shows `"nope.md" was not found. Showing the folder that would contain it.` And the root listing shows `plan.md`.
Traces to: US-11 AS-1

**BS-38 No workspace in the address resolves the active workspace and still shows the message** [Edge]
Given active `ws-1` and the address `#/library?path=nope.md` (and `#/panel/library?path=nope.md`). When it opens. Then the same banner shows. And no list of workspaces is shown.
Traces to: US-11 AS-2, AS-3

**BS-39 Docked panel, link to a deleted file** [Error]
Given the docked Library and a chat link to `notes/gone.md` in the active workspace. When the link is clicked. Then the same banner names `notes/gone.md` (after the refresh the open performs).
Traces to: US-11 AS-4

**BS-40 Missing parent folder shows the second sentence and the nearest existing folder** [Error]
Given `gone/dir` and `gone` do not exist (their listings answer 404) and the root holds `notes/`. When the Library opens on `gone/dir/nope.md`. Then the banner `library-deeplink-unresolved` shows `"gone/dir/nope.md" was not found. Showing the nearest folder that exists.` And the root listing shows `notes`. And `library-entries-error` ("Could not load this folder.") is not shown for this address.
Traces to: US-11 AS-5 (amended: CA Q-C7)

**BS-41 Missing folder, existing folder and hidden file keep their own results** [Edge, Scenario Outline]
Examples: `nope` (absent) gives the not-found banner; `notes` (existing folder) opens `notes` with no banner; `.secret.md` (existing hidden) gives the hidden-file wording.
Traces to: US-11 AS-6

**BS-42 No claim from a loading or failed listing** [Error]
Given the folder listing never settles, or fails with 500. When the Library opens on `nope.md`. Then no not-found banner shows; the skeleton, or `Could not load this folder.` with Retry, shows.
Traces to: US-11 AS-7

**BS-43 The message clears when the address changes** [Edge]
Given the banner shows. When the person opens a folder. Then the banner is gone.
Traces to: US-11 AS-8

**BS-44 Non-Library addresses are untouched** [Edge]
Given `#/library/nope`. When it opens. Then the app 404 "This page drifted into the deep." shows, as today. (Pins the decided out-of-scope ruling: CA Q-C5 YES, 07:40Z 16 Dec.)
Traces to: US-11 AS-9

**BS-45 Missing folder-like path, direct parent exists, keeps the existing sentence** [Error, Scenario Outline]
Examples: `nope` (parent = root) and `notes/nope` (parent `notes` exists). When the Library opens on it. Then the banner shows `"<path>" was not found. Showing the folder that would contain it.` And the parent's listing shows (root, resp. `notes`). The banner is never absent.
Traces to: US-11 AS-6, AS-10

**BS-46 Missing folder-like path, direct parent missing, shows the second sentence** [Error]
Given `gone` does not exist (listing 404) and the root holds `notes/`. When the Library opens on `gone/dir`. Then the banner shows `"gone/dir" was not found. Showing the nearest folder that exists.` And the root listing shows `notes`. And `library-entries-error` is not shown.
Traces to: US-11 AS-10

**BS-47 The nearest existing ancestor is listed, not always the root** [Edge]
Given `notes` exists, `notes/gone` does not (listing 404). When the Library opens on `notes/gone/nope.md`. Then the banner shows `"notes/gone/nope.md" was not found. Showing the nearest folder that exists.` And the `notes` listing shows (not the root).
Traces to: US-11 AS-5

**BS-48 Missing path with a trailing slash: trim first, then the parent rule** [Edge]
Given `nope` does not exist (the root exists). When the Library opens on `nope/`. Then the path is read as `nope` (one slash trimmed), the banner shows `"nope" was not found. Showing the folder that would contain it.` And the root listing shows. And the second sentence is NOT shown. (CA 09:20Z, OPEN-7 = A.)
Traces to: US-11 AS-11

**BS-49 An existing folder with one trailing slash opens like the folder** [Edge]
Given the root holds `notes/` with `plan.md`. When the Library opens on `notes/` (`#/library?workspace=ws-1&path=notes/`). Then the listing of `notes` shows (`plan.md`). And no banner `library-deeplink-unresolved` shows. (Same result as `path=notes`, D-5 row 5.)
Traces to: US-11 AS-12

**BS-50 Only one trailing slash is trimmed, not two** [Edge]
Given the root holds `notes/`. When the Library opens on `notes//`. Then the path is read as `notes/` (one slash trimmed once), no entry has that path, and the banner `library-deeplink-unresolved` shows; the Library does NOT open the folder `notes` as if `notes//` were `notes`. (No wording pinned: decided, CA 09:20Z, OPEN-8.)
Traces to: US-11 AS-12

### 19.4 Tests (TDD plan addition) and requirements

Test names continue sections 10.1 and 10.2. The test author writes them failing first where the behaviour is new (BS-38, BS-40) and as pinning tests where the behaviour exists (BS-37, BS-39, BS-41, BS-43). Product code is not changed to make a test pass (R2).

| ID | Level | Test name | File | Traces |
|---|---|---|---|---|
| T-I-38 | Integration | `LibraryExplorer addressed: missing file in a loaded folder shows the existing not-found text` (pins; text equals the quoted string) | `LibraryExplorer.address.test.tsx` (new case beside line 152) | BS-37 |
| T-I-39 | Integration | `/library route: workspace and missing path shows the not-found banner` | `src/routes/_app/-library.test.tsx` new case | BS-37 |
| T-I-40 | Integration | `/library route: path with no workspace resolves the active workspace and shows the not-found banner, no workspace rows` | `-library.test.tsx` new case (RED until US-2 is built) | BS-38 |
| T-I-41 | Integration | `full-screen panel route: path with and without workspace shows the not-found banner` | new `src/routes/_fullscreen/-panel.library.invalidPath.test.tsx` (the existing `-fullscreen.*.test.tsx` files sit in `src/routes/`; the author picks the name beside them) | BS-38 |
| T-I-42 | Integration | `LibraryPanel docked: link to a deleted file shows the not-found banner` (pins) | `LibraryPanel.missingRefresh.test.tsx` already holds it at `:133`; add the assertion that the text equals the quoted string if absent | BS-39 |
| T-I-43 | Integration | `LibraryExplorer addressed: a path under a missing folder (listing 404) shows the not-found banner, not library-entries-error` (AMENDED 16 Dec: expects the second sentence `... Showing the nearest folder that exists.` and the root listing, not the first sentence; see 19.8) | `LibraryExplorer.address.test.tsx` case (RED today; GLM's version asserts the old sentence and needs re-authoring) | BS-40 |
| T-I-44 | Integration | `LibraryExplorer addressed: missing folder, existing folder, hidden file each keep their result` (dataset D-5) | same | BS-41 |
| T-I-45 | Integration | `LibraryExplorer addressed: no not-found claim while loading or after a 500 listing` | same (the in-flight case exists at `LibraryExplorer.test.tsx:1462-1470`; add the 500 case) | BS-42 |
| T-I-46 | Integration | `LibraryExplorer addressed: the banner clears after opening another folder` (pins; exists at `LibraryExplorer.test.tsx:1408-1429`, re-run only) | `LibraryExplorer.test.tsx` | BS-43 |
| T-I-47 | Integration | `app router: #/library/nope still renders the app 404` (DECIDED, CA Q-C5 YES: a permanent pin, not a placeholder) | `src/routes/_app/-library.test.tsx` new case, or the existing `-wu11-retired-routes.test.tsx` pattern at `:203-249` (GLM: `-library.notFoundRoute.test.tsx`) | BS-44 |
| T-I-48 | Integration | `LibraryExplorer addressed: missing parent (direct parent absent) shows the second sentence and lists the nearest existing folder` (D-5 rows 4, 9, 10 expect the second sentence. **Row 11 (`nope/`) is RE-AIMED 16 Dec (CA 09:20Z, OPEN-7 = A): trim first, then FR-025 on `nope`, parent = root exists, so it expects the FIRST sentence `"nope" was not found. Showing the folder that would contain it.` and the root listing, NOT the second sentence.** A mock with 404 for every missing ancestor, 200 for the existing ones) | `LibraryExplorer.address.test.tsx` new case (RED today) | BS-40, BS-46, BS-47, BS-48 |
| T-I-49 | Integration | `LibraryExplorer addressed: missing folder-like path with an existing parent shows the first sentence and the parent's listing, never silently` (D-5 rows 2, 8; and the second sentence is NOT shown) | same (row 2 exists in GLM's it.each and is green; row 8 is new) | BS-45 |
| T-I-50 | Integration | `/library route: workspace and path under a missing folder shows the second sentence` (real route, `path=gone/dir`) | `src/routes/_app/-library.invalidPath.test.tsx` new case (RED today) | BS-46 |
| T-I-51 | Integration | `LibraryExplorer addressed: an existing folder with one trailing slash opens that folder, no banner` (D-5 row 12; asserts the `notes` listing and that `library-deeplink-unresolved` is absent, the same as row 5) | `LibraryExplorer.address.test.tsx` new case | BS-49 |
| T-I-52 | Integration | `LibraryExplorer addressed: only one trailing slash is trimmed (notes// is not read as notes)` (D-5 row 13; asserts that the `notes` folder is NOT opened silently and that the banner shows; no wording pinned: DECIDED, CA 09:20Z, OPEN-8) | same | BS-50 |
| T-I-53 | Integration | `LibraryExplorer addressed: an existing folder without a slash still opens (guard)` (D-5 row 5, `notes`, asserted together with row 12 in one it.each so that `notes` and `notes/` give the same listing and no banner; guards against the trim breaking the plain path) | same | BS-41, BS-49 |
| T-E-05 | E2E (CI-only, Fly UAT gateway, one targeted file) | `library-active-workspace: invalid path on #/library and #/panel/library shows the not-found banner; root is never shown silently` | `tests/e2e/library-active-workspace.spec.ts` new case | BS-37, BS-38 |

**D-5 Invalid-path dataset** (T-I-44; workspace `ws-1`, root holds `notes/` with `plan.md` and `.secret.md`)

| Row | `path` | Expected |
|---|---|---|
| 1 | `nope.md` | not-found banner naming `nope.md` |
| 2 | `nope` | not-found banner naming `nope` |
| 3 | `notes/nope.md` | not-found banner; `notes` listing shown |
| 4 | `gone/dir/nope.md` (listings of `gone/dir` and `gone` answer 404) | **second sentence** naming the whole path; root listing; no `library-entries-error` (AMENDED 16 Dec, CA Q-C7; was: first sentence) |
| 5 | `notes` | folder `notes` opens; no banner |
| 6 | `notes/.secret.md` (Show hidden off) | hidden-file wording |
| 7 | `notes/plan.md` | file opens; no banner |
| 8 | `notes/nope` (missing folder-like path, direct parent `notes` exists) | first sentence naming `notes/nope`; `notes` listing |
| 9 | `gone/dir` (missing folder-like path, direct parent `gone` missing, 404) | second sentence naming `gone/dir`; root listing; no `library-entries-error` |
| 10 | `notes/gone/nope.md` (`notes` exists, `notes/gone` 404) | second sentence naming the whole path; `notes` listing (nearest existing ancestor, not the root) |
| 11 | `nope/` (missing, one trailing slash; trim first, the path is read as `nope`, direct parent = root, which exists) | FIRST sentence naming the trimmed path: `"nope" was not found. Showing the folder that would contain it.`; root listing; no second sentence; no `library-entries-error` (CA 09:20Z, OPEN-7 = A; was: second sentence naming `nope/`) |
| 12 | `notes/` (EXISTING folder, one trailing slash) | **DECIDED (CA Q-C8 YES, 08:32Z 16 Dec):** the folder `notes` opens, its listing shows (`plan.md`), no banner, the same as row 5. Expected RED on today's code (inferred, not run): `parentDirOf('notes/')` is `notes`, no entry has the path `notes/`, so `"notes/" was not found...` shows for a folder that exists |
| 13 | `notes//` (two trailing slashes) | trimmed once to `notes/` (not a valid folder name, matches no entry): a not-found banner shows and `notes` is NOT opened. No wording is pinned (DECIDED, CA 09:20Z, OPEN-8). Likely green today (inferred, not run) |

Functional requirements and success criteria (continuing 12):

| ID | Requirement |
|---|---|
| FR-020 | For a path (file or folder, any depth) that does not exist in the active workspace, every Library address that carries a path (the `/library` page, the full-screen panel, the docked panel opened with a path) MUST show a not-found message (the existing sentence `LibraryExplorer.tsx:558`, or the second sentence of FR-025) in the existing place (`library-deeplink-unresolved`). |
| FR-021 | The Library MUST NOT show the root listing, or the generic `Could not load this folder.`, as the only answer to a path that does not exist. |
| FR-022 | A path with no `workspace` MUST resolve the active workspace (FR-002) before the not-found claim is made; the claim MUST NOT be made while the listing is loading or failed, and the existing results for an existing folder and a hidden file MUST stay. |
| FR-023 | No new message text is added by this story EXCEPT the one sentence of FR-025; no server, contract or generated file changes (FR-017 holds). (Amended 16 Dec: was "no new text".) |
| FR-024 | A missing folder-like path (a last segment with no file extension, such as `nope`, `notes/nope`, `gone/dir`) MUST show the not-found message exactly like a missing file; it MUST NOT show a listing with no message. The code has no extension test: a path that matches no listing entry is handled the same whatever its shape [V `LibraryExplorer.tsx:528-560`], so this requirement pins that and the missing-parent case below. |
| FR-025 | The wording follows the direct parent: when the direct parent folder of the missing path exists, the sentence stays `"<path>" was not found. Showing the folder that would contain it.` and that parent is listed; when the direct parent does not exist, the Library MUST list the nearest existing folder (nearest existing ancestor, the workspace root at the least) and MUST show `"<path>" was not found. Showing the nearest folder that exists.` Founder-facing text is the CA's wording (Q-C7, 07:40Z 16 Dec). |

| FR-026 | **One trailing slash is trimmed, once, at the single place where the Library reads the path** (CA Q-C8 YES, 08:32Z 16 Dec): an existing folder typed `notes/` opens the existing folder `notes` (its listing shows, no not-found banner); a missing `nope/` gets the not-found banner with the parent rule of FR-025 (D-5 row 11 stays); `notes//` loses one slash only. Not in every caller. Code location (read at head `98f112e5ef`): the `path` field of the `address` prop (`LibraryExplorer.tsx:135`) is read at `:298` (`internalSelectedPath` initial value), `:301` (`selectedPath = addressed ? address?.path ?? null : ...`) and `:316` (initial `browsedDir`, `address?.path ? parentDirOf(address.path) : ...`); `parentDirOf` is `:230-233` and does not trim. The requirement is one read of `address?.path` with the trim applied there, so that `selectedPath`, `selectedDir` (`:388`), the entry match (`:492`, `:543`) and the banner all see the same value; `parentDirOf` itself is NOT changed, and no other caller trims. The `:596` comparison (`address?.path` against the next path, to skip a no-op navigation) reads the raw prop and is not a read of the path for display; whether it needs the same value is the implementer's check. |

| ID | Success criterion |
|---|---|
| SC-007 | For every row of D-5, the rendered Library shows exactly the expected result (T-I-44), and T-I-43 fails on base `f3b441f55` and passes after the fix. |
| SC-009 | For every row of D-5 except the wording of row 13 (no wording pinned, decided), the rendered Library shows exactly the expected sentence and listing (T-I-44, T-I-48 to 53); T-I-48 (rows 4, 9, 10), T-I-50 and T-I-51 fail on the current product code (T-I-51 inferred, not run) and pass after the fix; T-I-48 row 11 is also RED today because the current code gives the second sentence naming `nope/` (inferred, not run). |
| SC-008 | On the Fly UAT gateway, T-E-05 shows the banner on `#/library?workspace=<id>&path=nope` and `#/panel/library?path=nope`; the screenshot carries the address bar (validator condition). |

Traceability (continuing the matrix):

| Requirement | Story | BDD | Tests |
|---|---|---|---|
| FR-020 | US-11 | BS-37, BS-38, BS-39, BS-40, BS-46 | T-I-38 to 43, T-I-48 to 50, T-E-05 |
| FR-021 | US-11 | BS-38, BS-40 | T-I-40, T-I-43, T-I-48 |
| FR-022 | US-11, US-2 | BS-38, BS-41, BS-42, BS-43 | T-I-40, T-I-44 to 46 |
| FR-023 | US-11 | none by design (a diff property) | SC-004, run by the checker lane |
| FR-024 | US-11 | BS-45, BS-46, BS-48 | T-I-44, T-I-48, T-I-49 |
| FR-025 | US-11 | BS-40, BS-45, BS-46, BS-47, BS-48 | T-I-43, T-I-48 to 50 |
| FR-026 | US-11 | BS-41, BS-48, BS-49, BS-50 | T-I-44, T-I-48, T-I-51, T-I-52, T-I-53 |

BS-44 and T-I-47 pin the decided out-of-scope ruling (CA Q-C5 YES; no requirement; they trace to US-11 AS-9). Addendum counts (amended 16 Dec): 1 story; 12 acceptance scenarios; 14 BDD scenarios (BS-37 to BS-50); 17 tests (16 integration T-I-38 to T-I-53, 1 e2e CI-only; no unit test and no exported helper: DECIDED, CA 09:20Z, OPEN-9); 1 dataset (D-5, 13 rows, none OPEN); 7 FR (FR-020 to FR-026); 3 SC (SC-007 to SC-009). (Amended 16 Dec, Q-C8/Q-C9: AS-12, BS-49/50, T-I-51/52, D-5 row 13, FR-026; 09:20Z: T-I-53 guard, row 11 re-aimed.)

**Existing GLM tests that stay valid after this amendment (list from this spec, inferred: the GLM files were not re-read by this lane):** T-I-38, T-I-39, T-I-42, T-I-44 for rows 1 to 10 (none uses a trailing slash), T-I-45, T-I-46, T-I-47; T-I-43, T-I-48 (rows 4, 9, 10), T-I-49 and T-I-50 keep the status they already had (Q-C7); the original pre-existing tests of section 3.2. **Needing a new GLM run 5:** T-I-48 row 11 (re-aimed to the first sentence naming `nope`), T-I-51 (row 12, RED expected today, inferred, not run), T-I-52 (row 13, no wording pinned), T-I-53 (the `notes` no-slash guard). Coverage of the four addresses together: `notes` = T-I-53 (and T-I-44 row 5), `notes/` = T-I-51, `nope/` = T-I-48 row 11, `notes//` = T-I-52.

### 19.5 Out of scope (with reasons)

| Item | Why it is out |
|---|---|
| `#/library/nope` (generic app 404) | `/library` is a route with query parameters only; `/library/nope` matches no route [V `routeTree.gen.ts`], so the app's 404 is the router's answer for any unknown address [V `__root.tsx:8-31`]. Not a Library path. **DECIDED: stays the app 404** (CA Q-C5 YES, 07:40Z 16 Dec); pinned by T-I-47 |
| `#/workspaces/<id>/library` and `/library/nope` | No such route [V]; same reason |
| `/?panel=library&path=nope` and `/panel/library?path=nope` without `#` | Not addresses of a hash-routed app [I]; the app opens the chat. The real forms are covered (BS-37, BS-38) |
| `#/workspaces/<id>/chat?panel=library&path=nope` | The chat route drops every key but `panel`, `agent`, `open` by design [V `chat.tsx:25-38`, `usePanelDeepLink.ts:52-57`]; no path reaches the Library, so the root listing is the answer to "open the Library". **DECIDED: keeps dropping `path`; not part of #1157** (CA Q-C6 NO, 07:40Z 16 Dec). No test added by this story (panel-shell spec US-7 AS-4 owns it) |
| Other not-found texts (workspace, hidden file) | Own wording, own stories (US-7, hidden-file rule) |

### 19.6 Decisions of the CA and remaining questions (not for the founder)

- **Q-C5 DECIDED, YES (CA, 07:40Z 16 Dec 2026).** `#/library/nope` and `/workspaces/<id>/library/nope` stay the generic app 404; they are not Library routes. Pinned by T-I-47 (BS-44).
- **Q-C6 DECIDED, NO (CA, 07:40Z 16 Dec 2026).** The chat link `?panel=library` keeps dropping `path`; not part of #1157.
- **Q-C7 DECIDED (CA, 07:40Z 16 Dec 2026).** For a missing path whose direct parent also does not exist (e.g. `gone/dir/x.md`) the Library lists the nearest existing folder and shows the second sentence `"<path>" was not found. Showing the nearest folder that exists.`; when the direct parent exists, the existing sentence `"<path>" was not found. Showing the folder that would contain it.` (`LibraryExplorer.tsx:558`) stays unchanged (FR-025). Reading note: the CA's words "a SECOND sentence" are taken as a second variant of the one banner (the whole text above replaces the first sentence's tail), not as two sentences in one banner; confirm in Q-C9.
- **Q-C8 DECIDED, YES (CA, 08:32Z 16 Dec 2026).** Trim ONE trailing slash, once, at the point where the path is read (not in every caller). An existing folder typed `notes/` opens the existing folder `notes` (listing shown, no not-found banner); a missing `nope/` gets the not-found banner with the same parent rule as FR-025 (D-5 row 11 stays as is). Recorded as FR-026, AS-12, BS-49/50, D-5 rows 12 and 13, T-I-51/52. (Earlier text, replaced: code did not trim, `parentDirOf('notes/')` is `notes` [V `:230-233`], so the banner `"notes/" was not found` showed for a folder that exists [I; not run].)
- **Q-C9 DECIDED, YES (CA, 08:32Z 16 Dec 2026).** The "second sentence" of Q-C7 is a second WORDING of the one existing banner: same component (`LibraryErrorBanner`), same place (`library-deeplink-unresolved`), same style, chosen by whether the direct parent exists. No new component. This confirms the reading used in FR-025; the reading note of Q-C7 is now closed.

### 19.7 Open items

- OPEN-1: the four lane-P D5 paths are on the Mac only; the original four may differ from the validator's list (validator caveat 1).
- OPEN-2: `#/library?workspace=<id>&path=nope` and `#/panel/library?path=nope` were never opened by a tester on a live build; T-E-05 does that.
- OPEN-3: that the listing of a missing directory answers 404 (G-2) is inferred from `mapLibraryErr`; T-I-43 uses an assumed 404; the test author checks the real handler.
- OPEN-4: US-2 must be built first for T-I-40 and T-I-41 (no workspace in the address).
- OPEN-5: CLOSED 16 Dec (Q-C8 YES and Q-C9 YES, 19.6).
- OPEN-7: DECIDED (CA 09:20Z 16 Dec, option A): "TRIM FIRST, then apply FR-025 to the trimmed path". `nope/` reads as `nope`, parent = root (exists), so D-5 row 11, BS-48, AS-11 and T-I-48 row 11 expect the FIRST sentence naming `nope`.
- OPEN-8: DECIDED (CA 09:20Z 16 Dec): `notes//` trims once to `notes/` (not a valid folder name); assert only that a banner shows and `notes` is NOT opened, no wording pinned (BS-50, T-I-52).
- OPEN-9: DECIDED (CA 09:20Z 16 Dec): integration rows only, no exported helper, no T-U-10. The four addresses are covered by T-I-53 (`notes`), T-I-51 (`notes/`), T-I-48 row 11 (`nope/`), T-I-52 (`notes//`).
- OPEN-6: the CA's suspected cause of "two of four" (message null when `deepLinkIsFolder`) is NOT confirmed by the code, see 19.8.

### 19.8 Amendment of 16 Dec 2026 (CA answers) and one finding

Amended by Claude Sonnet 5.5 (lane: #2082 spec amendment #1157) from the CA's answers of 07:40Z 16 Dec. Sections 19.1 to 19.7 were edited in place where an answer replaced an open question (marked "DECIDED" or "AMENDED").

**The CA's suspected cause, checked against the code.** The CA said the message is null when `deepLinkIsFolder` is true, so a missing folder-like path shows a listing with no message. The code: `deepLinkMessage = !deepLinkUnresolved || deepLinkIsFolder ? null : ...` [V `LibraryExplorer.tsx:554-558`], but `deepLinkIsFolder = deepLinkUnresolved && selectedPath !== null && sortedEntries.some((e) => e.is_dir && e.path === selectedPath)` [V `:542-543`]: it is true only when the listing CONTAINS a directory entry with that exact path, i.e. the folder exists (the D-36 rule, comment `:536-541`). For a missing folder-like path with an existing parent, no entry matches, `deepLinkIsFolder` is false and the message shows. GLM's D-5 row 2 (`nope`) passes on today's code, which agrees (GLM report, `address-t-i-38-43-44-45.run3.log`; read from the report, not re-run by this lane). So the lines 553-555 are not a cause of a silent listing. 🔶 Inferred (medium-high): the silent or wrong cases are, instead, (a) no workspace in the address (G-1, `:531`), (b) a missing parent, which gave `Could not load this folder.` (G-2), and (c) a trailing slash (Q-C8). FR-024 is added as asked; it is a pin for the existing-parent case (green today) and RED only for the missing-parent case (T-I-48).

**"Folder-like", defined from the code.** The code has no folder-like test: no file-extension check exists; the only name test is the dot-prefix (hidden file) test [V `:551`]. A path is either a file entry match (`!e.is_dir`, `:492`), a directory entry match (`:543`), or no match (the not-found branch). So "folder-like" in this spec is a naming aid for rows only: a last segment without an extension. A trailing slash is NOT treated as a folder marker: it stays part of `selectedPath`, and `parentDirOf` cuts at the last `/` [V `:230-233`], so before the Q-C8 decision `nope/` had parent `nope`; since the decision the trim comes first and `nope/` reads as `nope` (parent = root). Hence D-5 rows 11 and 12 and Q-C8.

**Code note for the implementer (not a requirement on how).** Today the claim needs `selectedDir === browsedDir` and a loaded listing [V `:528-535`]; the second sentence needs the Library to walk up to the nearest ancestor whose listing loads. That is a change in the component (not in the server: FR-017 holds) and the existing "no claim while loading or after a 5xx" rule (BS-42) must still hold: only a 404-class answer for a missing folder may lead to the walk-up, not a 5xx or a network error [I].
