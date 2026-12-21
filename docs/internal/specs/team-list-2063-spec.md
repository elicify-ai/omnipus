Status: In review

ADR: none — no open design decision (the founder's two scope questions were answered on 17 Dec 2026; the Chief Architect's five file and behaviour checks were answered in the CA spec check of 17 Dec 2026, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709)

# Feature Specification: Team list screen built to the wireframe (with rider #2061, team graph opening zoom)

**Changed 21 Dec 2026**: layout requirement changed to the Mac layout, founder Q6 A, 21 Dec 2026 (13:56Z; `/workspace/omnipus-coordination/founder-answers/2026-12-21-one-page-12-questions.md` line 16; Mac commits de0347e69f25, 115eb894ab on release). Lines changed (numbered as before this note): 43, 61, 233 (US-9 AS-9), 245, 304, 334, 364, 408 (Ambiguity 15; Ambiguity 16 added after it), 840 (test 12a), 905 (Dataset E row 7), 918, 963 (FR-035), 1047, 1067. FR-032a and every other requirement are unchanged.

**Created**: 2026-12-10; revised 2026-12-17 (founder answers Q2063-1 B and Q2063-2 A, founder Q10 B, Chief Architect parallel map, rider #2061 added; references re-checked at release `152a094e7`); revised again 2026-12-17 after the Chief Architect spec check "fits with these changes" (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709): CA-1 to CA-5 and warning 10 resolved, #2061 layout wrap kept, test re-aims under R2 written down
**Input**: epic #2063 body; Chief Architect brief (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7597499013); founder answers Q148 B and Q149 (`/workspace/omnipus-coordination/decisions/2026-12-03-founder-q146-q155-visual-audit.md`) and the Q134 findings page (`/workspace/omnipus-coordination/decisions/2026-12-03-founder-q134-findings.md`: F04, F05, F19, F37); **founder answers Q2063-1 B and Q2063-2 A, 17 Dec 2026 10:18:59Z in #team-b** (`/workspace/omnipus-coordination/decisions/2026-12-17-founder-2063-team-list-q1-q2.md`); **founder Q10 B, 17 Dec 2026 09:17Z** (Team B builds #2063, frontend Opus only: `/workspace/omnipus-coordination/founder-answers/2026-12-17-inbox-answers-q1-q25.md`); **Chief Architect parallel map, 17 Dec 2026 10:30Z** (https://elicify-pod-docs.fly.storage.tigris.dev/d/g4SHg7jNeVChAHxuOmCWcFUh/Parallel-map-2063-Team-list-2061-zoom.html) and the CA's confirmation (10:27Z, relayed by the Team B lead 10:48Z) that the Mac squad has not started #2061 and Team B's one frontend Opus owns both; **Chief Architect spec check, 17 Dec 2026 (checkpoint 1, spec base): "fits with these changes"** (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709; it corrects the map's TeamPanel line); **issue #2061** text (`gh issue view 2061 -R elicify-ai/omnipus`); wireframe `/workspace/omnipus-coordination/handoffs/ui-redesign/tasks-team-wireframe/` (design-notes.md §1.2 "Team uses the same panel", §1.3, §2.8 rows 87–106, §3 problem 4, §6 states, §7 accessibility, the "Team graph opens at a readable zoom" row; app.js `renderTeam`, `teamVisible`, `teamList`, `teamGraph`, `tNode` (non-matching node `opacity:.35`), `agentRow`, `'agent-menu'`, `'fm-kind'`, `'team-clear'`); founder S-Q12 A (every grouped list starts collapsed, `/workspace/omnipus-coordination/handoffs/ui-redesign/settings-wireframe/design-notes.md`). No interview-me output exists for this epic; the founder's answers above are the input.
**Epic**: #2063 (founder priority order 10 Dec 2026, item 9: `/workspace/omnipus-coordination/founder-answers/2026-12-10-priority-order.md`). Owner: Team B (founder Q10 B).
**Riders**: #2061 "Visual audit F05: team graph opens at 21 to 30 percent zoom" (parent #2056, founder 3 Dec: fix). It changes `WorkspaceTeamGraph.tsx`, the same file the Graph dimming changes, so one frontend Opus owns both in one landing (CA ruling, no two writers). See User Story 9 and the Parallel map.
**Agent tool field table**: no agent-managed object changed (the screen reads agents, the workspace's `core_team` and its delegation graph; search, Kind and dimming write nothing).

---

## Overview

The Team panel has two views: **List** (one card per agent on the workspace's team) and **Graph** (the delegation picture). The visual audit found four problems the founder ruled must be fixed by building the screen to the wireframe (Q148 B, Q149, F05 "fix"):

- **F04 / F19** — the list does not follow the wireframe: no search, no Kind filter, plain headings instead of collapsible groups with counts, and a card grid that is sized by the *browser window* instead of the *panel*. In a docked panel on a wide window the grid squeezes three narrow columns into a 400 px panel, names and models are cut off with "…", and the three-dot menu is wider than the card it belongs to.
- **F37** — clicking an agent card does nothing; you must find "Edit" inside the three-dot menu. The founder: a click on an agent card opens the agent edit side panel.
- **F05 (#2061, rider)** — the Team graph opens at about 30 % zoom in a docked panel (21 % on a phone), so names are unreadable. The wireframe asks for 80 % or more, like the task graph.

Founder answers of 17 Dec settle scope: **Q2063-1 B** — the search and Kind filter work on the List **and** the Graph, as the wireframe draws; on the Graph, agents that do not match are dimmed. **Q2063-2 A** — the current Team header stays; the single gold "Add agent" button is out of this epic.

There is no server change, no new data and no contract change. Three existing kit parts (ListGroup, SearchField, FilterMenu), the existing editor opener and the task graph's existing zoom floor are reused.

## Existing Codebase Context

GitNexus was not queried for this spec; the files below were read directly at release `152a094e7` (branch `teamb/2063-spec` after merging `origin/release/v0.1.1`; fallback allowed by `.claude/CLAUDE.md`). Line counts were re-checked on the merged tree.

### Symbols Involved

| Symbol | Role | Context |
|---|---|---|
| `src/components/workspaces/team/TeamListView.tsx::TeamListView` | modifies | 287 lines. Renders loading / error / stale / empty states and two plain sections "Agents you chat with" and "Workers" (`TeamSection`). Splits members with `teamKindOf`; an id missing from the agents list is put in the conversation section so it stays visible and removable. |
| `TeamListView.tsx::TeamSection` | modifies (replaced by ListGroup use) | `<section>` + `<h3>` + a grid `grid-cols-1 sm:grid-cols-2 xl:grid-cols-3` — **window** breakpoints, the F19 cause. |
| `TeamListView.tsx::TeamAgentCard` | modifies | Card: AgentMark, name (`truncate`), kind label, model line (`truncate`), other-workspaces line (`truncate`); ⋯ Popover (`w-56`, 224 px) with Edit (`openEditAgentSlideOver(id, workspace.id)`), Remove from this workspace, Delete everywhere…. No card-body click. |
| `TeamListView.tsx::TeamEmptyState`, `TeamListSkeleton`, `DeleteEverywhereDialog`, `kindLabel`, `workspacesWith` | kept | Unchanged behaviour. |
| `src/components/workspaces/WorkspaceTeamTab.tsx::WorkspaceTeamTab` | modifies | 213 lines. **The parent that renders both views**: header row ("Team & delegation" heading, ViewSwitch List/Graph, outline "Add agent" menu shown in List), the not-confirmed banner, and the switch between `TeamListView` and `TeamGraphView` (`view` state, starts `'list'`). Owns the agents query (`['agents']`), warms the delegation query and loads the workspaces list. Its only host is `TeamPanel` (the route `workspaces.$workspaceId.team` redirects into the panel). This is where the one shared search/Kind state and the search row live (CA simplest path 2: "the parent that already renders both views"; CA-1 resolved, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709). The header itself is not changed (Q2063-2 A). |
| `src/components/workspaces/team/TeamPanel.tsx::TeamPanel` | reads only (not changed) | 127 lines. Resolves the workspace record and wraps `WorkspaceTeamTab`; it renders neither view. CA-1 resolved: the shared state goes in `WorkspaceTeamTab`, `TeamPanel.tsx` is unchanged (CA spec check, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709). |
| `src/components/workspaces/team/TeamGraphView.tsx::TeamGraphView` | modifies (pass-through + hint line) | 634 lines. Graph view: loads delegation, builds the node model (`buildTeamGraphModel`), renders the graph toolbar (hint `<p … truncate>` "Drag the gold dot to delegate · click an edge to tune modes & depth", autosave indicator, Add agent picker), stale/agents-failed/unsaved notices and `WorkspaceTeamGraph`. Node click already opens `openEditAgentSlideOver`. Needs the filter passed through to the canvas, and the hint line to wrap (#2061 "the hint line wraps"). |
| `src/components/workspaces/team/WorkspaceTeamGraph.tsx::WorkspaceTeamGraph`, `::AgentNode` | modifies | 762 lines. React Flow canvas. `AgentNode` renders three node kinds: ghost (deleted agent, `isGhost`), implicit System agent (the Verifier/Judge, `isImplicit`, non-interactive) and a normal member node (`role="button"`, `tabIndex=0`, Enter/Space opens the editor; Delegate…/Edit/Remove actions). Opening zoom: `teamFitViewOptions = { padding: 0.25, maxZoom: 1.1 }` with **no `minZoom`**, fed to `useZoomableCanvasOpeningFit` and `useZoomableCanvasPill` — the #2061 cause (issue cites lines 621–628; verified at 621–631 on `152a094e7`). `<ReactFlow minZoom={pill.min}>` (line 741). |
| `src/components/workspaces/team/teamGraphModel.ts::buildTeamGraphModel`, `layoutTeamGraphRows`, `teamGraphColumnsForWidth`, `roleLabel` | reads (not changed by #2063: founder Q6 A, 21 Dec 2026, the Mac layout already on release, commits de0347e69f25, 115eb894ab) | On release the layout is two groups in rows (`layoutTeamGraphRows`): the agents you chat with, then the Verifier (implicit System agents), on top; workers, then ghost nodes for deleted agents, below; inside each group an agent that delegates comes before the agents it delegates to. Node 220 × 92 px, 32 px between columns and between rows, 64 px between the two groups. `teamGraphColumnsForWidth` gives the column count for the canvas width (N columns when N × 220 + (N − 1) × 32 ≤ width, never fewer than one); `WorkspaceTeamGraph` places the nodes again when that count changes. It is used only by the Team graph (the Tasks graph has its own layout in `src/components/workspaces/graph/`). Node set = members ∪ edge endpoints; a member with no agent becomes a ghost node named by its id; every System agent is appended as an implicit node. Node subtitle is `roleLabel` (agent *type* humanised: "Main agent", "Subagent", "External CLI"), not the `Agent.role` label. In the default workspace the graph also shows Omnipus's own node (`docs/workspaces.md`: "in the default workspace it appears only in the Graph view"). |
| `src/components/workspaces/graph/GraphView.tsx::GRAPH_FIT_VIEW_OPTIONS` | reference (not changed) | Task graph: `{ padding: 0.25, maxZoom: 1.1, minZoom: 0.8 }` (line 77) — the floor #2061 reuses. The task graph also aligns its opening view at the top-left (`frameAtTop`) so the first card is whole when the floor makes the graph larger than the frame. |
| `src/lib/zoomable-view-canvas.ts::useZoomableCanvasOpeningFit`, `useZoomableCanvasPill` | calls (not changed) | The opening fit uses the caller's own `fitViewOptions` unmodified (so a `minZoom` there floors the opening view); the pill's Fit action overrides `minZoom` with the true fit, so Fit still shows the whole graph. |
| `src/components/ui/zoomable-view.tsx` | not changed | Shared ZoomPill/keyboard; CA: do not touch. |
| `src/components/workspaces/team/AddAgentPicker.tsx` | reads (not changed) | Its own search input is a plain text box with accessible name "Search agents" (role textbox). The new Team search uses the kit SearchField (`type="search"`, role searchbox) — see Ambiguity 9 and the regression table. |
| `src/store/ui.ts` `openEditAgentSlideOver(agentId, workspaceId?)` | calls | The existing editor opener; the editor is hosted once in the app shell (`AppShell.tsx` `<AgentProfile />`). |
| `src/lib/omnipus.ts::teamKindOf` | calls | `'conversation'` for `Agent.type` `core`/`Main`, `'worker'` for `Subagent`/`subagent_3p`, null for Omnipus and system agents (never listed). |
| `src/design-system/agent-identity.ts::ROLE_VOCABULARY` (re-exported by `src/lib/agentIdentity.ts`) | calls | Labels for the `Agent.role` slug (for example `writer` → "Writer", `analyst` → "Data analyst"), used for the new role text on the card and for search. |
| `src/components/panel-shell/panelWidth.ts` | reads | `PANEL_MIN_PX` 320; `PANEL_TAKEOVER_PX` 680 (below a 680 px row the panel takes the full row, phone). |

### Impact Assessment

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `TeamListView` | LOW (one host) | `WorkspaceTeamTab` | `TeamPanel` (docked + full screen) |
| `WorkspaceTeamTab` | LOW (one host) | `TeamPanel` | panel registry `src/components/panel-shell/registry.tsx` |
| `TeamGraphView` | LOW (one host) | `WorkspaceTeamTab` | `TeamPanel` |
| `WorkspaceTeamGraph` | LOW–MEDIUM (one host; 762 lines, keep under the 2,000-line warning) | `TeamGraphView` | `WorkspaceTeamTab` |
| `teamGraphModel.ts::layoutTeamGraphRows` (release, Mac layout; not modified by #2063 since founder Q6 A, 21 Dec 2026) | LOW (not modified; positions also set the Graph's Tab order, which `teamGraphModel.test.ts` checks) | `buildTeamGraphModel`, `WorkspaceTeamGraph` | `TeamGraphView`, `WorkspaceTeamTab` |
| Card test ids `team-card-<id>`, `team-card-actions-<id>` (kept) | MEDIUM — tests | 6 e2e specs + 1 fixture + 1 unit test reach a card **without opening a group**; with groups collapsed by default they fail until they open the group (see Regression Test Requirements). | — |

The MEDIUM row is not a product risk; it is the main test cost (see Size). `TeamPanel.tsx`, the shared zoom code and the task graph are not modified.

---

## Contract Changes

None. Every value the screen shows or filters on is already on the wire: `Agent.name`, `Agent.type`, `Agent.role`, `Agent.model`, `Agent.needs_model`, `Agent.degraded_reason` (`contracts/components/schemas/Agent.yaml`), `Workspace.core_team` and the workspace delegation graph. Search, Kind and dimming run in the browser over data already loaded. If the build finds a value it needs that the loaded data lacks, it stops and asks the Chief Architect before adding it (CA brief, Constraint 8).

## API and Data

No endpoint added or changed. Reads only, exactly as today: the agents list, the workspace record, the workspace delegation graph and the active workspaces list.

**Kind filter source (verified):** the Kind filter reads `Agent.type` from the existing agents list endpoint `GET /api/v1/agents` (`contracts/openapi.yaml` path `/agents`, operationId `listAgents`; client `src/lib/api/agents.ts::fetchAgents`, query key `['agents']`): `core`/`Main` = conversation agent, `Subagent`/`subagent_3p` = worker (`src/lib/omnipus.ts::teamKindOf`).

Search text, Kind choice and List group open/closed state are screen state only: not stored, not sent, not in the URL.

---

## User Stories & Acceptance Criteria

### User Story 1 — Open an agent's editor by clicking its card (Priority: P1)

A person looking at their team wants to change one agent. Today they must find the ⋯ menu and pick Edit. With this story, a click anywhere on the card body opens that agent's edit side panel (founder Q149).

**Why this priority**: founder ruling on a visual-audit finding (F37); the most frequent action on the screen.

**Independent Test**: render the list with one known agent, click the card body, the agent edit side panel is asked to open for that agent and this workspace.

**Acceptance Scenarios**:

1. **Given** a team with agent Mia, **When** the person clicks Mia's card body, **Then** the agent edit side panel opens for Mia in this workspace.
2. **Given** Mia's card has keyboard focus, **When** the person presses Enter, **Then** the edit side panel opens for Mia.
3. **Given** Mia's card, **When** the person clicks the ⋯ button, **Then** only the actions menu opens; the edit panel does not open.
4. **Given** a team member whose agent is not in the loaded agents list (unknown id), **When** the person clicks its card, **Then** nothing opens, and its ⋯ menu still offers Remove from this workspace.

### User Story 2 — Two collapsible groups with counts (Priority: P1)

A person with a larger team wants a short screen that tells them at a glance how many conversation agents and workers they have.

**Why this priority**: founder Q148 B; wireframe row 92 and R35/S-Q12 A.

**Independent Test**: render a team of 3 conversation agents and 2 workers; two group headers read "Agents you chat with 3" and "Workers 2", both collapsed.

**Acceptance Scenarios**:

1. **Given** a team with 3 conversation agents and 2 workers, **When** the List view opens, **Then** it shows two collapsed groups, "Agents you chat with" with count 3 and "Workers" with count 2, and no cards.
2. **Given** the collapsed "Workers" group, **When** the person activates its header, **Then** the group opens and shows the 2 worker cards.
3. **Given** a team with no workers, **When** the List view opens, **Then** only the "Agents you chat with" group is shown.
4. **Given** a team member with an unknown id, **When** the List view opens, **Then** it is counted in and listed under "Agents you chat with", as today.

### User Story 3 — Search the team (Priority: P1)

A person wants to find one agent by name or role without opening groups by hand.

**Why this priority**: founder Q148 B; wireframe problem 4 and H-Q8 A.

**Independent Test**: type part of a name; only matching cards show, their groups open, and the count line reads "1 of 5 agents matching “…”".

**Acceptance Scenarios**:

1. **Given** a team of 5 with groups collapsed, **When** the person types "mi" in "Search agents", **Then** only agents whose name or role label contains "mi" (ignoring case) are shown, every group that has a match opens, groups with no match are hidden, and the line "N of 5 agents matching “mi”" is shown.
2. **Given** search text "mi", **When** the person presses Escape in the field, **Then** the text clears, focus stays in the field and all 5 agents count again.
3. **Given** search text "mi", **When** the person activates the × in the field, **Then** the text clears and focus stays in the field.
4. **Given** search text "zzz" with no match, **When** the result is shown, **Then** the screen says "No agents match “zzz”" with "Clear filters", and shows no group headers.
5. **Given** search text that matches a member with an unknown id by its id, **When** the result is shown, **Then** that member's card is shown.

### User Story 4 — Filter by kind (Priority: P2)

A person wants to see only workers, or only the agents they chat with.

**Why this priority**: founder Q148 B; wireframe row 96. Lower than search because the two groups already separate the kinds.

**Independent Test**: choose Kind → Workers; only the Workers group remains, the count line reads "2 of 5 agents", "Clear filters" is shown.

**Acceptance Scenarios**:

1. **Given** a team of 3 conversation agents and 2 workers, **When** the person chooses "Workers" in the Kind filter, **Then** only the Workers group is shown, with count 2, and the count line reads "2 of 5 agents".
2. **Given** Kind "Workers" and search text "sc", **When** both apply, **Then** only workers whose name or role contains "sc" are shown.
3. **Given** a Kind choice or search text is active, **When** the person activates "Clear filters", **Then** the search text is empty, Kind is "All kinds", and focus moves to the search field.
4. **Given** a team with no workers, **When** the person chooses "Workers", **Then** the screen says "No workers on this team" with "Clear filters".

### User Story 5 — The list fits the panel it is in (Priority: P1)

A person works with the Team panel docked beside the chat, sometimes narrow, sometimes expanded to full screen, sometimes on a phone. Cards must never be cut off or overlap.

**Why this priority**: F19 (founder: fix).

**Independent Test**: render the list in containers of 320, 400, 720 and 1200 px; check column count, that long names and models wrap, and that no card or menu overflows.

**Acceptance Scenarios**:

1. **Given** the Team panel docked at 400 px on a 1440 px window, **When** the List view shows an open group, **Then** cards sit in one column.
2. **Given** an agent named with a 61-character word and a 120-character model id, **When** its card shows, **Then** the full name and the full model text are visible, wrapped over several lines, and the card is not wider than its column.
3. **Given** any card at any width from 320 px up, **When** its ⋯ menu opens, **Then** the menu is not wider than the card.
4. **Given** a 390 px wide phone, **When** the Team panel shows the list, **Then** there is no sideways page scroll and every control is at least 44 × 44 px.

### User Story 6 — Today's states and actions keep working (Priority: P1)

Loading, first-load error, stale refresh, empty team, Remove from this workspace and Delete everywhere behave as today (wireframe row 95 "Same").

**Independent Test**: the existing behaviours re-checked inside the new groups.

**Acceptance Scenarios**:

1. **Given** the agents list is loading, **When** the List view shows, **Then** placeholder cards show and no search field or groups show.
2. **Given** the first load failed, **When** the List view shows, **Then** "Could not load this team." with Retry shows, never the empty-team offer, and no search field.
3. **Given** a refresh failed with cached agents, **When** the List view shows, **Then** the "may be out of date" notice with Retry shows above the search row, and search and groups work on the cached agents.
4. **Given** a workspace with no members, **When** the List view shows, **Then** today's empty state shows ("No agents yet", Set up a team, Add agent) and no search row.
5. **Given** an open group, **When** the person uses ⋯ → Remove from this workspace and confirms, **Then** the removal runs exactly as today.

### User Story 7 — Search and Kind on the Graph: non-matching agents are dimmed (Priority: P1)

A person working on delegation lines in the Graph wants to find one agent, or see only the workers, without losing the rest of the picture. The same search field and Kind filter used for the List sit above the Graph; agents that do not match are shown faded, never removed, so the lines between agents stay readable and editable (founder Q2063-1 B; wireframe `teamGraph`/`tNode`).

**Why this priority**: founder answer Q2063-1 B, part of building the screen to the wireframe (Q148 B).

**Independent Test**: open the Graph for the 5-agent team, type "mi"; Mia's node is shown at full strength, the other four member nodes are faded, the Verifier node is not faded, the count line reads "1 of 5 agents matching “mi”" and nothing is saved.

**Acceptance Scenarios**:

1. **Given** the Graph of the 5-agent team with no filter, **When** the person types "mi" in "Search agents", **Then** Mia's node is shown at full strength, the other four member nodes are faded, no node is removed or moved, the delegation lines are unchanged, and the count line reads "1 of 5 agents matching “mi”".
2. **Given** the Graph with no filter, **When** the person chooses "Workers" in the Kind filter, **Then** the worker nodes are at full strength, the conversation-agent nodes are faded, and the count line reads "2 of 5 agents".
3. **Given** Kind "Workers" on the Graph, **When** the person types "sc", **Then** only Scout's node is at full strength.
4. **Given** the Graph, **When** the person types "zzz" (no match), **Then** every member node is faded, the graph stays on screen and editable, the count line reads "0 of 5 agents matching “zzz”" and "Clear filters" is shown; the List's "No agents match" message is not shown in its place.
5. **Given** search text or a Kind is active on the Graph, **When** the person activates "Clear filters", **Then** every node is back at full strength, the search is empty, Kind is "All kinds", and focus moves to the search field.
6. **Given** Jim's node is faded, **When** the person moves to it with Tab and presses Enter, **Then** the edit side panel opens for Jim, exactly as for a node that is not faded; its Delegate…, Edit and Remove actions and dragging work as today.
7. **Given** Jim's node is faded, **When** it has keyboard focus or the pointer is over it, **Then** it is shown at full strength until focus or the pointer leaves.
8. **Given** Jim's node is faded, **When** a screen reader reaches it, **Then** it hears Jim's name followed by "does not match the filters"; and after each change of search text or Kind it hears the count line.
9. **Given** any search text or Kind, **When** the Graph shows the Verifier node, **Then** the Verifier node is never faded and is not counted.
10. **Given** a deleted-agent node "ghost-1" on the Graph (a team member whose agent no longer exists), **When** the person types "ghost", **Then** that node is at full strength; **and when** Kind "Workers" is chosen instead, **Then** that node is faded (it is filed as an agent you chat with, as on the List).
11. **Given** the default workspace, whose Graph shows Omnipus's own node, **When** any search text or Kind is active, **Then** Omnipus's node is never faded and is not counted (it is not on the team list either).
12. **Given** the person's system asks for reduced motion, **When** a node changes between faded and full strength, **Then** the change is instant, with no animation.
13. **Given** the Graph with the search field focused, **When** the person types "0", "1", "+" or "-", **Then** the characters go into the field and the graph's zoom does not change.
14. **Given** the Graph, **When** the person types search text and changes the Kind, **Then** nothing is saved: the team and its delegation lines are unchanged, and the save indicator does not change.

### User Story 8 — One search and one Kind for both views (Priority: P1)

A person who has narrowed the team on the List and switches to the Graph (or back) expects the same narrowing there, not a fresh start (founder Q2063-1 B with the CA's "one piece of state in the parent that renders both views").

**Why this priority**: follows directly from Q2063-1 B; without it the two views disagree.

**Independent Test**: type "mi" on the List, switch to Graph: the field still reads "mi" and only Mia's node is at full strength; switch back: Mia's group is open.

**Acceptance Scenarios**:

1. **Given** search text "mi" on the List, **When** the person switches to Graph, **Then** the search field still reads "mi", Mia's node is at full strength and the other member nodes are faded.
2. **Given** Kind "Workers" chosen on the Graph, **When** the person switches to List, **Then** the Kind filter still reads "Workers", only the Workers group is shown, collapsed, and the count line reads "2 of 5 agents".
3. **Given** search text "mi" chosen on the Graph, **When** the person switches to List, **Then** the group holding Mia is open and shows only Mia's card.
4. **Given** search text "mi" on either view, **When** the person closes the Team panel and opens it again, **Then** the search is empty, Kind is "All kinds" and the List groups are collapsed.
5. **Given** the agents list is loading, failed on first load, or the team has no members, **When** either view shows, **Then** the search row is not shown.

### User Story 9 — Rider #2061: the Team graph opens at a readable zoom (Priority: P2)

A person opens the Graph in a docked panel or on a phone and wants to read the agents' names at once, with the picture arranged to the panel's width so little dragging is needed, as on the task graph (issue #2061, founder-approved 3 Dec with "layout wraps to the panel width"; wireframe: "The Team graph opens at a readable zoom (at least 80 %), like the task graph … To keep every node in view at 80 %, the layout wraps to the panel: the agents you chat with and the Verifier on top, workers below").

**Why this priority**: founder 3 Dec "fix" on F05; issue labelled P3-low, raised to P2 here because it rides this landing and its file is changed anyway.

**Independent Test**: open the Graph of a 10-agent team in a 400 px docked panel; the zoom control reads at least 80 %, the nodes are arranged in rows that fit the panel width (agents you chat with above workers), the top-left node is whole, and Fit still shows the whole graph.

**Acceptance Scenarios**:

1. **Given** a team whose graph is wider than a 400 px docked panel, **When** the person opens the Graph, **Then** the zoom control reads 80 % or more and the node names are readable.
2. **Given** a team whose whole graph fits in the panel at a zoom between 80 % and 110 %, **When** the person opens the Graph, **Then** it opens showing the whole graph, at no more than 110 %.
3. **Given** a team whose graph is larger than the panel at 80 %, **When** the Graph opens, **Then** the view starts at the top-left of the graph, so the first node is whole (as the task graph does; CA-5 resolved, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).
4. **Given** the Graph opened at 80 % with nodes below the view, **When** the person drags the empty canvas upwards, **Then** the view moves to show the other nodes, and the mini-map is shown while the graph is larger than the panel (as today).
5. **Given** the Graph opened at 80 % with nodes outside the view, **When** the person chooses Fit (zoom menu) or presses 0, **Then** the whole graph is shown, even when that needs less than 80 %.
6. **Given** a 390 px wide phone, **When** the person opens the Graph, **Then** the zoom control reads 80 % or more.
7. **Given** the Team panel at its narrowest (320 px), **When** the Graph shows its hint line, **Then** the whole hint text is visible, wrapped over lines, not cut off with "…".
8. **Given** the Tasks panel Graph view, **When** it opens, **Then** it opens exactly as before this change (its 80 % floor, top-left start and layout are unchanged).
9. **Given** a team of 10 agents (6 you chat with, 4 workers) in a 400 px docked panel, **When** the person opens the Graph, **Then** the nodes are arranged in rows that fit the panel width at the opening zoom, so no sideways dragging is needed to see every column; the agents you chat with, then the Verifier, are in the rows above the workers (deleted agents come after the workers); in each of the two groups an agent that delegates comes before the agents it delegates to; every delegation line still joins the same two agents. Every team, small or wide, is arranged this way (founder Q6 A, 21 Dec 2026: the Mac layout, commits de0347e69f25, 115eb894ab).

---

## UI Screens and States

| Screen / Component | Loading | Empty | Error | Partial | Success |
|---|---|---|---|---|---|
| Team panel → search row (shared by both views, below the unchanged header) | Not shown | Not shown | Not shown (agents list first-load error) | Shown; works on cached agents under the stale notice | SearchField "Search agents", Kind ▾ ("Kind" / chosen kind), count line "<n> of <total> agents[ matching “<text>”]", Clear filters while search text or a Kind is active |
| Team panel → List view | Today's 3 skeleton cards, `aria-busy` | Today's empty state | Today's error + Retry | Stale notice + Retry above the search row; list from cache | Two collapsible groups with counts, cards |
| List — no match (new) | — | — | — | — | Search text: "No agents match “<text>”" + "Try a shorter word, or another kind." + Clear filters. Kind only, nothing of that kind: "No workers on this team" / "No conversation agents on this team" + Clear filters |
| Agent card | — | — | Unknown id: kind "Unknown agent", not clickable, ⋯ offers Remove only | Model missing: "No model set" | Name + kind badge text; role · model (+ "needs a model"/"needs a provider" as today); other workspaces line; whole body opens the editor; ⋯ menu |
| Team panel → Graph view | Today's skeleton | Today's "No agents on this team yet" | Today's "Failed to load this workspace's delegation graph." + Retry | Today's stale / agents-failed / not-saved notices | Today's canvas; with an active filter, non-matching member nodes faded; Verifier and Omnipus nodes never faded; opens at ≥ 80 % (US-9); nodes arranged in rows that fit the panel width, agents you chat with above workers (founder Q6 A, 21 Dec 2026); hint line wraps |
| Graph — no match (new) | — | — | — | — | All member nodes faded; graph stays editable; count line "0 of <total> agents matching “<text>”" + Clear filters in the search row |

## User Journey

1. The person opens a workspace's Team panel (strip button "Team"); it opens on List (today).
2. They see the search row, the count line "5 of 5 agents" and two collapsed groups with counts (US-2 AS-1).
3. They type a name (US-3 AS-1) or pick a Kind (US-4 AS-1); matching groups open.
4. They click a card (US-1 AS-1); the shared agent editor opens beside the panel.
5. They switch to Graph: the same search still applies and non-matching agents are faded (US-8 AS-1); the graph opens at a readable zoom, arranged to the panel width (US-9 AS-1, AS-9).
6. They draw a delegation line between two agents, faded or not (US-7 AS-6).
7. They clear the search with Escape (US-3 AS-2) or Clear filters (US-4 AS-3, US-7 AS-5).

## Accessibility and Keyboard

- Tab order: header (unchanged) → search field → Kind filter → Clear filters (when shown) → the view: List: group 1 header → its cards (card button, then its ⋯ button) → group 2 header → its cards; Graph: today's order (graph toolbar, then nodes and their actions, zoom control). Faded nodes stay in the Tab order.
- Search field: kit SearchField, accessible name "Search agents"; × "Clear search" only while there is text; first Escape clears the text and keeps focus (H-Q8 A, already built into the kit). Typing in it never triggers graph zoom keys.
- Kind filter: kit FilterMenu in single mode, accessible name "Filter by kind"; options "All kinds", "Conversation agents", "Workers"; the trigger shows the chosen kind's name.
- Count line is a polite live region in both views, so a screen reader hears "2 of 5 agents matching “mi”" after typing.
- Group headers: kit ListGroup — a real button with `aria-expanded` and `aria-controls`; accessible name "<label> <count>".
- Card: the card body is one catalogued Button whose accessible name is "Open <name> in the agent editor" (distinct from the menu's "Edit <name>", which existing tests address). The ⋯ button is a sibling, never inside the card button (no button inside a button). Focus ring visible on both.
- Graph node, faded: same role, name and actions as today, plus the words "does not match the filters" read after the name. Shown at full strength while focused or hovered, so its text keeps full contrast whenever a person works with it. The fade itself carries no information that is not also in the count line and the node's spoken text.
- Reduced motion: no animation on fading; if a fade is animated for other users it lasts at most 150 ms.
- Zoom: the opening zoom change (US-9) is not announced (it is the starting state); today's announcements of zoom changes are unchanged.
- No hover-only control. Touch targets ≥ 44 × 44 px on a coarse pointer (kit parts already grow; the card button is far larger).
- Page zoom to 200 %: cards reflow to one column; nothing clipped; the search row wraps.

## Design-System Components

All from `design-system/catalog.json` (checked: entries exist with these public exports):

| Element | Catalogued component | Public export (catalog) |
|---|---|---|
| Groups with counts | `src/components/ui/list-group.tsx` (composite) | `ListGroup` (props: `label`, `count`, `expanded`, `onExpandedChange`, `defaultExpanded=false`) |
| Search row | `src/components/ui/search-field.tsx` (composite) | `SearchField` (`type="search"`), `SearchToolbar` |
| Kind filter | `src/components/ui/filter-menu.tsx` (composite) | `FilterMenu` (`mode: 'single'`, `clearLabel`) |
| Card, card body button, ⋯ | `Card`, `Button`, `IconButton`, `Popover` (today) | unchanged |
| Clear filters | `Button` variant link (as wireframe) | — |
| No-match state | today's empty-state pattern (no new component) | — |
| Graph node fade, zoom floor | app part (React Flow canvas, not in the kit) — a node style and a fit option | — |

No new component. H-Q17 (FilterMenu vs ghost Select for one-choice filters) is still open with the founder; the wireframe draws FilterMenu (its recommended A), which the kit supports in single mode, so this spec uses FilterMenu. Design-system ledger entries (`design-system/enforcement/ledger.json`, `design-system/surfaces.json`) changed in landing B: any new entry for this epic waits until landing B has landed, or goes to that file's owner (CA brief; no two writers).

## Security and User Promises

No tool access, approval, shell rule or focus-area package is touched. The search text is never sent anywhere. Filtering never changes the team or its delegation lines and never triggers a save. Product text follows the omnipus-voice skill (neutral voice, no "contact support").

---

## Behavioral Contract

Primary flows:
- When the Team panel shows a team with members (agents list loaded or cached), the system shows the search row and count line above whichever view is shown.
- When the List view opens with members, the system shows the non-empty groups, collapsed.
- When the search text changes to non-empty, the List shows only matching members and opens every group with a match; the Graph fades every member node that does not match.
- When a Kind is chosen, the List shows only members of that kind; the Graph fades member nodes of the other kind.
- When the person switches between List and Graph, the system keeps the search text and Kind.
- When a card body is activated, the system opens the agent edit side panel for that agent in this workspace.
- When the Graph opens, the system shows it at a zoom of at least 80 % and at most 110 %, starting at the top-left when the graph is larger than the panel.
- When the Graph opens, the system arranges the nodes in rows that fit the panel width at that zoom: agents you chat with and the Verifier above workers, an agent that delegates before the agents it delegates to, every line joining the same agents. When a resize of the panel changes how many columns fit, the system arranges the rows again for the new number (founder Q6 A, 21 Dec 2026).

Error flows:
- When the agents list is loading or failed on first load, the system shows today's placeholder or error state and no search row.
- When a refresh fails with cached data, the system keeps search, Kind, groups and fading working on the cached data under today's stale notice.

Boundary conditions:
- When no member matches, the List shows the no-match state and no group headers; the Graph fades every member node and stays editable.
- When a member's agent is unknown, the system lists it under "Agents you chat with", lets search match its id, does not open the editor for it from the List, and treats its Graph node by the same rule.
- When a node is not a team-list member (the Verifier, Omnipus's own node), the system never fades it and never counts it.
- When search text or Kind changes, the system saves nothing.

## Edge Cases

- Search text of only spaces: treated as empty (no filtering, no fading, no "matching" text).
- Search text that is a full name with different case ("MIA"): matches Mia.
- Search with leading/trailing spaces ("  mia "): trimmed, matches Mia.
- The person collapses a group while a search is active: it stays collapsed until the search text changes again.
- The person clears the search on the List: groups keep their current open/closed state (they do not snap shut under the person's eyes).
- A member is removed while a search is active: counts and the count line update; if it was the last match, the List shows the no-match state and the Graph fades all member nodes.
- The agents list refreshes while the person types: the text and Kind stay; results update.
- **Switching views**: search text and Kind are kept in both directions (one shared value for the panel). The List's group open/closed state belongs to the List only: on returning to List, groups with a match are open while search text is non-empty, and all groups start collapsed otherwise. Closing the Team panel, leaving the workspace or reloading the page resets search, Kind and groups (nothing is stored).
- A member added on the Graph that is not saved yet: it is faded or not by the same rule, and it is counted once it is on the team (after its autosave), as the List counts members.
- Dragging a faded node, or drawing a line to or from it: works as today; the node stays faded.
- The Graph's own first-load error ("Failed to load this workspace's delegation graph."): the search row stays shown if the agents list loaded (it has nothing to fade); Retry works as today.
- A team of 1 agent: one group with count 1; on the Graph, one member node.
- A very large team (200 members): search updates within one frame budget (see Performance Bounds).
- Busy (a membership write runs): ⋯ menus are disabled as today; the card body still opens the editor (opening the editor writes nothing).
- A graph that fits at a zoom above 110 % (one or two agents in a full-screen panel): opens at 110 %, as today.
- A graph that is larger than the panel at 80 %: opens at 80 %, top-left; Fit, the minus button, wheel and pinch can still zoom out to the whole graph (today's dynamic floor).
- Layout and panel resizing (founder Q6 A, 21 Dec 2026; Mac layout, commits de0347e69f25, 115eb894ab): the rows are arranged for the panel width when the Graph opens and when the team changes. When the panel is resized so that a different number of columns fits, the nodes are arranged again into that many columns; a resize that keeps the number of columns moves nothing. Positions the person dragged are kept (as today). The opening view (zoom and top-left start) is set once, when the Graph opens; a later resize does not reset the zoom. See Ambiguity 15.
- Layout wrap at the narrowest panel (320 px): one node per row; the picture fits the width and grows downwards.

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not add a server search, a new endpoint or a new field (CA brief; no contract).
- The system must not change the Team header row or the Add agent control in this epic (founder Q2063-2 A: keep the current header; the gold Add agent button waits for H-Q14).
- The system must not hide, remove or move a Graph node, or change a delegation line, because of search or Kind; it only fades nodes (wireframe; the graph is an editor).
- The system must not save, autosave or send anything because search text or Kind changed (filtering is a view, not an edit).
- The system must not keep two separate search or Kind values for the List and the Graph (one shared value; CA simplest path 2).
- The system must not store search, Kind or group state in the URL, local storage, a store or the server (CA: no new store, URL parameter or saved setting).
- The system must not change the shared zoom control (`zoomable-view.tsx`) or the task graph's opening behaviour or layout (CA simplest path 1; CA-4: the wrap stays in `teamGraphModel.ts`).
- The system must not hide an unknown-id member under the default view (CA trap; TeamListView.tsx unknown-id rule).
- The system must not show two empty closed groups for a search with no match (CA trap).
- The system must not size columns by the window width (CA trap; F19).
- The system must not put a button inside the card button.
- The system must not say "contact support" anywhere.

### Machine-Verifiable Constraints

**Columns (container = the list's own width, not the window)**: < 560 px → 1 column; 560–899 px → 2 columns; ≥ 900 px → 3 columns.

**Overflow**: at container widths 320, 390, 400, 720, 1200 px, no card's scroll width exceeds its client width, the list has no horizontal scrollbar, and an open ⋯ menu's width ≤ its card's width.

**Graph fade**: a faded node renders with computed opacity between 0.30 and 0.50 (wireframe 0.35); a matching node, any node with no active filter, the Verifier node and Omnipus's node render at opacity 1; a faded node that has focus or hover renders at opacity 1.

**Opening zoom (#2061)**: after the Graph's opening fit, the zoom value z satisfies 0.8 ≤ z ≤ 1.1 for every team size and panel width from 320 px (the zoom control shows 80 %–110 %). Fit afterwards may give z < 0.8. The interactive range stays 25 %–400 % with today's dynamic floor.

**Layout (#2061; founder Q6 A, 21 Dec 2026; Mac layout, commits de0347e69f25, 115eb894ab)**: for a canvas W px wide, the number of node columns N is the largest N ≥ 1 with N × 220 + (N − 1) × 32 ≤ W (1 column below 472 px, 2 from 472 px, 3 from 724 px, 4 at 1200 px; these steps are the release tests' rows); no row holds more than N nodes; nodes in one row do not overlap; the top edge of every conversation-agent node and of the Verifier is above the top edge of every worker node; inside each of the two groups an agent that delegates is placed before (in reading order: by row, then by column) the agents it delegates to, unless they delegate to each other in a loop; the set of lines (from, to) is unchanged. This holds for every team, whether or not it would fit in one row. When W changes so that N changes, the nodes are placed again for the new N; positions the person dragged are kept.

**No save on filter**: typing search text and changing Kind on either view sends zero requests to the workspace update and delegation endpoints.

**Performance Bounds**: with 200 members, a keystroke in the search field updates the shown cards (List) or the faded nodes (Graph) in ≤ 50 ms (checked in the browser hands-on with performance marks; unit level only asserts correctness).

**Scope Boundaries**: matching covers name, role label and (for unknown/deleted members) id; it MUST NOT match model, kind label, the Graph node's type subtitle or workspace names (wireframe: "name and role").

## Integration Boundaries

### Agent editor (app shell)

- **Data in / out**: agent id and workspace id out; nothing back.
- **Contract**: in-app store action `openEditAgentSlideOver(agentId, workspaceId)`; no wire format.
- **On failure**: the editor shows its own load error (unchanged).
- **Development**: real store in unit tests (spy on the action, as `-wu11-agent-profile-reachable.test.tsx` does); real app in hands-on.

### Agents list, workspace record and delegation graph

- **Data in / out**: in only, from the queries `WorkspaceTeamTab` and `TeamGraphView` already run (`GET /api/v1/agents`, the workspace record, the workspace delegation graph).
- **Contract**: `Agent.yaml`, `Workspace` schema, delegation schema (unchanged).
- **On failure**: today's loading/error/stale states.
- **Development**: fixtures in unit tests; real gateway in hands-on.

---

## Ambiguity Warnings

| # | What's Ambiguous | Likely Agent Assumption | Question to Resolve |
|---|---|---|---|
| 1 | Search and Kind on the Graph view | — | **Resolved**: founder Q2063-1 B (17 Dec 10:18:59Z): both views, non-matches dimmed |
| 2 | Header: wireframe drops "Team & delegation" and has one gold "Add agent" | — | **Resolved**: founder Q2063-2 A: keep today's header; gold Add agent out of scope |
| 3 | The CA map names TeamPanel.tsx as the probable parent; the code shows WorkspaceTeamTab.tsx renders both views | Put the shared state in WorkspaceTeamTab.tsx; TeamPanel.tsx unchanged | **Resolved** (CA-1: WorkspaceTeamTab.tsx, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 4 | Unknown-id member (List) / deleted-agent node (Graph) under Kind "Workers" | Hidden on the List, faded on the Graph (it is filed as a conversation agent) | **Resolved** (CA-2 accepted, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 5 | Empty-state wording: wireframe §6 says "No agents on this team yet" and no repeated Add agent; wireframe row 95 says "Same" as today | Keep today's text (row 95; it is also what `docs/workspaces.md` describes) | Default taken; grill may challenge |
| 6 | Kind-only no-match texts "No workers on this team" / "No conversation agents on this team" are new (the wireframe only draws the search case) | Use these texts | Grill / voice review |
| 7 | Card accessible name "Open <name> in the agent editor"; faded node suffix "does not match the filters" | — | Grill / voice review |
| 8 | Whether a Kind pick (without search) opens the remaining group | Not opened, as the wireframe draws | Default taken (wireframe) |
| 9 | The Team search and the Add agent picker's search both read "Search agents" (wireframe uses that name for both) | Keep the wireframe name; the kit field is a searchbox, the picker's is a textbox, so tests that find the picker by role stay unique | Default taken; voice review may rename the Team search |
| 10 | The wireframe draws the count line and Clear filters only in the List; this spec shows them in the shared search row on both views | Show in both: on the Graph, a screen-reader user otherwise gets no result of a search, and the no-match Graph needs a Clear filters | **Resolved** (warning 10 accepted, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 11 | Verifier and Omnipus's own node under a filter | Never faded, never counted (wireframe never fades the Verifier; neither is on the team list) | **Resolved** (CA-3 accepted, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 12 | #2061 "layout wraps to the panel width" (issue and wireframe) vs the CA's simplest path (floor only, rest reached by dragging) | — | **Resolved** (CA-4: keep the wrap; the founder approved #2061 with it on 3 Dec; change stays in `teamGraphModel.ts`, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709): US-9 AS-9, FR-035 |
| 13 | Opening position at the 80 % floor: centred (fit default) or top-left (task graph) | Top-left, as the task graph | **Resolved** (CA-5 accepted, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 14 | Where the faded node's full strength on hover/focus comes from (not in the wireframe) | Added for text contrast while a person works with the node (WCAG 1.4.3 applies to active controls) | Accepted by the CA spec check ("justified by text contrast", https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709) |
| 15 | Layout when the panel is resized after the Graph opened (not in the issue or the wireframe) | The Mac layout on release: arranged again whenever the number of columns that fit changes; dragged positions kept; the opening zoom is not reset | **Resolved** by founder Q6 A, 21 Dec 2026 (keep the Mac layout, commits de0347e69f25, 115eb894ab); replaces the earlier default "no re-arrangement on resize" |
| 16 | Mac-layout values that no release test pins: the 32 px gap between rows, the 64 px gap between the two groups, the 16 px inset of the opening view from the canvas's top-left, and whether a re-arrangement after a resize should be animated or announced | Release code values (32, 64 and 16 px; no animation, no announcement); this spec sets no oracle for them | Open for the CA (founder Q6 A, 21 Dec 2026): may these stay without an oracle, or which oracle do they need? |

---

## BDD Scenarios

### Feature: Team list screen built to the wireframe

#### Scenario: Card click opens the editor
**Traces to**: User Story 1, Acceptance Scenario 1
**Category**: Happy Path
- **Given** workspace "sales" whose team holds Mia and the Conversation group is open
- **When** the person clicks Mia's card body
- **Then** the agent editor opener is called once with ("mia", "sales")

#### Scenario: Enter on a focused card opens the editor
**Traces to**: User Story 1, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** Mia's card button has focus
- **When** the person presses Enter
- **Then** the editor opener is called once with ("mia", "sales")

#### Scenario: The ⋯ button does not open the editor
**Traces to**: User Story 1, Acceptance Scenario 3
**Category**: Edge Case
- **Given** Mia's card is shown
- **When** the person clicks "Actions for Mia"
- **Then** the actions menu is open and the editor opener was not called

#### Scenario: Unknown member card is not clickable but removable
**Traces to**: User Story 1, Acceptance Scenario 4
**Category**: Edge Case
- **Given** the team holds id "ghost-1" that is not in the agents list, its group open
- **When** the person activates its card
- **Then** the editor opener was not called, and its ⋯ menu offers "Remove from this workspace"

#### Scenario: Groups start collapsed with counts
**Traces to**: User Story 2, Acceptance Scenario 1
**Category**: Happy Path
- **Given** a team of 3 conversation agents and 2 workers
- **When** the List view opens
- **Then** buttons "Agents you chat with 3" and "Workers 2" show with `aria-expanded="false"` and no card is in the document

#### Scenario: Opening a group shows its cards
**Traces to**: User Story 2, Acceptance Scenario 2
**Category**: Happy Path
- **Given** the collapsed "Workers 2" group
- **When** the person activates its header
- **Then** exactly the 2 worker cards show

#### Scenario: Empty kind group is not shown
**Traces to**: User Story 2, Acceptance Scenario 3
**Category**: Edge Case
- **Given** a team of 2 conversation agents and no workers
- **When** the List view opens
- **Then** only the "Agents you chat with 2" group shows

#### Scenario: Unknown member counted under Agents you chat with
**Traces to**: User Story 2, Acceptance Scenario 4
**Category**: Edge Case
- **Given** a team of Mia, Jim and unknown id "ghost-1"
- **When** the List view opens
- **Then** the group reads "Agents you chat with 3"

#### Scenario: Search filters and opens matching groups
**Traces to**: User Story 3, Acceptance Scenario 1
**Category**: Happy Path
- **Given** the 5-agent team of Dataset A, groups collapsed
- **When** the person types "mi"
- **Then** only Mia's card shows, its group is open, the Workers group is not shown, and the count line reads "1 of 5 agents matching “mi”"

#### Scenario: Escape clears the search
**Traces to**: User Story 3, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** search text "mi"
- **When** the person presses Escape in the search field
- **Then** the field is empty, it still has focus, and the count line reads "5 of 5 agents"

#### Scenario: The × clears the search
**Traces to**: User Story 3, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** search text "mi"
- **When** the person activates "Clear search"
- **Then** the field is empty and has focus

#### Scenario: Search with no match
**Traces to**: User Story 3, Acceptance Scenario 4
**Category**: Error Path
- **Given** the 5-agent team
- **When** the person types "zzz"
- **Then** "No agents match “zzz”" and a "Clear filters" button show, and no group header shows

#### Scenario: Search matches an unknown member by id
**Traces to**: User Story 3, Acceptance Scenario 5
**Category**: Edge Case
- **Given** a team holding unknown id "ghost-1"
- **When** the person types "ghost"
- **Then** the "ghost-1" card shows

#### Scenario: Kind filter shows only workers
**Traces to**: User Story 4, Acceptance Scenario 1
**Category**: Happy Path
- **Given** the 5-agent team
- **When** the person chooses "Workers" in "Filter by kind"
- **Then** only the "Workers 2" group shows and the count line reads "2 of 5 agents"

#### Scenario: Kind and search combine
**Traces to**: User Story 4, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** Kind "Workers"
- **When** the person types "sc"
- **Then** only Scout's card shows

#### Scenario: Clear filters resets both and focuses search
**Traces to**: User Story 4, Acceptance Scenario 3
**Category**: Happy Path
- **Given** Kind "Workers" and search text "sc"
- **When** the person activates "Clear filters"
- **Then** the search is empty, the Kind trigger reads "Kind", the count line reads "5 of 5 agents", and the search field has focus

#### Scenario: Kind with nothing of that kind
**Traces to**: User Story 4, Acceptance Scenario 4
**Category**: Error Path
- **Given** a team with no workers
- **When** the person chooses "Workers"
- **Then** "No workers on this team" and "Clear filters" show

#### Scenario: Docked panel on a wide window has one column
**Traces to**: User Story 5, Acceptance Scenario 1
**Category**: Happy Path
- **Given** a 1440 px window with the Team panel docked at 400 px and a group open
- **When** the cards render
- **Then** all cards share one left edge (one column)

#### Scenario: Long name and model wrap
**Traces to**: User Story 5, Acceptance Scenario 2
**Category**: Edge Case
- **Given** an agent from Dataset C row 3
- **When** its card renders at 320 px
- **Then** the whole name and the whole model text are in the visible text, no "…" is added, and the card's scroll width equals its client width

#### Scenario: Menu not wider than its card
**Traces to**: User Story 5, Acceptance Scenario 3
**Category**: Edge Case
- **Given** a card at 320 px container width
- **When** its ⋯ menu opens
- **Then** the menu's width is at most the card's width

#### Scenario: Phone width
**Traces to**: User Story 5, Acceptance Scenario 4
**Category**: Edge Case
- **Given** a 390 px wide touch screen with the Team panel open on List and a group open
- **When** the page is measured
- **Then** the document has no horizontal scroll and every control in the panel is at least 44 × 44 px

#### Scenario: Loading shows placeholders, no search
**Traces to**: User Story 6, Acceptance Scenario 1
**Category**: Alternate Path
- **Given** the agents list is pending
- **When** the List view renders
- **Then** placeholder cards show and there is no "Search agents" field

#### Scenario: First-load error, no search
**Traces to**: User Story 6, Acceptance Scenario 2
**Category**: Error Path
- **Given** the agents list failed and nothing is cached
- **When** the List view renders
- **Then** "Could not load this team." and Retry show; no empty-team offer and no search field

#### Scenario: Stale data stays searchable
**Traces to**: User Story 6, Acceptance Scenario 3
**Category**: Error Path
- **Given** a refresh failed with cached agents
- **When** the person types "mi"
- **Then** the stale notice still shows above the search row and Mia's card shows

#### Scenario: Empty team unchanged
**Traces to**: User Story 6, Acceptance Scenario 4
**Category**: Alternate Path
- **Given** a workspace with no members
- **When** the List view renders
- **Then** "No agents yet", "Set up a team" and the Add agent control show, and no search field

#### Scenario: Remove still works inside a group
**Traces to**: User Story 6, Acceptance Scenario 5
**Category**: Happy Path
- **Given** the Conversation group open
- **When** the person uses "Actions for Jim" → "Remove from this workspace" → "Remove"
- **Then** the remove callback is called once with ("jim", "Jim")

#### Scenario: Graph search fades non-matching nodes
**Traces to**: User Story 7, Acceptance Scenario 1
**Category**: Happy Path
- **Given** the Graph of the Dataset A team (with the Verifier node) and no filter
- **When** the person types "mi" in "Search agents"
- **Then** Mia's node has opacity 1; Jim's, Ada's, Ops's and Scout's nodes have opacity between 0.30 and 0.50; all 6 nodes and all lines are still rendered at their positions; the count line reads "1 of 5 agents matching “mi”"

#### Scenario: Graph Kind fades the other kind
**Traces to**: User Story 7, Acceptance Scenario 2
**Category**: Happy Path
- **Given** the Graph of the Dataset A team and no filter
- **When** the person chooses "Workers" in "Filter by kind"
- **Then** Ops's and Scout's nodes have opacity 1, Mia's, Jim's and Ada's are faded, and the count line reads "2 of 5 agents"

#### Scenario: Graph Kind and search combine
**Traces to**: User Story 7, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** Kind "Workers" on the Graph
- **When** the person types "sc"
- **Then** only Scout's member node has opacity 1

#### Scenario: Graph with no match stays editable
**Traces to**: User Story 7, Acceptance Scenario 4
**Category**: Error Path
- **Given** the Graph of the Dataset A team
- **When** the person types "zzz"
- **Then** all 5 member nodes are faded, the canvas and its zoom control are still shown, the count line reads "0 of 5 agents matching “zzz”", "Clear filters" shows, and "No agents match" is not in the document

#### Scenario: Clear filters on the Graph restores every node
**Traces to**: User Story 7, Acceptance Scenario 5
**Category**: Happy Path
- **Given** Kind "Workers" and search text "sc" on the Graph
- **When** the person activates "Clear filters"
- **Then** every node has opacity 1, the search is empty, the Kind trigger reads "Kind", and the search field has focus

#### Scenario: A faded node stays operable by keyboard
**Traces to**: User Story 7, Acceptance Scenario 6
**Category**: Edge Case
- **Given** search text "mi" on the Graph, so Jim's node is faded
- **When** the person focuses Jim's node and presses Enter
- **Then** the editor opener is called once with ("jim", "sales")

#### Scenario: A faded node shows at full strength while focused
**Traces to**: User Story 7, Acceptance Scenario 7
**Category**: Edge Case
- **Given** Jim's node is faded
- **When** Jim's node receives keyboard focus
- **Then** its opacity is 1 while it has focus, and faded again after focus moves away

#### Scenario: A faded node tells the screen reader it does not match
**Traces to**: User Story 7, Acceptance Scenario 8
**Category**: Edge Case
- **Given** search text "mi" on the Graph
- **When** the accessible name or description of Jim's node is read
- **Then** it contains "Jim" and "does not match the filters", and Mia's node does not contain "does not match the filters"

#### Scenario: The Verifier node is never faded
**Traces to**: User Story 7, Acceptance Scenario 9
**Category**: Edge Case
- **Given** the Graph showing the Verifier node
- **When** the person types "zzz"
- **Then** the Verifier node has opacity 1 and the count line total is 5, not 6

#### Scenario: A deleted-agent node follows the unknown-member rule
**Traces to**: User Story 7, Acceptance Scenario 10
**Category**: Edge Case
- **Given** the Graph holding deleted-agent node "ghost-1"
- **When** the person types "ghost"
- **Then** the "ghost-1" node has opacity 1 and every other member node is faded

#### Scenario: Omnipus's own node is never faded
**Traces to**: User Story 7, Acceptance Scenario 11
**Category**: Edge Case
- **Given** the default workspace's Graph showing Omnipus's node
- **When** the person chooses "Workers"
- **Then** Omnipus's node has opacity 1 and is not counted in the count line

#### Scenario: Fading is instant under reduced motion
**Traces to**: User Story 7, Acceptance Scenario 12
**Category**: Edge Case
- **Given** the browser reports `prefers-reduced-motion: reduce`
- **When** the person types "mi" on the Graph
- **Then** Jim's node has no opacity transition (computed transition duration for opacity is 0 s) (property none; duration value ignored)

#### Scenario: Typing zoom keys in the search field does not zoom
**Traces to**: User Story 7, Acceptance Scenario 13
**Category**: Edge Case
- **Given** the Graph with the zoom control reading a value Z, and the search field focused
- **When** the person types "0"
- **Then** the field contains "0" and the zoom control still reads Z

#### Scenario: Filtering saves nothing
**Traces to**: User Story 7, Acceptance Scenario 14
**Category**: Edge Case
- **Given** the Graph with all changes saved
- **When** the person types "mi"
- **Then** no workspace update or delegation request is sent and the save indicator still shows its saved state

#### Scenario: Search carries from List to Graph
**Traces to**: User Story 8, Acceptance Scenario 1
**Category**: Happy Path
- **Given** search text "mi" on the List
- **When** the person switches to Graph
- **Then** the search field reads "mi", Mia's node has opacity 1 and the other member nodes are faded

#### Scenario: Kind carries from Graph to List
**Traces to**: User Story 8, Acceptance Scenario 2
**Category**: Happy Path
- **Given** Kind "Workers" chosen on the Graph
- **When** the person switches to List
- **Then** the Kind trigger reads "Workers", only the "Workers 2" group shows with `aria-expanded="false"`, and the count line reads "2 of 5 agents"

#### Scenario: Returning to List with search text opens the matching group
**Traces to**: User Story 8, Acceptance Scenario 3
**Category**: Alternate Path
- **Given** search text "mi" typed on the Graph
- **When** the person switches to List
- **Then** the "Agents you chat with 1" group is open and shows only Mia's card

#### Scenario: Reopening the panel starts with empty filters
**Traces to**: User Story 8, Acceptance Scenario 4
**Category**: Edge Case
- **Given** search text "mi" and Kind "Workers"
- **When** the person closes the Team panel and opens it again
- **Then** the search field is empty, the Kind trigger reads "Kind", and both groups are collapsed

#### Scenario: No search row while the team cannot be shown, on either view
**Traces to**: User Story 8, Acceptance Scenario 5
**Category**: Error Path
- **Given** the agents list failed on first load
- **When** the person switches from List to Graph
- **Then** there is no "Search agents" search field on either view

#### Scenario: A wide team opens at 80 % or more in a docked panel
**Traces to**: User Story 9, Acceptance Scenario 1
**Category**: Happy Path
- **Given** Dataset E row 1 (a team graph wider than a 400 px docked panel)
- **When** the Graph opens
- **Then** the zoom control reads at least 80 %

#### Scenario: A small team opens fitted, at most 110 %
**Traces to**: User Story 9, Acceptance Scenario 2
**Category**: Alternate Path
- **Given** Dataset E row 2 (2 agents in a 1200 px full-screen panel)
- **When** the Graph opens
- **Then** every node is inside the view and the zoom control reads at most 110 %

#### Scenario: The opening view starts at the top-left
**Traces to**: User Story 9, Acceptance Scenario 3
**Category**: Edge Case
- **Given** Dataset E row 1
- **When** the Graph opens
- **Then** the top-left node's whole box is inside the canvas frame

#### Scenario: Dragging the canvas reaches the other nodes
**Traces to**: User Story 9, Acceptance Scenario 4
**Category**: Alternate Path
- **Given** Dataset E row 1 opened at 80 % with nodes below the view
- **When** the person drags the empty canvas upwards
- **Then** a node that was below the view is now inside it, and the mini-map is shown

#### Scenario: Fit shows the whole graph below 80 %
**Traces to**: User Story 9, Acceptance Scenario 5
**Category**: Alternate Path
- **Given** Dataset E row 1 opened at 80 %
- **When** the person chooses Fit in the zoom menu
- **Then** every node is inside the view and the zoom control may read below 80 %

#### Scenario: Phone opens at 80 % or more
**Traces to**: User Story 9, Acceptance Scenario 6
**Category**: Edge Case
- **Given** Dataset E row 3 (390 px phone with touch)
- **When** the Graph opens
- **Then** the zoom control reads at least 80 %

#### Scenario: The hint line wraps at the narrowest panel
**Traces to**: User Story 9, Acceptance Scenario 7
**Category**: Edge Case
- **Given** Dataset E row 5 (panel 320 px)
- **When** the Graph toolbar renders
- **Then** the hint line's scroll width equals its client width and its whole text is visible

#### Scenario: The task graph opens as before
**Traces to**: User Story 9, Acceptance Scenario 8
**Category**: Alternate Path
- **Given** Dataset E row 6 (the Tasks graph with 50 tasks)
- **When** it opens
- **Then** its zoom is at least 80 %, its top-left card is whole and its card positions equal those before this change

#### Scenario: A wide team is arranged in rows that fit the panel width
**Traces to**: User Story 9, Acceptance Scenario 9
**Category**: Happy Path
- **Given** Dataset E row 7 (10 agents: 6 you chat with, 4 workers, the Verifier; panel docked at 400 px on a 1440 px window)
- **When** the Graph opens
- **Then** the picture's rendered width is at most the canvas width, every conversation-agent node's top edge is above every worker node's top edge, and every delegation line joins the same two agents as in the delegation data

---

## Test-Driven Development Plan

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit (vitest + Testing Library) | `TeamListView` with fixtures; `WorkspaceTeamGraph` with fixtures; `WorkspaceTeamTab` for the shared state across views | US-1 to US-4, US-6, US-7, US-8; matching rules; counts; focus; no save on filter |
| Browser (Playwright, targeted spec) | Team panel at 320/390/400/720/1200 px, docked and full screen, both views | US-5 widths, overflow, menu width, 44 px targets; US-7 fade opacity and reduced motion; US-9 real opening zoom, top-left, drag, Fit, hint wrap |
| Hands-on (Fly `uat-teamb-2063`) | Real app, real agents | Rows H1–H11 below |

### Hands-on UAT rows (written at spec time)

| Row | Acceptance criterion | Steps | Expected result | Affected area | Validator critical path | Automation candidate |
|---|---|---|---|---|---|---|
| H1 | US-2 AS-1/2 | Open a workspace with ≥ 2 chat agents and ≥ 1 worker; open Team | Two collapsed groups with correct counts; opening one shows its cards | List groups | Re-count members against Settings → agents | Yes |
| H2 | US-3 AS-1/2/4 | Type part of a name; Escape; type "zzz" | Matches only; groups open; Escape clears; no-match text + Clear filters | Search | Same three inputs | Yes |
| H3 | US-4 AS-1/3 | Kind → Workers; Clear filters | Only Workers; reset and focus in search | Kind filter | Same | Yes |
| H4 | US-1 AS-1/2/3 | Click a card; close; Tab to a card, Enter; click ⋯ | Editor opens for that agent; ⋯ opens only the menu | Card click | Check the editor title names the clicked agent | Yes |
| H5 | US-5 AS-1/2/3 | Docked panel at its narrowest on a wide window; agent with a long name; open ⋯ | One column; full name wraps; menu inside card width | Layout | Screenshot at 1440 window | Yes |
| H6 | US-5 AS-4 | Phone 390 px (device emulation with touch) | No sideways scroll; targets ≥ 44 px | Layout, phone | Same | Yes |
| H7 | US-6 AS-3/5 | Stop the gateway briefly to force a stale refresh, then search; restart; Remove an agent | Stale notice + working search; Remove works | States, actions | Same | No — needs gateway control |
| H8 | US-7 AS-1/2/4/5/9, US-8 AS-1/2/3 | On List type a name; switch to Graph; pick Kind → Workers; type "zzz"; Clear filters; switch back to List | Graph keeps the search; non-matches faded, Verifier not faded; no-match fades all and graph stays; Clear restores; List shows the matching group open | Graph filter, shared state | Same, plus check that no line or node moved (screenshot before/after) | Yes |
| H9 | US-7 AS-6/7/8/14 | With a search active on Graph: Tab to a faded node, Enter; Delegate… from a faded node; screen reader (VoiceOver or NVDA) on a faded node; watch the save indicator while typing | Editor opens; delegation works; reader says "does not match the filters"; node full strength while focused; no save while typing | Graph a11y, no save | Same; validator checks network log shows no save request while typing | Partly (screen-reader part: no) |
| H10 | US-9 AS-1/3/4/5/6/7/9 | Docked panel at its narrowest on a 1440 window, team of ≥ 10 agents with lines; open Graph; drag; Fit; then phone 390 px | Opens ≥ 80 % with names readable, arranged in rows that fit the panel (agents you chat with above workers, no sideways drag needed), top-left node whole; drag reaches the rest; Fit shows all; phone ≥ 80 %; hint line wraps | Graph zoom (#2061) | Read the zoom percent from the control; screenshot | Yes |
| H11 | US-7 AS-12, US-9 AS-8 | Emulate reduced motion, type on Graph; open the Tasks graph | Fade instant; Tasks graph opens as before | Motion, regression | Same | Yes |

Each report has the section "Does it make sense to a person?" (TEAM-RULES). Hands-on uses the usual real model (standing rule 6: DeepSeek via OpenRouter); the app needs a working model only so agents exist; no chat is sent, so the model cost is expected to be about $0, reported in the evidence file.

### Test Implementation Order

| Order | Test Name | Level | Traces to BDD Scenario | Description |
|---|---|---|---|---|
| 1 | TeamList groups start collapsed with counts (placeholder) | Unit | Groups start collapsed with counts; Opening a group shows its cards; Empty kind group is not shown; Unknown member counted | Group headers, counts, `aria-expanded` |
| 2 | TeamList search filters and opens groups (placeholder) | Unit | Search filters and opens matching groups; Search with no match; Search matches an unknown member by id; Dataset A/B | Matching rules |
| 3 | TeamList search Escape and × (placeholder) | Unit | Escape clears; × clears | Focus kept |
| 4 | TeamList kind filter (placeholder) | Unit | Kind filter shows only workers; Kind and search combine; Clear filters; Kind with nothing of that kind | Kind and reset |
| 5 | TeamList card click (placeholder) | Unit | Card click; Enter; ⋯ does not open; Unknown member | Editor opener spy |
| 6 | TeamList states unchanged (placeholder) | Unit | Loading; First-load error; Stale stays searchable; Empty team; Remove inside a group | Regression |
| 7 | Team list widths (placeholder) | Browser | Docked one column; Long name wraps; Menu width; Phone width; Dataset C | Container sizing |
| 8 | Team graph fades non-matching nodes (placeholder) | Unit | Graph search fades non-matching nodes; Graph Kind fades the other kind; Graph Kind and search combine; Graph with no match stays editable; Verifier never faded; Deleted-agent node; Omnipus's node; Dataset D | Fade rule per node kind |
| 9 | Team graph faded node accessibility (placeholder) | Unit | A faded node stays operable by keyboard; A faded node shows at full strength while focused; A faded node tells the screen reader | Operable, spoken, focus strength |
| 10 | Team filter shared across views (placeholder) | Unit | Search carries from List to Graph; Kind carries from Graph to List; Returning to List opens the matching group; Reopening starts empty; No search row on either view; Clear filters on the Graph; Typing zoom keys does not zoom; Filtering saves nothing | Shared state in the parent; no save |
| 11 | Team graph opening zoom floor (placeholder) | Unit + Browser | A wide team opens at 80 % or more; A small team opens fitted; Fit shows the whole graph below 80 %; Phone opens at 80 % or more; Dataset E | Real zoom values need the browser (jsdom has no layout) |
| 12 | Team graph opening view and canvas (placeholder) | Browser | Opening view starts at the top-left; Dragging reaches the other nodes; Hint line wraps; Fading is instant under reduced motion; A wide team is arranged in rows that fit the panel width | Layout-dependent |
| 12a | Team graph layout in rows for the canvas width (Mac layout on release; founder Q6 A, 21 Dec 2026) | Unit (`teamGraphModel.test.ts`: release's rows for `teamGraphColumnsForWidth` and `layoutTeamGraphRows`, already green; Team B's `layoutTeamGraph` rows assert the replaced tree layout and are re-aimed by the test author) | A wide team is arranged in rows that fit the panel width; Dataset E row 7 | Column count per canvas width (steps at 472, 724 and 1200 px); group order; delegators first; no overlap; same lines; every team uses rows |
| 13 | Task graph opening unchanged (existing tests) | Unit + Browser | The task graph opens as before | Re-run as regression gate |

### Test Datasets

#### Dataset A: the 5-agent team (from the wireframe's seed, adapted to real kinds)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Mia (core, role general), Jim (core, role writer), Ada (Main, role analyst) | conversation × 3 | "Agents you chat with 3" | Groups start collapsed | — |
| 2 | Ops (Subagent, role itops), Scout (subagent_3p, role researcher) | worker × 2 | "Workers 2"; Scout's kind "Worker · external program" | Groups start collapsed | external worker label kept; the agents list also holds one System agent (the Verifier/Judge) for the Graph scenarios |

#### Dataset B: search inputs over Dataset A

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | "mi" | partial name | Mia only; "1 of 5 agents matching “mi”" | Search filters | — |
| 2 | "MIA" | case | Mia only | Search filters | case-insensitive |
| 3 | "  mia " | spaces | Mia only; count text shows “mia” | Search filters | trimmed |
| 4 | "   " | only spaces | all 5; no "matching" text | Search filters | treated as empty |
| 5 | "writer" | role label | Jim only | Search filters | role label, not slug: "Writer" |
| 6 | "data analyst" | role label, two words | Ada only | Search filters | ROLE_VOCABULARY `analyst` → "Data analyst" |
| 7 | "sonnet" | model text | no match | Search with no match | model is not searched |
| 8 | "zzz" | no match | "No agents match “zzz”" | Search with no match | — |
| 9 | "ghost" with unknown id "ghost-1" added | unknown member | "ghost-1" card | Search matches unknown id | — |
| 10 | "" after "mi" | cleared | all 5; groups keep their state | Escape clears | — |

#### Dataset C: widths and long text

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | container 320 px | panel minimum | 1 column | Docked one column | PANEL_MIN_PX |
| 2 | container 559 / 560 px | column boundary | 1 / 2 columns | Docked one column | — |
| 3 | name "Averyveryveryverylongagentnamewithoutanyspacesatall1234567890" (61 chars), model of 120 chars | long unbroken text | all text visible, wrapped, no overflow | Long name and model wrap | — |
| 4 | container 899 / 900 px | column boundary | 2 / 3 columns | Docked one column | full screen |
| 5 | 390 px window, touch | phone | panel takes the row; 1 column; no sideways scroll | Phone width | below 680 px takeover |
| 6 | 1440 px window, panel docked 400 px | F19 case | 1 column; menu ≤ card | Docked one column; Menu not wider | the audit's case |

#### Dataset D: Graph fading over Dataset A (+ Verifier node)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | no search, Kind "All kinds" | no filter | no node faded; count "5 of 5 agents" | Graph search fades non-matching nodes | baseline |
| 2 | "mi" | partial name | Mia full; Jim, Ada, Ops, Scout faded; Verifier full; "1 of 5 agents matching “mi”" | Graph search fades non-matching nodes | — |
| 3 | Kind "Workers" | kind | Ops, Scout full; Mia, Jim, Ada faded | Graph Kind fades the other kind | — |
| 4 | Kind "Workers" + "sc" | combined | Scout full; the other 4 faded | Graph Kind and search combine | — |
| 5 | "zzz" | no match | all 5 member nodes faded; Verifier full; "0 of 5 agents matching “zzz”"; Clear filters | Graph with no match stays editable; The Verifier node is never faded | graph not replaced |
| 6 | "ghost" with deleted node "ghost-1" | deleted member by id | "ghost-1" full; others faded | A deleted-agent node follows the unknown-member rule | — |
| 7 | Kind "Workers" with deleted node "ghost-1" | deleted member, kind | "ghost-1" faded | A deleted-agent node follows the unknown-member rule | CA-2 accepted |
| 8 | Kind "Workers" in the default workspace (Omnipus node shown) | non-member node | Omnipus node full; not counted | Omnipus's own node is never faded | CA-3 accepted |
| 9 | "Main agent" (a node type subtitle) | type subtitle | no match: all 5 faded | Graph with no match stays editable | subtitle is not searched |

#### Dataset E: Graph opening zoom (#2061)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | 1440 px window, panel docked 400 px, 10 members (6 you chat with, 4 workers) with 6 lines, plus the Verifier | wider than panel | zoom ≥ 80 %; top-left node whole; nodes below the view; mini-map shown | A wide team opens at 80 % or more; Opening view starts at the top-left; Dragging | the F05 case (≈ 30 % today) |
| 2 | 1200 px full-screen panel, 2 members, 1 line | fits | all nodes in view; zoom ≤ 110 % | A small team opens fitted | maxZoom 1.1 kept |
| 3 | 390 px phone with touch, Dataset E row 1's team | phone | zoom ≥ 80 % | Phone opens at 80 % or more | ≈ 21 % today |
| 4 | Fit after row 1's opening | below floor by choice | all nodes in view; zoom < 80 % allowed | Fit shows the whole graph below 80 % | Fit keeps the true fit |
| 5 | panel 320 px, Graph toolbar | hint line, narrowest | hint text whole, wrapped | The hint line wraps | — |
| 6 | a panel width where room (FR-032a) is 160 px | mini-map shrinks | mini-map drawn, width 160 ± 1 px, not overlapping the zoom control, zoom control centre clickable | Dragging the canvas reaches the other nodes | CA 19:20Z, testability; catches a fixed-size mini-map |
| 7 | a canvas where room (FR-032a) is 131 px or less | below the 132 px floor | no mini-map drawn; Fit and dragging work | Fit shows the whole graph below 80 % | CA 19:20Z, testability; reach it with the narrowest supported layout; below-floor side covered by unit rows only; no supported layout reaches it (320 px panel room 135, phone 160.6 — FR-032a: room = canvas − pill right edge − 8 − inset = 366 − 182.36 − 8 − 15 on the 390 px phone (canvas x 12; touch zoom-control wrapper x 27–194.4, 44 px buttons, left inset 15), measured inputs from the UAT tester's round-2 H10 phone section (/workspace/logs/2063/uat/tester/REPORT-2.md: "Room = 366 − 182.36 − 8 − 15 = 160.64"; the drawn mini-map 161 agrees within 1 px — the earlier "phone 212" predated the 44-px touch zoom control, whose wrapper is 167 px wide against the 115-px desktop control), CA 02:22Z; the original re-aim note CA 23:10Z) |
| 8 | a canvas where room (FR-032a) is 132 to 133 px | at the floor | mini-map drawn, width = room ± 1 px (at least 132) | Dragging the canvas reaches the other nodes | CA 19:20Z, testability; the floor is inclusive; re-aimed to the narrowest layout, 318 px needed is below the 320 px minimum, CA 22:48Z |
| 6 | Tasks graph, 50 tasks | regression | zoom ≥ 80 %; top-left card whole; positions unchanged | The task graph opens as before | unchanged code |
| 7 | Same setup as row 1 | layout in rows | node columns = the largest N with N × 220 + (N − 1) × 32 ≤ canvas width; conversation agents and the Verifier in rows above workers; delegators before the agents they delegate to in each group; same 6 lines | A wide team is arranged in rows that fit the panel width | Mac layout on release (founder Q6 A, 21 Dec 2026); before 115eb894ab: one wide top-down picture needing sideways drag |

### Regression Test Requirements

| Existing Behaviour | Existing Test | New Regression Test Needed | Notes |
|---|---|---|---|
| Card menu opens the editor | `src/components/workspaces/team/-wu11-agent-profile-reachable.test.tsx` "a Team card menu opens the editor…" | No — the test gains only the step that opens the "Agents you chat with" group | **Changes, within the CA's R2 permission** (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709): it may gain **only** the open-the-group step, through the one shared helper, with **no assertion changed or removed** |
| Team card reached in e2e | `tests/e2e/nav-wave1.spec.ts`, `settings-redesign.spec.ts`, `programs.spec.ts`, `export-import-b1.spec.ts`, `xss.spec.ts`, `tool-iteration-limit.spec.ts`, fixture `tests/e2e/fixtures/skills-tools-native.ts` | No — each gains only the step that opens the agent's group before reaching `team-card-*` | **Changes, within the CA's R2 permission** (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709): these 6 specs and the fixture may gain **only** the open-the-group step, through **one shared helper in the fixture** `tests/e2e/fixtures/skills-tools-native.ts`, with **no assertion changed or removed** (no search instead of the group step, no other edit). Re-checked on `152a094e7`: exactly these 6 specs + 1 fixture reference `team-card-` |
| Team graph zoom control | `WorkspaceTeamGraph.test.tsx` "renders the canvas with the shared ZoomPill…", "the percent menu offers Fit and 100%", "clicking zoom-in moves the reported percentage up from its starting value" | No | **Stay green, no edit**: the floor changes the starting value (≥ 80 %) but zoom-in still raises it (ceiling 400 %); Fit and 100 % entries unchanged |
| Team graph mini-map | `WorkspaceTeamGraph.test.tsx` "renders no mini-map inside the generously-sized default frame", "renders the mini-map once the frame is smaller than the content" | No | **Stay green, no edit**: with no filter nothing fades; a larger opening zoom only makes "content exceeds frame" more likely in the 5 × 5 case, and the default frame case is not near the floor 🔶 Inferred (medium): depends on the test fixture's default frame size; the test author confirms in lane T. Exception D18, canvas width only, CA 21:16Z — corrected from 400, CA 00:35Z (R5 audit F1; the CA's "1000 must be smaller than the content width" condition was measured and NOT met): the smaller-frame test fakes the canvas to 1000 × 5 (clientWidth/clientHeight, not 400); with the unit file's stubs (zoom pill offsetWidth 800 at the jsdom origin, right edge 800, inset 0) room = 1000 − 800 − 8 − 0 = 192 ≥ 132 — above the floor — and the stub-measured content is 220 × 516, so the drawn side holds on the height axis (516 > 5); the width axis does not exceed (220 < 1000). The below-floor drawn side is covered by the teamMinimapWidth unit rows only, and with the pill stubbed at 800 and 220-wide nodes no canvas value reaches "below the floor AND drawn" in this unit file (that needs canvas < 220 and ≥ 940 at once) |
| Graph nodes, edit, remove, Judge row, autosave | `WorkspaceTeamTab.test.tsx` (graph describe block), `AgentDelegatePicker.test.tsx` | No | **Stay green, no edit** (no filter by default → no fade; heading kept by Q2063-2 A). Lane T adds the US-8 shared-state tests here, because the shared state lives in `WorkspaceTeamTab` (CA-1) |
| Team panel recovery, cached refresh, second manual retry | `TeamPanel.loadError.integration.test.tsx`, `TeamPanel.cachedError.integration.test.tsx`, `secondManualRetry.integration.test.tsx` | No | **Stay green, no edit**: they assert the "Team & delegation" heading (kept, Q2063-2 A) and Graph names (no filter → no fade). `secondManualRetry` finds the Add agent picker's search with `findByRole('textbox', { name: 'Search agents' })`; the new Team search is a kit SearchField (`type="search"`, role searchbox), so that query stays unique. **If lane F used a plain text box named "Search agents", this test would break** — FR-004 requires the kit SearchField. No `TeamPanel.*` additions: the state does not live in `TeamPanel` (CA map's condition) |
| Add agent entry points | `src/routes/_app/-wu11-add-agent-entrypoints.test.tsx` (switches to Graph by `team-view-graph`) | No | **Stays green, no edit** (header and ViewSwitch unchanged) |
| Team graph model, layout and Tab order | `src/components/workspaces/team/teamGraphModel.test.ts` ("gives every node a layout position", "sorts nodes by layout position (y, then x)…", "holds the (y, then x) sort invariant generally…") | No | **Stays green, no edit**: these rows check positions and Tab order, which the release layout keeps (rows in group order). Release's own layout rows (`teamGraphColumnsForWidth`, `layoutTeamGraphRows`, "buildTeamGraphModel uses the same two-layer layout") stay green. Team B's added `layoutTeamGraph` rows assert the replaced tree layout and are re-aimed by the test author (founder Q6 A, 21 Dec 2026) |
| Shared zoom code and task graph | `src/lib/zoomable-view-canvas.test.tsx`, task `GraphView` tests | No | **Stay green, no edit** — neither file changes; re-run as targeted gates (US-9 AS-8) |
| Loading/error/stale/empty, Delete everywhere | WU-10 tests | No | Re-run as targeted gates |

**R2 rule for this epic (CA spec check, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709)**: the only edits allowed to existing tests are the open-the-group step in the 6 e2e specs, the fixture and `-wu11-agent-profile-reachable.test.tsx`, through one shared helper in the fixture, with no assertion changed or removed. Every other existing test listed above stays green with no edit; a test that goes red goes to the Chief Architect by name, never edited to pass.

---

## Functional Requirements

- **FR-001**: The List view MUST show members in two ListGroups, "Agents you chat with" and "Workers", each with its member count, both collapsed when the view opens.
- **FR-002**: A group with no shown member MUST NOT be rendered.
- **FR-003**: A member whose agent is not in the loaded agents list MUST be listed and counted under "Agents you chat with" and stay removable.
- **FR-004**: The Team panel MUST show a "Search agents" kit SearchField and the Kind filter in one search row between the unchanged header and the view, on both the List and the Graph, whenever the team has members and the agents list is loaded or cached (not while loading, on first-load error, or for an empty team).
- **FR-005**: Search MUST match, case-insensitively after trimming, the agent name or its role label (ROLE_VOCABULARY), and for an unknown/deleted member its id; nothing else.
- **FR-006**: When the search text changes to a non-empty value, every List group with at least one match MUST open; the person MAY collapse it again; clearing the text MUST NOT change group open state.
- **FR-007**: Escape in the search field MUST clear non-empty text and keep focus; the × MUST clear and keep focus (kit behaviour, H-Q8 A).
- **FR-008**: The search row MUST offer a FilterMenu "Filter by kind" with "All kinds" (clear), "Conversation agents", "Workers" (kind from `Agent.type`, see API and Data); the choice MUST combine with search.
- **FR-009**: A polite live count line MUST read "<shown> of <total> agents", plus " matching “<text>”" while search text is non-empty, on both views; total and shown count only team-list members.
- **FR-010**: "Clear filters" MUST show next to the count line while search text or a Kind is active (both views), and in the List's no-match state; it MUST reset both and move focus to the search field.
- **FR-011**: With no match, the List MUST show "No agents match “<text>”" with "Try a shorter word, or another kind." and Clear filters when search text is non-empty, else "No workers on this team" / "No conversation agents on this team" with Clear filters; and no group headers.
- **FR-012**: Activating a known agent's card body (click, Enter or Space) MUST open the agent edit side panel for that agent and this workspace; the ⋯ button MUST NOT trigger it; an unknown member's card MUST NOT open the editor.
- **FR-013**: Card columns MUST follow the list's own width (boundaries in Machine-Verifiable Constraints), never the window width.
- **FR-014**: Name, model and other-workspaces text MUST wrap (no truncation); no card or list MUST overflow horizontally from 320 px up.
- **FR-015**: The ⋯ menu MUST NOT be wider than its card.
- **FR-016**: Each card MUST show the role label, joined to the model line as "<role> · Model <model>" (wireframe agentRow), with today's "needs a model"/"needs a provider" note kept.
- **FR-017**: Loading, first-load error, stale, empty, Remove from this workspace and Delete everywhere MUST behave as today.
- **FR-018**: Every new text MUST follow the omnipus-voice skill and never say "contact support".
- **FR-019**: The List and the Graph MUST share one search text and one Kind value; switching views MUST keep both.
- **FR-020**: On the Graph, while search text or a Kind is active, every team-member node that does not match MUST be faded (Machine-Verifiable "Graph fade") and every matching node shown at full strength; with no active filter no node is faded. Filtering MUST NOT hide, remove or move a node or change a line.
- **FR-021**: The Graph MUST use the same matching rule as the List (FR-005, FR-008, and the unknown-member rule of FR-003 for deleted-agent nodes), so both views agree on which members match.
- **FR-022**: Nodes that are not team-list members — the Verifier (System agent) node and Omnipus's own node in the default workspace — MUST never be faded and MUST NOT be counted.
- **FR-023**: A faded node MUST stay in the Tab order and operable exactly as an unfaded node (open the editor, Delegate…, Edit, Remove, drag, line target), and MUST show at full strength while it has keyboard focus or the pointer is over it.
- **Note on "at full strength" (CA Q2, 18 Dec)**: a faded node reads full strength while keyboard focus is on the node itself or on its own Delegate button, and fades back to 0.35 once focus or the pointer leaves the node.
- **FR-024**: A faded node MUST expose "does not match the filters" after its name to assistive technology; an unfaded node MUST NOT.
- **FR-025**: The change between faded and full strength MUST be instant when the person's system asks for reduced motion; otherwise any animation MUST last at most 150 ms.
- **FR-026**: With no match on the Graph, the graph MUST stay on screen and editable with every member node faded, the count line "0 of <total> agents matching “<text>”" and Clear filters; the List's no-match message MUST NOT replace the graph.
- **FR-027**: Changing search text or Kind MUST NOT send any request and MUST NOT change the save indicator.
- **FR-028**: Keys typed into the search field MUST NOT trigger the graph's zoom shortcuts (`+ − 0 1`).
- **FR-029**: On returning to the List, groups with a match MUST be open while search text is non-empty, and all groups collapsed otherwise; closing the Team panel MUST reset search, Kind and groups.
- **FR-030**: The Team graph's opening view MUST use a zoom of at least 80 % and at most 110 %; when the whole graph fits within that range, it MUST open showing the whole graph.
- **FR-031**: When the graph is larger than the frame at the opening zoom, the opening view MUST start at the graph's top-left so the first node is whole (CA-5 resolved).
- **FR-032**: Fit (zoom menu, key 0) MUST still show the whole graph even when that needs less than 80 %; manual zoom range, mini-map and dragging MUST work as today.
- **FR-032a** (CA 19:20Z, testability): The Team graph mini-map MUST NOT overlap the zoom control. Its width MUST be min(200 px, room), where room = canvas width minus the zoom control’s right edge minus an 8 px gap minus the zoom control’s own left inset (the same margin on the right); its height keeps today’s 3:4 shape. When that width is under 132 px (three 44 px touch targets), no mini-map is drawn; Fit and dragging still work. All lengths are CSS px measured in the page.
- **FR-033**: The Graph toolbar's hint line MUST wrap, not be cut off, at every panel width from 320 px.
- **FR-034**: The Tasks graph's opening behaviour, its layout and the shared zoom control MUST NOT change.
- **FR-035**: When the Team graph opens, the nodes MUST be arranged in rows that fit the canvas width (Machine-Verifiable "Layout"), with conversation agents and the Verifier in rows above workers, an agent that delegates before the agents it delegates to in each group, and every delegation line joining the same two agents; this applies to every team, small or wide. When the panel is resized so that a different number of columns fits, the nodes MUST be arranged again for that number; positions the person dragged MUST be kept. (founder Q6 A, 21 Dec 2026: the Mac layout, commits de0347e69f25, 115eb894ab.)

## Success Criteria

- **SC-001**: All 54 BDD scenarios have a passing test on the landing commit.
- **SC-002**: Hands-on rows H1–H11 all "yes" on `uat-teamb-2063`, with screenshots, on the exact landing commit.
- **SC-003**: At Dataset C widths, zero cards with scroll width > client width and zero horizontal page scroll.
- **SC-004**: The 6 e2e specs and the fixture that reach team cards pass in the full CI at the cut.
- **SC-005**: test-integrity-audit on the final head: PASS or WARN with no open item.
- **SC-006**: At every Dataset E row 1–3 setup, the measured opening zoom is between 0.80 and 1.10 (today: about 0.30 docked, 0.21 phone).
- **SC-007**: Zero save requests recorded during the filter rows of H8 and H9.

---

## Reachability

- **Tool registration**: none — no new tool, no policy file touched.
- **Screen**: Team side panel (strip button "Team" in a workspace, docked or expanded), List and Graph views — `src/components/panel-shell/registry.tsx` → `TeamPanel` → `WorkspaceTeamTab` (search row and shared state) → `TeamListView` / `TeamGraphView` → `WorkspaceTeamGraph`; also the route `/workspaces/:workspaceId/team`, which redirects into the panel.
- **Test plan execution**: unit and browser tests run as targeted `heavy` gates by the test author (lane T, RED on the base before lane F starts) and the checker; the full CI at the cut runs everything; hands-on on Fly before the landing request.

## User-facing documentation

| TODO | UI / behaviour change | User-facing page | Matching update |
|---|---|---|---|
| DOC-001 | Groups collapsed with counts; search; Kind filter; Clear filters; no-match states | `docs/workspaces.md`, paragraph "**The Team list.**" | Replace "listed under … have their own Workers section" with the two collapsible groups and counts; add search (name and role), Kind filter, Clear filters and the no-match text |
| DOC-002 | Card click opens the editor | `docs/workspaces.md`, same paragraph | Add: clicking a card (or Enter on it) opens the agent's profile; ⋯ still offers Edit, Remove, Delete everywhere |
| DOC-003 | Role on the card; text wraps | `docs/workspaces.md`, same paragraph | Card lists portrait, name, kind, role and model, other workspaces |
| DOC-004 | Search and Kind also on the Graph; non-matching agents faded; shared across views | `docs/workspaces.md`, Graph step 1 ("To work on trust lines, switch the Team panel to **Graph**…") | Add: the search and Kind above the views also apply to the Graph, where agents that do not match are shown faded (still editable); the search stays when you switch views |
| DOC-005 | Graph opens at a readable zoom | `docs/workspaces.md`, same Graph step 1 | Add: the picture opens at a readable size, arranged to the panel's width when it would not fit (then agents you chat with sit above workers); drag to see the rest, or choose Fit to see the whole team |

## Traceability Matrix

| Requirement | User Story | BDD Scenario(s) | Test Name(s) | Documentation TODO(s) |
|---|---|---|---|---|
| FR-001 | US-2 | Groups start collapsed with counts; Opening a group shows its cards | test 1 | DOC-001 |
| FR-002 | US-2, US-3 | Empty kind group is not shown; Search filters and opens matching groups | tests 1, 2 | DOC-001 |
| FR-003 | US-2, US-1 | Unknown member counted; Unknown member card is not clickable but removable | tests 1, 5 | none — unchanged behaviour |
| FR-004 | US-3, US-6, US-8 | Search filters…; Loading shows placeholders, no search; First-load error, no search; Empty team unchanged; No search row while the team cannot be shown, on either view | tests 2, 6, 10 | DOC-001, DOC-004 |
| FR-005 | US-3 | Search filters…; Search matches an unknown member by id; Dataset B | test 2 | DOC-001 |
| FR-006 | US-3 | Search filters and opens matching groups; Escape clears the search | tests 2, 3 | DOC-001 |
| FR-007 | US-3 | Escape clears the search; The × clears the search | test 3 | DOC-001 |
| FR-008 | US-4, US-7 | Kind filter shows only workers; Kind and search combine; Graph Kind fades the other kind | tests 4, 8 | DOC-001, DOC-004 |
| FR-009 | US-3, US-4, US-7 | Search filters…; Kind filter shows only workers; Graph search fades non-matching nodes | tests 2, 4, 8 | DOC-001 |
| FR-010 | US-4, US-7 | Clear filters resets both and focuses search; Clear filters on the Graph restores every node | tests 4, 10 | DOC-001 |
| FR-011 | US-3, US-4 | Search with no match; Kind with nothing of that kind | tests 2, 4 | DOC-001 |
| FR-012 | US-1 | Card click opens the editor; Enter on a focused card; The ⋯ button does not open the editor; Unknown member card… | test 5 | DOC-002 |
| FR-013 | US-5 | Docked panel on a wide window has one column; Dataset C | test 7 | none — layout only, no user-visible rule to document |
| FR-014 | US-5 | Long name and model wrap; Phone width | test 7 | DOC-003 |
| FR-015 | US-5 | Menu not wider than its card | test 7 | none — layout only |
| FR-016 | US-5 | Long name and model wrap (card text) | tests 2, 7 | DOC-003 |
| FR-017 | US-6 | Loading…; First-load error…; Stale data stays searchable; Empty team unchanged; Remove still works inside a group | test 6 | none — unchanged behaviour |
| FR-018 | all | all new-text scenarios | voice review by reviewers | none — wording rule |
| FR-019 | US-8 | Search carries from List to Graph; Kind carries from Graph to List | test 10 | DOC-004 |
| FR-020 | US-7 | Graph search fades non-matching nodes; Graph Kind fades the other kind; Graph Kind and search combine; Dataset D | test 8 | DOC-004 |
| FR-021 | US-7 | Graph search fades…; A deleted-agent node follows the unknown-member rule; Dataset D rows 6, 7, 9 | test 8 | DOC-004 |
| FR-022 | US-7 | The Verifier node is never faded; Omnipus's own node is never faded | test 8 | none — not a user-facing rule beyond DOC-004 (both nodes are already described as outside the team list) |
| FR-023 | US-7 | A faded node stays operable by keyboard; A faded node shows at full strength while focused | test 9 | DOC-004 ("still editable") |
| FR-024 | US-7 | A faded node tells the screen reader it does not match | test 9 | none — assistive-technology wording, covered by voice review |
| FR-025 | US-7 | Fading is instant under reduced motion | test 12 | none — follows the system setting, no rule to document |
| FR-026 | US-7 | Graph with no match stays editable | test 8 | DOC-004 |
| FR-027 | US-7 | Filtering saves nothing | test 10 | none — absence of a save is not user-visible |
| FR-028 | US-7 | Typing zoom keys in the search field does not zoom | test 10 | none — keeps expected typing behaviour |
| FR-029 | US-8 | Returning to List with search text opens the matching group; Reopening the panel starts with empty filters | test 10 | DOC-004 |
| FR-030 | US-9 | A wide team opens at 80 % or more; A small team opens fitted; Phone opens at 80 % or more; Dataset E | test 11 | DOC-005 |
| FR-031 | US-9 | The opening view starts at the top-left | test 12 | DOC-005 |
| FR-032 | US-9 | Dragging the canvas reaches the other nodes; Fit shows the whole graph below 80 % | tests 11, 12 | DOC-005 |
| FR-032a | US-9 | Dragging the canvas reaches the other nodes; Dataset E rows 6 to 8 | browser spec mini-map rows | DOC-005 (no new user text: the mini-map only hides when too narrow) |
| FR-033 | US-9 | The hint line wraps at the narrowest panel | test 12 | none — layout only |
| FR-034 | US-9 | The task graph opens as before | test 13 | none — unchanged behaviour |
| FR-035 | US-9 | A wide team is arranged in rows that fit the panel width; Dataset E row 7 | tests 12, 12a | DOC-005 |

**Completeness check**: every FR has a scenario and a test; all 54 scenarios appear; DOC-001..005 are linked.

---

## Parallel map (standing rule 2)

Source: Chief Architect parallel map, 17 Dec 2026 10:30Z (link in Input), with the CA's confirmation that the Mac squad has not started #2061: **Team B's one frontend Opus owns #2063 and #2061, in one landing.** File list corrected by the CA spec check (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709): the shared state goes in `WorkspaceTeamTab.tsx` (not `TeamPanel.tsx`), and `teamGraphModel.ts` joins lane F for the #2061 layout wrap (CA-4). No backend developer (founder Q10 B overrides the standing-rule pairing for this epic). No shared contract file. Landing branch: its own, from the release tip (Team A creates it), base `release/v0.1.1`.

**Landing date: to be given by the Team B lead** (CA: once Team B's #2181 fix round has a finish time; the PM records it as a commitment). Order: T → F → Check → R5 → hands-on → landing; docs during F.

| Lane | Who (model) | Files (sole writer) | Notes |
|---|---|---|---|
| T — failing tests first | 1 test author, GLM (normal ladder; never the developer's model) | new `src/components/workspaces/team/TeamListView.test.tsx` (CA name); additions to `src/components/workspaces/team/WorkspaceTeamGraph.test.tsx` (fade, faded-node a11y, opening zoom); additions to `src/components/workspaces/WorkspaceTeamTab.test.tsx` (US-8 shared state, no save on filter, zoom keys in the field — the state lives there, CA-1); additions to `src/components/workspaces/team/teamGraphModel.test.ts` (layout wrap, CA-4); new targeted browser spec `tests/e2e/team-list-2063.spec.ts` (name proposed; widths, fade opacity, reduced motion, real opening zoom, top-left, drag, Fit, hint wrap, task-graph regression); the open-the-group step only in `-wu11-agent-profile-reachable.test.tsx`, the 6 e2e specs and the fixture, through one shared helper in the fixture, no assertion changed or removed (R2, allowed by the CA spec check) | Red on the base before F starts; tests frozen for F (R2). Loads test-integrity-audit |
| F — frontend | 1 frontend Opus 5.5 (Team B) | `src/components/workspaces/team/TeamListView.tsx`; `src/components/workspaces/WorkspaceTeamTab.tsx` (shared search/Kind state and the search row; header untouched); `src/components/workspaces/team/TeamGraphView.tsx` (filter pass-through, hint line wrap); `src/components/workspaces/team/WorkspaceTeamGraph.tsx` (node fade, mini-map size rule FR-032a; the opening zoom floor, top-left start and layout in rows come from release, Mac layout, founder Q6 A, 21 Dec 2026); `src/components/workspaces/team/teamGraphModel.ts` not changed (founder Q6 A, 21 Dec 2026: the Mac layout from release is kept); `docs/workspaces.md` (DOC-001..005, drafts) | Not changed: `TeamPanel.tsx` (CA-1), `src/components/ui/zoomable-view.tsx`, `src/lib/zoomable-view-canvas.ts`, `src/components/workspaces/graph/` (Tasks graph and its layout). If F finds one of these must change, it stops and asks the CA first |
| Check | Grok (not the author's or test author's model) | read-only | Mutants on the matching rule, the fade, the shared state and the zoom floor; loads test-integrity-audit |
| R5 | a model different from author and checker | read-only, final head | test-integrity-audit on the final head |
| Hands-on | Sonnet tester + Sonnet validator, separate instances (harness subagents) | live build on `uat-teamb-2063` | Rows H1–H11; real model (DeepSeek via OpenRouter); cost reported |
| Docs | docs-verifier on a model other than the developer's | read-only | `docs/workspaces.md` names the Team layout, so the docs lane applies |
| Reviewers | lane-end reviewers on models other than the developer's | read-only | Wording against omnipus-voice |

- **No two writers**: every product file above has one writer (lane F); every test file one writer (lane T).
- **Design-system ledger**: no entry expected; any needed entry waits for landing B (CA).
- **Release red rule**: the landing waits for the release to be green (landing B, #1604 and the library fix), unless the founder says otherwise (CA risk line).

## Size

Units below are working hours of one agent. The CA's map carries the issue estimates (#2063 8–10 units, #2061 3–4 units, medium-low confidence).

| Work | Hours | Why it takes this long |
|---|---|---|
| Developer (frontend Opus): List (search row, Kind, groups, count line, no-match, card button, container columns, wrapping, menu width) | 4 | One file, about 150–200 changed lines, three kit parts already built |
| Developer: shared state in WorkspaceTeamTab, pass-through, Graph fade with a11y and reduced motion | 3 | Two files touched lightly, one node style with focus/hover and spoken text |
| Developer: #2061 zoom floor, top-left start, hint wrap | 1.5 | One fit option reused from the task graph, one alignment step, one class |
| Developer: #2061 layout to the panel width (CA-4; replaced by the Mac layout, founder Q6 A, 21 Dec 2026) | 3 (estimate kept for the record) | No new layout work: the Mac layout is on release (115eb894ab); keeping it and porting FR-032a is part of the merge of 21 Dec 2026 |
| Developer: docs paragraph and Graph step | 0.5 | — |
| Test author: List unit tests + datasets B/C + width spec | 3 | Datasets B and C are most of it |
| Test author: Graph fade, shared state, zoom unit + browser tests (datasets D/E) | 3 | Opening zoom needs the browser (jsdom has no layout) |
| Test author: layout wrap unit + browser tests (Dataset E row 7) | 1.5 | Positions for a given width in `teamGraphModel.test.ts`, one browser check |
| Test author: open-the-group edits to existing tests | 1.5 | **The hidden cost:** collapsed-by-default groups hide every card, so 6 e2e specs, 1 e2e fixture and 1 unit test that reach `team-card-*` fail until they open the group |
| Checker (Grok, with audit) | 2 | — |
| R5 audit | 0.5 | — |
| Hands-on on Fly (tester + validator, H1–H11) | 3 | instance build, two people, screen-reader row, screenshots |
| Reviewers at lane end, docs-verifier, fixes | 2 | — |
| **Total** | **≈ 28.5 agent-hours** | spread over 6–7 roles (+4.5 h for the CA-4 layout wrap) |

Elapsed time with T before F and the later lanes in sequence: about 1.5 to 2 working days (20 productive hours a day) after start, plus the full CI and landing queue. The Team B lead gives the committed date.

## Open questions

### Founder

None open. Q2063-1 (B) and Q2063-2 (A) were answered on 17 Dec 2026 10:18:59Z (`/workspace/omnipus-coordination/decisions/2026-12-17-founder-2063-team-list-q1-q2.md`); the backend exception was settled by Q10 B (Team B builds it, frontend Opus only). CA-4 is settled without the founder: the wrap is kept as he approved it on 3 Dec.

### For the Chief Architect (base check) — all resolved

CA spec check, 17 Dec 2026: "fits with these changes" (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709). Each question below keeps its text for the record; its answer is in bold at the start.

- **CA-1 (files): RESOLVED — A, `WorkspaceTeamTab.tsx`; `TeamPanel.tsx` unchanged (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).** The map names `TeamPanel.tsx` as the probable parent. The code at `152a094e7` shows `WorkspaceTeamTab.tsx` renders the header, the ViewSwitch and both views (`TeamPanel.tsx` only resolves the workspace and wraps it). Options: **A** shared state and search row in `WorkspaceTeamTab.tsx`; `TeamPanel.tsx` unchanged; shared-state tests in `WorkspaceTeamTab.test.tsx` (recommended: the nearest parent of both views, no change to the panel shell). **B** state in `TeamPanel.tsx` passed through `WorkspaceTeamTab.tsx` (two files touched instead of one, `TeamPanel.*` tests gain additions). Confirm A.
- **CA-2 (unknown member and Kind): RESOLVED — A accepted (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).** An unknown member (List) / deleted-agent node (Graph) is filed under "Agents you chat with" (today's rule). Options: **A** shown under "All kinds" and "Conversation agents", hidden (List) / faded (Graph) under "Workers", always found by searching its id (recommended: one rule, matches today's filing). **B** shown under every Kind (never hidden or faded by Kind). Which?
- **CA-3 (nodes outside the team list on the Graph): RESOLVED — A accepted (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).** the Verifier (System) node and, in the default workspace, Omnipus's own node. Options: **A** never faded, never counted (recommended: the wireframe never fades the Verifier; neither appears in the List, so counting or fading them would make the two views disagree). **B** fade them like members when they do not match. Confirm A.
- **CA-4 (#2061 layout wrap): RESOLVED — B, keep the wrap (founder-approved 3 Dec; dropping it would be a scope cut); the change stays in `teamGraphModel.ts`, the Tasks graph unchanged; added as US-9 AS-9 / FR-035 (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).** issue #2061 and the wireframe also say "the layout wraps to the panel width" (agents you chat with and the Verifier on top, workers below); the CA's simplest path is the floor only, with the rest reached by dragging (also issue text). Options: **A** floor + top-left + drag only; no layout change; `teamGraphModel.ts` untouched (recommended: the issue itself calls the layout "the uncertain part"; the floor alone fixes readability; a wrap can be a later issue). **B** include the wrap (adds `teamGraphModel.ts` to lane F, about +3 developer and +1.5 test hours, and changes the picture people know). If A drops an item the founder approved in the issue text, say whether it needs the founder's yes.
- **CA-5 (opening position at the floor): RESOLVED — B, top-left as the task graph (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709).** Options: **A** centred, as the current fit does (floor only, simplest; on a wide or tall team the first node can be cut at the edges). **B** start at the top-left, as the task graph does (recommended: the first node is always whole; same behaviour in both graphs; a small alignment step in `WorkspaceTeamGraph.tsx`). If A, FR-031 and its scenario are dropped.

## Assumptions

- The founder's Q148 B covers the List items the epic lists (groups, search, Kind, wrapping) and the card click (Q149); Q2063-1 B adds search, Kind and dimming on the Graph; the opening zoom is #2061 (F05 "fix").
- S-Q12 A (every grouped list starts collapsed, founder 2026-11-19) applies to the Team groups, as the wireframe states.
- H-Q17 is unanswered; FilterMenu (its recommended A, as drawn) is used.
- Today's empty-state and error texts stay (wireframe row 95 "Same").
- The faded-node opacity follows the wireframe (0.35); the 0.30–0.50 band is the test tolerance, not a design change.
- Status is `In review`: plan-spec sets `In review` once the spec is written and ready for grill-spec (`.claude/skills/plan-spec/SKILL.md`, Phase 7 step 2); the CA's spec check is passed with its changes applied here.
- No section of the template was removed; Contract Changes and API and Data state "none" with the reason.

## Clarifications

### 2026-12-10

- Q: Which file hosts the list? -> A: `WorkspaceTeamTab.tsx` hosts it; `TeamPanel.tsx` wraps that (read at `f3b441f55`); CA-1 asks to confirm.
- Q: Do groups start collapsed? -> A: yes, S-Q12 A and wireframe `teamList` note.
- Q: What does search cover? -> A: name and role (wireframe design-notes §3 problem 4); unknown member by id added for the CA trap.

### 2026-12-17

- Q2063-1 -> B (founder, #team-b 10:18:59Z): search and Kind on List and Graph; non-matches dimmed on the Graph.
- Q2063-2 -> A (founder, same message): keep today's header; gold Add agent out of scope.
- Q10 -> B (founder inbox 09:17Z): Team B builds #2063, frontend Opus only.
- Who owns #2061? -> Team B's one frontend Opus, same landing (CA map 10:30Z; Mac squad has not started #2061, CA confirmed 10:27Z, relayed by the Team B lead 10:48Z).
- Where does the shared filter live? -> In the parent that renders both views (CA simplest path 2); the code shows that parent is `WorkspaceTeamTab.tsx` (re-read at `152a094e7`); CA-1 asks to confirm.
- Which endpoint does the Kind filter read? -> `GET /api/v1/agents` (`listAgents`), field `Agent.type` (verified in `contracts/openapi.yaml`, `src/lib/api/agents.ts::fetchAgents`, `src/lib/omnipus.ts::teamKindOf`).

### 2026-12-17 (after the Chief Architect spec check, https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7803210709)

- CA-1 -> `WorkspaceTeamTab.tsx` holds the shared search and Kind; `TeamPanel.tsx` unchanged; map corrected by the CA's comment.
- CA-2, CA-3, CA-5 and warning 10 -> accepted as recommended.
- CA-4 -> keep "layout wraps to the panel width" (founder approved #2061 with it on 3 Dec); added as US-9 AS-9, FR-035, Dataset E row 7; `teamGraphModel.ts` joins lane F; +4.5 h.
- R2 -> the 6 e2e specs, the fixture and the -wu11 unit test may gain only the open-the-group step, through one shared helper in the fixture, with no assertion changed or removed; any other red test goes to the CA by name.
- Status -> `In review` (plan-spec Phase 7 step 2).
