Status: Draft

ADR: none — no open design decision (the open points below are scope and product questions for the founder and two file/behaviour checks for the Chief Architect, not design decisions)

# Feature Specification: Team list screen built to the wireframe

**Created**: 2026-12-10
**Input**: epic #2063 body; Chief Architect brief (https://github.com/elicify-ai/omnipus/issues/2063#issuecomment-7597499013); founder answers Q148 B and Q149 (`/workspace/omnipus-coordination/decisions/2026-12-03-founder-q146-q155-visual-audit.md`) and the Q134 findings page (`/workspace/omnipus-coordination/decisions/2026-12-03-founder-q134-findings.md`: F04, F19, F37); wireframe `/workspace/omnipus-coordination/handoffs/ui-redesign/tasks-team-wireframe/` (design-notes.md §1.3, §2.8 rows 87–98, §3 problem 4, §7 states; app.js `renderTeam`, `teamList`, `agentRow`, `'agent-menu'`, `'fm-kind'`, `'team-clear'`); founder S-Q12 A (every grouped list starts collapsed, `/workspace/omnipus-coordination/handoffs/ui-redesign/settings-wireframe/design-notes.md`). No interview-me output exists for this epic; the founder's answers above are the input.
**Epic**: #2063 (founder priority order 10 Dec 2026, item 9: `/workspace/omnipus-coordination/founder-answers/2026-12-10-priority-order.md`)
**Riders**: none found. #2061 (team graph zoom, Mac squad per Q158 A) changes the graph files, not the list; it overlaps only if founder question Q2063-1 is answered B (see Parallel map).
**Agent tool field table**: no agent-managed object changed (the list reads agents and the workspace's `core_team`; it writes nothing new).

---

## Overview

The Team panel's List view shows one card per agent on a workspace's team. The visual audit found three problems the founder ruled must be fixed by building the screen to the wireframe (Q148 B, Q149):

- **F04 / F19** — the list does not follow the wireframe: no search, no Kind filter, plain headings instead of collapsible groups with counts, and a card grid that is sized by the *browser window* instead of the *panel*. In a docked panel on a wide window the grid squeezes three narrow columns into a 400 px panel, names and models are cut off with "…", and the three-dot menu is wider than the card it belongs to.
- **F37** — clicking an agent card does nothing; you must find "Edit" inside the three-dot menu. The founder: a click on an agent card opens the agent edit side panel.

This epic changes the List view only. It reuses three existing kit parts (ListGroup, SearchField, FilterMenu) and the existing editor opener. There is no server change, no new data and no contract change.

## Existing Codebase Context

GitNexus was not queried for this spec; the files below were read directly at release `f3b441f55` (fallback allowed by `.claude/CLAUDE.md`).

### Symbols Involved

| Symbol | Role | Context |
|---|---|---|
| `src/components/workspaces/team/TeamListView.tsx::TeamListView` | modifies | 287 lines. Renders loading / error / stale / empty states and two plain sections "Agents you chat with" and "Workers" (`TeamSection`). Splits members with `teamKindOf`; an id missing from the agents list is put in the conversation section so it stays visible and removable. |
| `TeamListView.tsx::TeamSection` | modifies (replaced by ListGroup use) | `<section>` + `<h3>` + a grid `grid-cols-1 sm:grid-cols-2 xl:grid-cols-3` — **window** breakpoints, the F19 cause. |
| `TeamListView.tsx::TeamAgentCard` | modifies | Card: AgentMark, name (`truncate`), kind label, model line (`truncate`), other-workspaces line (`truncate`); ⋯ Popover (`w-56`, 224 px) with Edit (`openEditAgentSlideOver(id, workspace.id)`), Remove from this workspace, Delete everywhere…. No card-body click. |
| `TeamListView.tsx::TeamEmptyState`, `TeamListSkeleton`, `DeleteEverywhereDialog`, `kindLabel`, `workspacesWith` | kept | Unchanged behaviour. |
| `src/components/workspaces/WorkspaceTeamTab.tsx::WorkspaceTeamTab` | reads (not changed unless Q2063-1 B or Q2063-2 B) | **The real host of the list**: header row ("Team & delegation" heading, ViewSwitch List/Graph, outline "Add agent" menu), the not-confirmed banner, and the switch between `TeamListView` and `TeamGraphView`. Owns the agents query (`['agents']`) and the workspaces query. |
| `src/components/workspaces/team/TeamPanel.tsx::TeamPanel` | reads only | 127 lines. Resolves the workspace record and wraps `WorkspaceTeamTab`; it renders no list. **It needs no change for this epic** (CA brief named it; see CA-1). |
| `src/store/ui.ts` `openEditAgentSlideOver(agentId, workspaceId?)` | calls | The existing editor opener; the editor is hosted once in the app shell (`AppShell.tsx` `<AgentProfile />`). |
| `src/lib/omnipus.ts::teamKindOf` | calls | `'conversation' | 'worker' | null`; null for Omnipus and system agents (never listed). |
| `src/design-system/agent-identity.ts::ROLE_VOCABULARY` (re-exported by `src/lib/agentIdentity.ts`) | calls | Labels for the `Agent.role` slug (for example `writer` → "Writer"), used for the new role text on the card and for search. |
| `src/components/panel-shell/panelWidth.ts` | reads | Docked panel width 320 px minimum, at most 720 px by default ceiling; below a 680 px row the panel takes the full row (phone). |

### Impact Assessment

| Symbol Modified | Risk Level | d=1 Dependents | d=2 Dependents |
|---|---|---|---|
| `TeamListView` | LOW (one host) | `WorkspaceTeamTab` | `TeamPanel` (docked + full screen), route `workspaces.$workspaceId.team` |
| Card test ids `team-card-<id>`, `team-card-actions-<id>` (kept) | MEDIUM — tests | 6 e2e specs + 1 fixture + 1 unit test reach a card **without opening a group**; with groups collapsed by default they fail until they open the group (see Regression Test Requirements). | — |

The MEDIUM row is not a product risk; it is the main test cost (see Size).

---

## Contract Changes

None. Every value the list shows is already on the wire: `Agent.name`, `Agent.type`, `Agent.role`, `Agent.model`, `Agent.needs_model`, `Agent.degraded_reason` (`contracts/components/schemas/Agent.yaml`) and `Workspace.core_team`. Search and filter run in the browser over the agents and workspace already loaded. If the build finds a value the card needs that the agents list lacks, it stops and asks the Chief Architect before adding it (CA brief, Constraint 8).

## API and Data

No endpoint added or changed. Reads only: `GET` agents list (query key `['agents']`), the workspace record, the active workspaces list — exactly as today. Search text, Kind choice and group open/closed state are screen state only: not stored, not sent, not in the URL.

---

## User Stories & Acceptance Criteria

### User Story 1 — Open an agent's editor by clicking its card (Priority: P1)

A person looking at their team wants to change one agent. Today they must find the ⋯ menu and pick Edit. With this story, a click anywhere on the card body opens that agent's edit side panel (founder Q149).

**Why this priority**: founder ruling on a visual-audit finding (F37); the most frequent action on the screen.

**Independent Test**: render the list with one known agent, click the card body, the editor opener is called with that agent and this workspace.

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
2. **Given** an agent named with a 60-character word and a 120-character model id, **When** its card shows, **Then** the full name and the full model text are visible, wrapped over several lines, and the card is not wider than its column.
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

---

## UI Screens and States

| Screen / Component | Loading | Empty | Error | Partial | Success |
|---|---|---|---|---|---|
| Team panel → List view | Today's 3 skeleton cards, `aria-busy`; no search row | Today's empty state; no search row | Today's error + Retry; no search row | Stale notice + Retry above the search row; list from cache | Search row (Search agents, Kind ▾), count line, Clear filters when filtering, two collapsible groups, cards |
| No match (new) | — | — | — | — | Search text: "No agents match “<text>”" + "Try a shorter word, or another kind." + Clear filters. Kind only, nothing of that kind: "No workers on this team" / "No conversation agents on this team" + Clear filters |
| Agent card | — | — | Unknown id: kind "Unknown agent", not clickable, ⋯ offers Remove only | Model missing: "No model set" | Name + kind badge text; role · model (+ "needs a model"/"needs a provider" as today); other workspaces line; whole body opens the editor; ⋯ menu |

## User Journey

1. The person opens a workspace's Team panel (strip button "Team"); it opens on List (today).
2. They see the search row, the count line "5 of 5 agents" and two collapsed groups with counts (US-2 AS-1).
3. They type a name (US-3 AS-1) or pick a Kind (US-4 AS-1); matching groups open.
4. They click a card (US-1 AS-1); the shared agent editor opens beside the panel.
5. They close the editor and clear the search with Escape (US-3 AS-2) or Clear filters (US-4 AS-3).

## Accessibility and Keyboard

- Tab order: search field → Kind filter → Clear filters (when shown) → group 1 header → its cards (card button, then its ⋯ button) → group 2 header → its cards.
- Search field: kit SearchField, accessible name "Search agents"; × "Clear search" only while there is text; first Escape clears the text and keeps focus (H-Q8 A, already built into the kit).
- Kind filter: kit FilterMenu in single mode, accessible name "Filter by kind"; options "All kinds", "Conversation agents", "Workers"; the trigger shows the chosen kind's name.
- Count line is a polite live region, so a screen reader hears "2 of 5 agents matching “mi”" after typing.
- Group headers: kit ListGroup — a real button with `aria-expanded` and `aria-controls`; accessible name "<label> <count>".
- Card: the card body is one catalogued Button whose accessible name is "Open <name> in the agent editor" (distinct from the menu's "Edit <name>", which existing tests address). The ⋯ button is a sibling, never inside the card button (no button inside a button). Focus ring visible on both.
- No hover-only control. Touch targets ≥ 44 × 44 px on a coarse pointer (kit parts already grow; the card button is far larger).
- Zoom to 200 %: cards reflow to one column; nothing clipped.

## Design-System Components

All from `design-system/catalog.json` (checked: entries exist with these public exports):

| Element | Catalogued component | Public export (catalog) |
|---|---|---|
| Groups with counts | `src/components/ui/list-group.tsx` (composite) | `ListGroup` (props: `label`, `count`, `expanded`, `onExpandedChange`, `defaultExpanded=false`) |
| Search row | `src/components/ui/search-field.tsx` (composite) | `SearchField`, `SearchToolbar` |
| Kind filter | `src/components/ui/filter-menu.tsx` (composite) | `FilterMenu` (`mode: 'single'`, `clearLabel`) |
| Card, card body button, ⋯ | `Card`, `Button`, `IconButton`, `Popover` (today) | unchanged |
| Clear filters | `Button` variant link (as wireframe) | — |
| No-match state | today's empty-state pattern (no new component) | — |

No new component. H-Q17 (FilterMenu vs ghost Select for one-choice filters) is still open with the founder; the wireframe draws FilterMenu (its recommended A), which the kit supports in single mode, so this spec uses FilterMenu. Design-system ledger entries (`design-system/enforcement/ledger.json`, `design-system/surfaces.json`) changed in landing B: any new entry for this epic waits until landing B has landed, or goes to that file's owner (CA brief; no two writers).

## Security and User Promises

No tool access, approval, shell rule or focus-area package is touched. The search text is never sent anywhere. Product text follows the omnipus-voice skill (neutral voice, no "contact support").

---

## Behavioral Contract

Primary flows:
- When the List view opens with members, the system shows the search row, the count line and the non-empty groups, collapsed.
- When the search text changes to non-empty, the system shows only matching members and opens every group with a match.
- When a Kind is chosen, the system shows only members of that kind.
- When a card body is activated, the system opens the agent edit side panel for that agent in this workspace.

Error flows:
- When the agents list is loading or failed on first load, the system shows today's placeholder or error state and no search row.
- When a refresh fails with cached data, the system keeps search, filter and groups working on the cached data under today's stale notice.

Boundary conditions:
- When no member matches, the system shows the no-match state and no group headers.
- When a member's agent is unknown, the system lists it under "Agents you chat with", lets search match its id, and does not open the editor for it.

## Edge Cases

- Search text of only spaces: treated as empty (no filtering, no "matching" text).
- Search text that is a full name with different case ("MIA"): matches Mia.
- Search with leading/trailing spaces ("  mia "): trimmed, matches Mia.
- The person collapses a group while a search is active: it stays collapsed until the search text changes again.
- The person clears the search: groups keep their current open/closed state (they do not snap shut under the person's eyes).
- A member is removed while a search is active: counts and the count line update; if it was the last match, the no-match state shows.
- The agents list refreshes while the person types: the text and Kind stay; results update.
- Switching to Graph and back to List: search text, Kind and group state reset (they belong to the List view; see Q2063-1).
- A team of 1 agent: one group with count 1.
- A very large team (200 members): search updates within one frame budget (see Performance Bounds).
- Busy (a membership write runs): ⋯ menus are disabled as today; the card body still opens the editor (opening the editor writes nothing).

## Explicit Non-Behaviors & Safeguards

### Qualitative Prohibitions

- The system must not add a server search, a new endpoint or a new field (CA brief; no contract).
- The system must not change the Graph view, the header row, or the Add agent control in this epic unless the founder answers Q2063-1 B or Q2063-2 B.
- The system must not store search, Kind or group state in the URL, local storage or the server.
- The system must not hide an unknown-id member under the default view (CA trap; TeamListView.tsx unknown-id rule).
- The system must not show two empty closed groups for a search with no match (CA trap).
- The system must not size columns by the window width (CA trap; F19).
- The system must not put a button inside the card button.
- The system must not say "contact support" anywhere.

### Machine-Verifiable Constraints

**Columns (container = the list's own width, not the window)**: < 560 px → 1 column; 560–899 px → 2 columns; ≥ 900 px → 3 columns.

**Overflow**: at container widths 320, 390, 400, 720, 1200 px, no card's scroll width exceeds its client width, the list has no horizontal scrollbar, and an open ⋯ menu's width ≤ its card's width.

**Performance Bounds**: with 200 members, a keystroke in the search field updates the shown cards in ≤ 50 ms (jsdom-independent check in the browser hands-on, measured with performance marks; unit level only asserts correctness).

**Scope Boundaries**: matching covers name, role label and (for unknown members) id; it MUST NOT match model, kind label or workspace names (wireframe: "name and role").

## Integration Boundaries

### Agent editor (app shell)

- **Data in / out**: agent id and workspace id out; nothing back.
- **Contract**: in-app store action `openEditAgentSlideOver(agentId, workspaceId)`; no wire format.
- **On failure**: the editor shows its own load error (unchanged).
- **Development**: real store in unit tests (spy on the action, as `-wu11-agent-profile-reachable.test.tsx` does); real app in hands-on.

### Agents list and workspace record

- **Data in / out**: in only, from the queries `WorkspaceTeamTab` already runs.
- **Contract**: `Agent.yaml`, `Workspace` schema (unchanged).
- **On failure**: today's loading/error/stale states.
- **Development**: fixtures in unit tests; real gateway in hands-on.

---

## Ambiguity Warnings

| # | What's Ambiguous | Likely Agent Assumption | Question to Resolve |
|---|---|---|---|
| 1 | Search and Kind on the Graph view (wireframe draws the row above both views and dims non-matching nodes) | Put the row in the List only | Founder Q2063-1 |
| 2 | Header: wireframe drops "Team & delegation" and has one gold "Add agent" popover (H-Q14 A, H-Q6 A); H-Q14 has no recorded founder answer | Leave the header | Founder Q2063-2 |
| 3 | The CA brief names TeamPanel.tsx; the list is hosted by WorkspaceTeamTab.tsx, and TeamPanel.tsx needs no change | Edit TeamListView.tsx only | CA-1 |
| 4 | Unknown-id member under Kind "Workers" | Hidden (it is filed as a conversation agent) | CA-2 |
| 5 | Empty-state wording: wireframe §7 says "No agents on this team yet" and no repeated Add agent; wireframe row 95 says "Same" as today | Keep today's text (row 95; it is also what `docs/workspaces.md` describes) | Default taken; grill may challenge |
| 6 | Kind-only no-match texts "No workers on this team" / "No conversation agents on this team" are new (the wireframe only draws the search case) | Use these texts | Grill / voice review |
| 7 | Card accessible name "Open <name> in the agent editor" | — | Grill / voice review |
| 8 | Whether a Kind pick (without search) opens the remaining group | Not opened, as the wireframe draws | Default taken (wireframe) |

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

---

## Test-Driven Development Plan

### Test Hierarchy

| Level | Scope | Purpose |
|---|---|---|
| Unit (vitest + Testing Library) | `TeamListView` with fixtures | US-1 to US-4, US-6; matching rules; counts; focus |
| Browser (Playwright, targeted spec) | Team panel at 320/390/400/720/1200 px, docked and full screen | US-5 widths, overflow, menu width, 44 px targets |
| Hands-on (Fly `uat-teamb-2063`) | Real app, real agents | Rows H1–H7 below |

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

Each report has the section "Does it make sense to a person?" (TEAM-RULES). The app needs a working model only so agents exist; no chat is sent, so the model cost is expected to be about $0, reported in the evidence file.

### Test Implementation Order

| Order | Test Name | Level | Traces to BDD Scenario | Description |
|---|---|---|---|---|
| 1 | TeamList groups start collapsed with counts (placeholder) | Unit | Groups start collapsed with counts; Empty kind group is not shown; Unknown member counted | Group headers, counts, `aria-expanded` |
| 2 | TeamList search filters and opens groups (placeholder) | Unit | Search filters and opens matching groups; Search with no match; Search matches an unknown member by id; Dataset A/B | Matching rules |
| 3 | TeamList search Escape and × (placeholder) | Unit | Escape clears; × clears | Focus kept |
| 4 | TeamList kind filter (placeholder) | Unit | Kind filter shows only workers; Kind and search combine; Clear filters; Kind with nothing of that kind | Kind and reset |
| 5 | TeamList card click (placeholder) | Unit | Card click; Enter; ⋯ does not open; Unknown member | Editor opener spy |
| 6 | TeamList states unchanged (placeholder) | Unit | Loading; First-load error; Stale stays searchable; Empty team; Remove inside a group | Regression |
| 7 | Team list widths (placeholder) | Browser | Docked one column; Long name wraps; Menu width; Phone width; Dataset C | Container sizing |

### Test Datasets

#### Dataset A: the 5-agent team (from the wireframe's seed, adapted to real kinds)

| # | Input | Boundary Type | Expected Output | Traces to | Notes |
|---|---|---|---|---|---|
| 1 | Mia (core, role general), Jim (core, role writer), Ada (Main, role analyst) | conversation × 3 | "Agents you chat with 3" | Groups start collapsed | — |
| 2 | Ops (Subagent, role itops), Scout (subagent_3p, role researcher) | worker × 2 | "Workers 2"; Scout's kind "Worker · external program" | Groups start collapsed | external worker label kept |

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
| 3 | name "Averyveryveryverylongagentnamewithoutanyspacesatall1234567890" (60 chars), model of 120 chars | long unbroken text | all text visible, wrapped, no overflow | Long name and model wrap | — |
| 4 | container 899 / 900 px | column boundary | 2 / 3 columns | Docked one column | full screen |
| 5 | 390 px window, touch | phone | panel takes the row; 1 column; no sideways scroll | Phone width | below 680 px takeover |
| 6 | 1440 px window, panel docked 400 px | F19 case | 1 column; menu ≤ card | Docked one column; Menu not wider | the audit's case |

### Regression Test Requirements

| Existing Behaviour | Existing Test | New Regression Test Needed | Notes |
|---|---|---|---|
| Card menu opens the editor | `src/components/workspaces/team/-wu11-agent-profile-reachable.test.tsx` "a Team card menu opens the editor…" | No — the test must first open the "Agents you chat with" group | Test edit authorised only by the lead's brief (HARD-RULES R2) |
| Team card reached in e2e | `tests/e2e/nav-wave1.spec.ts`, `settings-redesign.spec.ts`, `programs.spec.ts`, `export-import-b1.spec.ts`, `xss.spec.ts`, `tool-iteration-limit.spec.ts`, fixture `tests/e2e/fixtures/skills-tools-native.ts` | No — each must open the agent's group (or search for it) before reaching `team-card-*` | Same R2 note; one shared helper in the fixture is the simplest change |
| Team panel recovery and cached refresh | `TeamPanel.loadError.integration.test.tsx`, `TeamPanel.cachedError.integration.test.tsx` | No | They assert names in the **Graph** view and the "Team & delegation" heading; they stay green unless Q2063-2 is answered B (heading removed) |
| Loading/error/stale/empty, Delete everywhere | WU-10 tests | No | Re-run as targeted gates |

---

## Functional Requirements

- **FR-001**: The List view MUST show members in two ListGroups, "Agents you chat with" and "Workers", each with its member count, both collapsed when the view opens.
- **FR-002**: A group with no shown member MUST NOT be rendered.
- **FR-003**: A member whose agent is not in the loaded agents list MUST be listed and counted under "Agents you chat with" and stay removable.
- **FR-004**: The List view MUST show a "Search agents" SearchField above the groups whenever it shows members (not while loading, on first-load error, or for an empty team).
- **FR-005**: Search MUST match, case-insensitively after trimming, the agent name or its role label (ROLE_VOCABULARY), and for an unknown member its id; nothing else.
- **FR-006**: When the search text changes to a non-empty value, every group with at least one match MUST open; the person MAY collapse it again; clearing the text MUST NOT change group open state.
- **FR-007**: Escape in the search field MUST clear non-empty text and keep focus; the × MUST clear and keep focus (kit behaviour, H-Q8 A).
- **FR-008**: The List view MUST offer a FilterMenu "Filter by kind" with "All kinds" (clear), "Conversation agents", "Workers"; the choice MUST combine with search.
- **FR-009**: A polite live count line MUST read "<shown> of <total> agents", plus " matching “<text>”" while search text is non-empty.
- **FR-010**: "Clear filters" MUST show next to the count line while search text or a Kind is active, and in the no-match state; it MUST reset both and move focus to the search field.
- **FR-011**: With no match, the view MUST show "No agents match “<text>”" with "Try a shorter word, or another kind." and Clear filters when search text is non-empty, else "No workers on this team" / "No conversation agents on this team" with Clear filters; and no group headers.
- **FR-012**: Activating a known agent's card body (click, Enter or Space) MUST open the agent edit side panel for that agent and this workspace; the ⋯ button MUST NOT trigger it; an unknown member's card MUST NOT open the editor.
- **FR-013**: Card columns MUST follow the list's own width (FR boundaries in Machine-Verifiable Constraints), never the window width.
- **FR-014**: Name, model and other-workspaces text MUST wrap (no truncation); no card or list MUST overflow horizontally from 320 px up.
- **FR-015**: The ⋯ menu MUST NOT be wider than its card.
- **FR-016**: Each card MUST show the role label, joined to the model line as "<role> · Model <model>" (wireframe agentRow), with today's "needs a model"/"needs a provider" note kept.
- **FR-017**: Loading, first-load error, stale, empty, Remove from this workspace and Delete everywhere MUST behave as today.
- **FR-018**: Every new text MUST follow the omnipus-voice skill and never say "contact support".

## Success Criteria

- **SC-001**: All 26 BDD scenarios have a passing test on the landing commit.
- **SC-002**: Hands-on rows H1–H7 all "yes" on `uat-teamb-2063`, with screenshots, on the exact landing commit.
- **SC-003**: At Dataset C widths, zero cards with scroll width > client width and zero horizontal page scroll.
- **SC-004**: The 6 e2e specs and the fixture that reach team cards pass in the full CI at the cut.
- **SC-005**: test-integrity-audit on the final head: PASS or WARN with no open item.

---

## Reachability

- **Tool registration**: none — no new tool.
- **Screen**: Team side panel (strip button "Team" in a workspace, docked or expanded), List view — `src/components/panel-shell/registry.tsx` → `TeamPanel` → `WorkspaceTeamTab` → `TeamListView`; also the route `/workspaces/:workspaceId/team`, which redirects into the panel.
- **Test plan execution**: unit and browser tests run as targeted `heavy` gates by the test author (RED) and the checker; the full CI at the cut runs everything; hands-on on Fly before the landing request.

## User-facing documentation

| TODO | UI / behaviour change | User-facing page | Matching update |
|---|---|---|---|
| DOC-001 | Groups collapsed with counts; search; Kind filter; Clear filters; no-match states | `docs/workspaces.md`, paragraph "**The Team list.**" | Replace "listed under … have their own Workers section" with the two collapsible groups and counts; add search (name and role), Kind filter, Clear filters and the no-match text |
| DOC-002 | Card click opens the editor | `docs/workspaces.md`, same paragraph | Add: clicking a card (or Enter on it) opens the agent's profile; ⋯ still offers Edit, Remove, Delete everywhere |
| DOC-003 | Role on the card; text wraps | `docs/workspaces.md`, same paragraph | Card lists portrait, name, kind, role and model, other workspaces |

## Traceability Matrix

| Requirement | User Story | BDD Scenario(s) | Test Name(s) | Documentation TODO(s) |
|---|---|---|---|---|
| FR-001 | US-2 | Groups start collapsed with counts; Opening a group shows its cards | test 1 | DOC-001 |
| FR-002 | US-2, US-3 | Empty kind group is not shown; Search filters and opens matching groups | tests 1, 2 | DOC-001 |
| FR-003 | US-2, US-1 | Unknown member counted; Unknown member card is not clickable but removable | tests 1, 5 | none — unchanged behaviour |
| FR-004 | US-3, US-6 | Search filters…; Loading shows placeholders, no search; First-load error, no search; Empty team unchanged | tests 2, 6 | DOC-001 |
| FR-005 | US-3 | Search filters…; Search matches an unknown member by id; Dataset B | test 2 | DOC-001 |
| FR-006 | US-3 | Search filters and opens matching groups; Escape clears the search | tests 2, 3 | DOC-001 |
| FR-007 | US-3 | Escape clears the search; The × clears the search | test 3 | DOC-001 |
| FR-008 | US-4 | Kind filter shows only workers; Kind and search combine | test 4 | DOC-001 |
| FR-009 | US-3, US-4 | Search filters…; Kind filter shows only workers | tests 2, 4 | DOC-001 |
| FR-010 | US-4 | Clear filters resets both and focuses search | test 4 | DOC-001 |
| FR-011 | US-3, US-4 | Search with no match; Kind with nothing of that kind | tests 2, 4 | DOC-001 |
| FR-012 | US-1 | Card click opens the editor; Enter on a focused card; The ⋯ button does not open the editor; Unknown member card… | test 5 | DOC-002 |
| FR-013 | US-5 | Docked panel on a wide window has one column; Dataset C | test 7 | none — layout only, no user-visible rule to document |
| FR-014 | US-5 | Long name and model wrap; Phone width | test 7 | DOC-003 |
| FR-015 | US-5 | Menu not wider than its card | test 7 | none — layout only |
| FR-016 | US-5 | Long name and model wrap (card text) | tests 2, 7 | DOC-003 |
| FR-017 | US-6 | Loading…; First-load error…; Stale data stays searchable; Empty team unchanged; Remove still works inside a group | test 6 | none — unchanged behaviour |
| FR-018 | all | all new-text scenarios | voice review by reviewers | none — wording rule |

**Completeness check**: every FR has a scenario and a test; all 26 scenarios appear; DOC-001..003 are linked.

---

## Parallel map (standing rule 2)

One lane. Landing date: proposed by the PM once the founder answers Q2063-1/Q2063-2 (earliest: 2 working days after start; see Size).

| Lane | Files (writer) | Developer | Test author | Checker | Reviewers |
|---|---|---|---|---|---|
| L1 Team list | `src/components/workspaces/team/TeamListView.tsx` (frontend Opus, sole writer); `docs/workspaces.md` Team list paragraph (frontend Opus drafts) | 1 frontend Opus 5.5 | 1 test author on the normal ladder (GLM first), never the developer's model; owns the new test file `src/components/workspaces/team/TeamListView.wireframe.test.tsx` (name proposed), the browser spec, and the group-opening edits to the -wu11 test, the 6 e2e specs and the e2e fixture | a different instance on a different model from the test author (loads test-integrity-audit) | lane-end reviewers on other models; docs-verifier on a model other than the developer's |

- **Backend: none (exception asked).** The CA finds no backend part; standing rule 1/3 asks for a backend Opus on a screen lane. The PM puts this exception to the founder (CA brief); it is pending.
- **No shared contract file** in this lane.
- **TeamPanel.tsx: not changed** (see CA-1). **WorkspaceTeamTab.tsx: not changed** unless Q2063-1 B or Q2063-2 B; then it joins L1 with the same Opus as sole writer, and the graph files (`TeamGraphView.tsx`, `WorkspaceTeamGraph.tsx`) would overlap #2061 (Mac squad): one owner, or #2061 first.
- **Design-system ledger**: no entry expected; any needed entry waits for landing B (CA).
- **Owner team**: the epic body says Team C (Q158 A: "Team C takes #2063 after Office"); this spec was written by Team B on the lead's brief. The PM confirms the owner.

## Size (answer to the CA's "8 to 10 units looks high")

Units below are working hours of one agent.

| Work | Hours | Why it takes this long |
|---|---|---|
| Developer (frontend Opus): TeamListView changes (search row, Kind, groups, count line, no-match, card button, container columns, wrapping, menu width) + docs paragraph | 4 | One file, about 150–200 changed lines, three kit parts already built |
| Test author: new unit tests (26 scenarios, datasets) + browser width spec | 3 | Datasets B and C are most of it |
| Test author: open-the-group edits to existing tests | 1.5 | **The hidden cost:** collapsed-by-default groups hide every card, so 6 e2e specs, 1 e2e fixture and 1 unit test that reach `team-card-*` fail until they open the group; each must be edited and re-run |
| Checker (CHECK with audit) | 1.5 | — |
| Hands-on on Fly (tester + validator, H1–H7) | 2 | instance build, two people, screenshots |
| Reviewers at lane end, fixes | 1.5 | — |
| **Total** | **≈ 13.5 agent-hours** | spread over 4–5 roles |

Bottom line: the CA is right that the **developer** part is small (about 4 h, well under 8–10). The 8–10 estimate in the epic was the whole package; most of it is tests and the hands-on check, and the single biggest surprise is the test churn caused by collapsed groups. Elapsed time with the roles working in sequence (developer and test author side by side): about **1 working day** (20 productive hours) after start, plus the full CI and landing queue. Q2063-1 B adds about 4 developer hours and 2 test hours and creates the #2061 overlap; Q2063-2 B adds about 2 developer hours and 1 test hour (and breaks the "Team & delegation" heading assertion in `TeamPanel.loadError.integration.test.tsx`).

## Open questions

### For the founder (founder-questions JSON)

```json
[
  {
    "id": "Q2063-1",
    "title": "Team list: search and Kind filter on the Graph view too?",
    "context": "The new Team search and Kind filter fix the list. The wireframe also draws them above the Graph view, where agents that do not match are dimmed. Adding them to the Graph changes two more files that the team-graph zoom fix (#2061, Mac squad) is also changing, so one of the two would wait for the other.",
    "options": [
      {"text": "A: List view only", "description": "Smallest change, no overlap with #2061, ready about one day after start. The Graph keeps showing every agent.", "recommended": true},
      {"text": "B: List and Graph, as the wireframe draws", "description": "Matches the wireframe fully; about 6 more hours and #2061 must land first or be owned by the same developer."}
    ],
    "from_agent": "Team B lead",
    "asked_at": "2026-12-10T19:22:42Z",
    "source": "https://github.com/elicify-ai/omnipus/issues/2063"
  },
  {
    "id": "Q2063-2",
    "title": "Team header: one gold Add agent button in this epic?",
    "context": "The wireframe also changes the Team header: the 'Team & delegation' title goes, and one gold 'Add agent' button opens the same picker in List and Graph (question H-Q14, which has no recorded answer). Today List has an 'Add agent' menu with two choices and Graph its own picker. This is outside the four items in the epic.",
    "options": [
      {"text": "A: Keep today's header in this epic", "description": "Epic stays small and on time; the header change waits for a later epic with H-Q14 answered.", "recommended": true},
      {"text": "B: Include the header change now", "description": "Screen matches the wireframe in one go; about 3 more hours, one more file, and two existing tests change."}
    ],
    "from_agent": "Team B lead",
    "asked_at": "2026-12-10T19:22:42Z",
    "source": "https://github.com/elicify-ai/omnipus/issues/2063"
  }
]
```

The backend exception to standing rule 1 is not repeated here: the PM already carries it to the founder (CA brief).

### For the Chief Architect

- **CA-1 (files):** The brief names TeamListView.tsx and TeamPanel.tsx. TeamPanel.tsx only resolves the workspace and wraps `WorkspaceTeamTab.tsx`, which hosts the header and the List/Graph switch. With Q2063-1 A and Q2063-2 A, the only product file is TeamListView.tsx; TeamPanel.tsx and its two integration tests are not touched (they check the Graph view). Confirm the file set, and that #2061 does not need TeamPanel.tsx either.
- **CA-2 (unknown member and Kind):** An unknown member is filed under "Agents you chat with" (today's rule). Proposed: it shows under "All kinds" and "Conversation agents", is hidden under "Workers", and is always found by searching its id. Alternative: show it under every Kind. Which?

## Assumptions

- The founder's Q148 B covers the List view items the epic lists (groups, search, Kind, wrapping) and the card click (Q149); the large graph is #2061 (Q154 A). Items beyond those are asked, not assumed.
- S-Q12 A (every grouped list starts collapsed, founder 2026-11-19) applies to the Team groups, as the wireframe states.
- H-Q17 is unanswered; FilterMenu (its recommended A, as drawn) is used.
- Today's empty-state and error texts stay (wireframe row 95 "Same").
- No section of the template was removed; Contract Changes and API and Data state "none" with the reason.

## Clarifications

### 2026-12-10

- Q: Which file hosts the list? -> A: `WorkspaceTeamTab.tsx` hosts it; `TeamPanel.tsx` wraps that (read at `f3b441f55`); CA-1 asks to confirm.
- Q: Do groups start collapsed? -> A: yes, S-Q12 A and wireframe `teamList` note.
- Q: What does search cover? -> A: name and role (wireframe design-notes §3 problem 4); unknown member by id added for the CA trap.
