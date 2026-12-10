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
5. **Given** a switch to `ws-Y` whose chat attach fails because the connection is lost, **When** the failure happens, **Then** the workspace is rolled back and the existing "Connection lost" toast shows, as the sidebar and search paths do (`useSelectSession.ts:147-156`). [I: applies only if the implementation attaches through that path; question C2]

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
