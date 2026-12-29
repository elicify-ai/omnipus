// useSlashMenu — partitioned slash-command + skill palette for the chat
// composer (FR-005/FR-006/FR-009/FR-014/D9/R3), plus the ghost-text hint
// shown after selecting a skill. Extracted out of OmnipusComposer's
// ~862-line body (Wave 3 structural refactor) — behavior is unchanged, only
// ownership moved.
//
// Also owns the `@` agent-mention menu — a second leading-character trigger
// that reuses this hook's plumbing rather than living in a parallel hook,
// because this hook is already the single owner of the composer's text
// mirror AND the menu's keyboard nav; a second hook would need to duplicate
// both (and would race this one for the mirror) to add its own trigger. The
// two triggers are mutually exclusive by construction — `inputValue` cannot
// simultaneously start with "/" and "@" — so `slashItems` simply swaps its
// source list depending on which (if either) fired.
//
// The mention menu was restored by founder decision 2026-10-11 Q1 B ("clone
// the skill and slash command picker and fill it with a different list, the
// agent names"), reversing spec FR-007's cutover for ADDRESSING ONLY. The
// one behaviour change vs the pre-cutover menu (FR-029, no in-chat handover):
// selecting an agent does NOT switch the active agent or chat — it inserts
// the exact text `@<Agent name> ` into the composer, and the recipient is
// derived from that leading prefix at SEND time
// (src/lib/recipientAddress.ts + src/store/chat/recipientSend.ts).
//
// Owns the composer's text mirror (`inputValue`) — AssistantUI's
// `composerRuntime` is the actual source of truth for what gets sent, but
// this hook needs a React-reactive copy of the current text to: gate
// whether the menu should be showing (`inputValue.startsWith('/')` or
// `startsWith('@')`), decide whether the ghost-text overlay should render,
// and filter the palette. Every place that needs to change the composer's
// text (selecting a command/skill/agent, running a client command, the
// plain onChange handler) goes through this hook's actions so
// `composerRuntime.setText(...)` and the local mirror never drift apart —
// see each action below.
//
// The `/cancel` client command needs to drive the Stop button's visual
// state, which is owned by the sibling `useCancelState` hook — the caller
// wires that hook's cancel function (since ADR-20260928 D9, the
// self-confirming tree cancel) in as a parameter rather than this hook
// reaching across to import it, keeping the two hooks independently
// testable.

import { useEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent } from 'react'
import { useQuery } from '@tanstack/react-query'
import { generateId } from '@/lib/constants'
import { fetchCommands, fetchSkills } from '@/lib/api'
import type { SlashCommand, Skill, Agent } from '@/lib/api'
import type { ChatMessage } from '@/store/chat'
import { useUiStore } from '@/store/ui'
import { useSessionStore } from '@/store/session'
import { blockSendForWorkspaceEntry } from '@/store/session/workspaceSendGate'
import { useChatAgents } from '@/hooks/useChatAgents'
import { parseAddressedAgent } from '@/lib/recipientAddress'
import { logDiagnostic } from '@/lib/telemetry'
import { runWebEffortCommand } from '@/lib/effort/chatEffortChoice'

// ── Slash/skill/agent palette item shape ────────────────────────────────────

export interface SlashItem {
  key: string
  label: string
  description: string
  section: 'commands' | 'skills' | 'agents'
  argumentHint?: string
  /** Agent-row-only (section === 'agents') — the agent itself, for the render layer's AgentMark. */
  agent?: Agent
  onSelect: () => void
}

export interface UseSlashMenuParams {
  isStreaming: boolean
  isReplaying: boolean
  /** Agent removed / gave-up-reconnect / replaying / disconnected — see OmnipusComposer's `inputEnabled`. */
  inputEnabled: boolean
  composerRuntime: SlashComposer
  appendMessage: (message: ChatMessage) => void
  /** `/stop` is one existing Stop/Esc activation, including its 3 s confirmation window. */
  activateStop: (typed?: TypedCommand) => void
  /**
   * `/cancel` delegates here. ADR-20260928 D9: `/cancel` is ITSELF the
   * Stop-all confirmation — the caller wires the self-confirming tree
   * cancel (`useCancelState`'s `cancelAllTreeScoped`, one invocation → one
   * `scope: "tree"` frame) into this parameter. The historical name comes
   * from when `/cancel` shared the local Escape handler's
   * single-session variant; the semantics changed with the stop-all
   * scoping, the stable name keeps the hook's callers (and its test
   * constructors) unchanged.
   */
  cancelIfStreaming: (typed?: TypedCommand) => void
  /**
   * D9: asks the caller to send the dedicated RedirectFrame for the current
   * chat (the frame never touches message intake, which is what lets a
   * redirect execute mid-stream). #1428 step 2 (spec 4.6.1, AL-1): the hook
   * passes the instruction and the typed command as captured at the submit
   * event; the caller builds the frame through bound-send.ts and owns the
   * transport and its visible outcome.
   *
   * Required, consistent with its sibling transport `cancelIfStreaming`
   * (architect adjudication F2, 2026-10-02): one required and one optional
   * transport in the same command family is arbitrary, and requiredness
   * means a caller that omits the wiring fails at compile time. The send
   * line still calls it DIRECTLY — not `?.` — and the runtime guard below
   * stays as a defensive invariant for malformed untyped runtime calls.
   */
  sendRedirectFrame: (instruction: string, typed: TypedCommand) => void
  /**
   * #1428 step 2 (spec 4.6.1): the session binding's capture of the chat a
   * typed command belongs to. A command held while the command list loads is
   * flushed only if that chat is still open; otherwise it is handed to
   * `refuseSwitched` with its key and text. `sendHeld` sends a held submit
   * that turned out to be a message with its text frozen at the submit, when
   * the box was edited meanwhile (the edit stays as the newer draft).
   * Absent: no capture (no binding).
   */
  origin?: {
    capture: () => string
    refuseSwitched: (key: string, text: string) => void
    sendHeld: (key: string, text: string) => void
  }
}

/** #1428 step 2 (spec 4.5 rule 6): the composer surface the slash menu writes to. */
export interface SlashComposer {
  getState: () => { text?: string }
  setText: (text: string) => void
  send: () => void
  subscribe: (callback: () => void) => () => void
}

/** #1428 step 2 (spec 4.7): a typed command as captured at its submit event. */
export interface TypedCommand {
  text: string
  originKey: string
}

export interface UseSlashMenuResult {
  /**
   * Mirrors the composer's current text. Exposed read-only — needed by the
   * ghost-text render check and as `interceptClientCommand`'s fallback
   * source of truth when `composerRuntime.getState().text` is nullish.
   */
  inputValue: string
  slashOpen: boolean
  slashHighlight: number
  shouldShowSlash: boolean
  slashItems: SlashItem[]
  /**
   * True when `fetchCommands('web')` errored. The palette still renders
   * (the synthetic client-only `/sessions` entry and any skills survive), but
   * every backend-served command is silently missing — the caller should
   * surface a "Commands unavailable" row rather than letting the gap pass
   * unnoticed. `shouldShowSlash` accounts for this: it stays true even when
   * `slashItems` is otherwise empty, so the error row has somewhere to
   * render.
   */
  commandsError: boolean
  /** D9: true when the input is exactly "/skills" — Commands section (and its error row) are hidden while this filter is active. */
  isSkillsFilter: boolean
  /**
   * True when the input starts with "@" (leading position, same gate as the
   * slash trigger) — `slashItems` is agent rows only while this is true.
   * Restored by founder decision 2026-10-11 Q1 B (was stubbed to a constant
   * false by the FR-007 cutover). Selection never switches the agent — see
   * the file header.
   */
  isMentionMode: boolean
  /**
   * Deferred item 3: how many MATCHING skills exist beyond the 8-row cap
   * (0 when the filtered set fits within the cap, or when the Skills
   * section isn't showing at all). The cap silently hid this count before —
   * the caller renders a "+N more — keep typing to narrow" footer row when
   * this is nonzero, so a user typing a broad filter (e.g. bare "/") knows
   * there's more to narrow toward instead of assuming those 8 are everything.
   */
  skillsHiddenCount: number
  /** The "@" mention menu's own version of `skillsHiddenCount` — how many matching agents exist beyond the 8-row cap. */
  agentsHiddenCount: number
  /**
   * The just-selected agent's display name, set the instant a mention row is
   * selected — null before any selection has happened. The OLD menu's
   * announcement said "Now chatting with X" because selection switched the
   * chat; the restored menu never switches (FR-029), and the caller renders
   * this as "Message addressed to X" in the sr-only aria-live region so the
   * selection's only effect (the composer text) is announced to screen-reader
   * users.
   */
  mentionAnnouncement: string | null
  /**
   * Set while the "@" list is open and the team it comes from could not be
   * read again, so the list may be out of date.
   */
  teamRefreshFailure?: { retry: () => void; keepMenuOpen: () => void }
  /** True when the ghost-text overlay should render (value is exactly `/<skillId> ` right after that skill was selected from the menu). */
  showGhostText: boolean
  /** The ghost text to display — the skill's argument_hint if it declared one, else the generic placeholder. */
  ghostText: string
  /** Composer textarea onChange — updates the mirror, clears a stale ghost, and opens/closes the menu on the leading "/" or "@" (the mention trigger is back — founder decision 2026-10-11 Q1 B). */
  onInputChange: (val: string) => void
  /** Composer textarea onBlur — clears ghost text and closes the menu (delayed so a mouseDown on a menu item fires first). */
  onInputBlur: () => void
  /** Menu item onMouseEnter — moves the keyboard highlight to the hovered item. */
  onHoverItem: (index: number) => void
  /**
   * ArrowUp/ArrowDown/Enter-select/Escape-close — no-ops when the menu
   * isn't showing. Enter-blocked-while-streaming is handled by the caller
   * BEFORE this (ChatScreen.handleKeyDown's `isStreaming` guard). Escape is
   * different (J.1 correction, bugfixes3 sign-off): when the menu is open,
   * ChatScreen.handleKeyDown now routes Escape here FIRST — menu-close wins
   * over stream-cancel — and only falls through to its own cancel-Escape
   * branch on a SECOND Escape, once this hook's own Escape branch (below)
   * has already closed the menu. See ChatScreen.handleKeyDown's Fix 3 doc
   * comment for the full precedence rationale.
   */
  handleKeyDown: (e: ReactKeyboardEvent) => void
  /**
   * Send-path interception: if the composer's current text is exactly a
   * client-delivery slash command, runs it locally and returns true — caller must
   * preventDefault() so the message never reaches the backend. Makes typing
   * the command and pressing Enter behave identically to selecting it
   * from the palette. `/clear` is a server command (FR-030/031): this returns
   * false for it so the text is sent, and it never starts a chat. A retired
   * `/new` submit returns true after a visible refusal — the SPA must not
   * send it (WC-1) and must not swallow it.
   *
   * ALSO returns true — WITHOUT running anything — for any "/"-prefixed text
   * submitted while the command list's first fetch is still in flight. The
   * submit is parked and replayed automatically once the list lands (as the
   * client command it turns out to be, or as an ordinary message if it
   * isn't). Callers must therefore keep treating `true` as "I have taken
   * responsibility for this submit; do not dispatch it" — which is what all
   * three of them already do — rather than as "a command just ran". Without
   * this, a command typed a fraction of a second too early resolved against
   * an empty list and was dispatched to the LLM as chat text; see the
   * readiness gate's own comment in the implementation.
   */
  interceptClientCommand: () => boolean
}

const GHOST_TEXT_PLACEHOLDER = '<message>'

// Deferred item 3: both capped sections (skills, agents) cap at this many
// visible rows — kept as a single named constant so the render layer
// (composer/ComposerMenu.tsx) and this hook's hidden-count math can't drift
// apart.
// Exported (Cap-footer copy fix, gate 2 LOW): ChatScreen.tsx's footer-copy
// derivation ("Showing 8 of N skills" in the /skills special-filter state)
// also needs this exact number — importing it there keeps the two
// permanently in lockstep instead of a second hardcoded `8` that could
// silently drift from this one.
export const SECTION_CAP = 8

// Redirect replaces the CURRENT chat's turn, whether root or helper. Invalid
// instructions and unresolved session targets still refuse visibly.
const STOP_REDIRECT_USAGE =
  'Usage: `/stop-redirect <instruction>` — stops this chat\'s current turn and continues it with your new instruction. The instruction text is required; whitespace alone is not an instruction.'
const STOP_REDIRECT_NO_SESSION =
  '`/stop-redirect` could not resolve the current chat — no active session is attached. Re-open the chat and try again.'

// Root-cause fix (cancel-cross-channel T24a investigation, sendfile-fix):
// the composer's `inputEnabled` (ChatScreen.tsx) depends only on the WS
// being connected — never on this hook's own `['commands','web']` query
// having resolved — so a fast typed "/new"+Enter (or any other client
// command) right after the composer becomes usable can race ahead of that
// separate REST fetch. Before this fix, `interceptClientCommand` could only
// recognize a client command by name-matching the FETCHED `commands` list
// (`allCommands` below); during that ordinary, transient "hasn't resolved
// yet" window `commands` is still `[]`, the lookup failed, the caller never
// called `preventDefault()`, and the literal text (e.g. "/new") was sent to
// the backend as an ordinary chat message — silently minting/continuing a
// session under whatever agent was active at that moment, discarding a
// subsequent agent switch once the (now-stale) ack for that phantom message
// arrived and re-synced the picker.
//
// Fixed via a readiness gate + deferred flush (see `commandsFirstLoadPending`,
// `deferredSlashSubmitRef`, and `interceptClientCommand` below) rather than a
// hardcoded client-command name list: while the first fetch is in flight, a
// slash submit that misses the FETCHED list is held (intercepted, never sent
// to the backend) instead of guessed at, and replayed for real the instant
// the list resolves — see the "interceptClientCommand readiness gate" tests.

// Deferred item 4: prefix-then-substring matching, shared by all three
// sections (commands/skills/agents) so "@assist" can find "Code Assistant"
// the same way "/assist" can find a "/assistant-setup" command or an
// "Assistant Tools" skill — prefix-only matching (the pre-existing
// behavior) missed anything where the typed text wasn't the very start of
// the name.
type MatchRank = 'prefix' | 'substring' | 'none'

/**
 * A client-delivery command resolved from a typed composer string, plus the
 * argument text when the command takes one. Produced by `resolveClientCommand`.
 */
interface ResolvedClientCommand {
  command: SlashCommand
  /**
   * For an argument-bearing client command (D9 "/stop-redirect
   * <instruction>"): everything after the label, trimmed at both ends
   * (JS trim is Unicode-aware — NBSP/em-space separators don't survive).
   * Internal spacing and multibyte content are untouched. '' for an
   * exact-label match.
   */
  argument: string
}

/** Case-insensitive: `text` either starts with, contains, or doesn't contain `lowerFilter` (already lowercased). */
function matchRank(text: string, lowerFilter: string): MatchRank {
  const lowerText = text.toLowerCase()
  if (lowerText.startsWith(lowerFilter)) return 'prefix'
  if (lowerText.includes(lowerFilter)) return 'substring'
  return 'none'
}

/**
 * Partitions `items` into [prefix matches, substring-only matches] and
 * concatenates — prefix matches rank above substring matches, and the
 * RELATIVE ORDER of `items` is preserved within each rank (callers that want
 * alphabetical ordering pre-sort `items` by name before calling this; see
 * `visibleSkillMenuItems`/`agentItems` below — commands deliberately do NOT
 * pre-sort, preserving API order within each rank instead).
 *
 * An empty filter always matches everything, returned in the input's
 * original order — this preserves the pre-existing "bare '/' or '@' shows
 * everything unranked" behavior exactly (ranking a no-op filter would be
 * meaningless: every item would tie at 'prefix').
 */
function rankByFilter<T>(items: T[], filter: string, getRank: (item: T, lowerFilter: string) => MatchRank): T[] {
  if (filter === '') return items
  const lowerFilter = filter.toLowerCase()
  const prefixMatches: T[] = []
  const substringMatches: T[] = []
  for (const item of items) {
    const rank = getRank(item, lowerFilter)
    if (rank === 'prefix') prefixMatches.push(item)
    else if (rank === 'substring') substringMatches.push(item)
  }
  return [...prefixMatches, ...substringMatches]
}

// Extracted from useSlashMenu (pure relocation, 2026-10-02): the D9 branches
// grew the hook function past its grandfathered function-size ceiling
// (scripts/budgets/functions.txt pins useSlashMenu). The body is
// byte-identical to the pre-extraction nested function; the variables it
// closed over are now passed explicitly as `deps`.
// runClientCommand — shared handler for client-delivery slash commands.
// Called both from palette selection (executeSlashCommand) and from the
// send-path interception so that typing a local command and pressing Enter
// converges with selecting it from the palette. `/clear` is not a local
// command: the server table decides, and both paths send it.
//
// `argument` carries the text after an argument-bearing client command's
// label (D9 "/stop-redirect <instruction>"), already trimmed of the
// separating whitespace by resolveClientCommand. '' for every bare
// command.
//
// Returns true when the command was handled (caller must NOT send the
// text), false when the name is not a known client command (caller
// should fall through to inserting as text — Issue 3 fallback).
// The server command table owns /clear (FR-030/031, U10b — DeliveryAgent:
// the server executes it from the message text, one handler for palette,
// typed and channel use). The SPA lists whatever the server returns and
// sends /clear verbatim; it does not run it and does not start a chat
// for it.
const SERVER_RUN_COMMAND_NAMES = new Set(['clear'])

function isServerRunCommand(command: SlashCommand): boolean {
  if (SERVER_RUN_COMMAND_NAMES.has(command.name.toLowerCase())) return true
  return (command.aliases ?? []).some((alias) => SERVER_RUN_COMMAND_NAMES.has(alias.toLowerCase()))
}

// WC-1 (founder, 2026-10-09): /new is retired. The server does not register
// or expose it (no hidden alias), and the SPA MUST NOT send it to the server.
// D7 (squad nav-agent-row-menu-20261011) additionally removed the sidebar's
// new-chat entry, so there is currently NO ordinary UI action that starts an
// extra chat — the capability stays in code, but the reply must not promise
// an access point that does not exist (CR F9). A typed /new therefore cannot
// be sent (forbidden), cannot start a session (the retired behavior), and
// must not be silently swallowed — so it is refused here: the composer is
// cleared and a visible system reply says so and names /clear.
const RETIRED_COMMAND_NAMES = new Set(['new'])

const NEW_RETIREMENT_REPLY =
  "/new no longer exists, and there is currently no sidebar entry to start an extra chat. Use /clear to clear this chat's context — the conversation and its history are kept."

/**
 * True when a trimmed composer text invokes a retired command. The server's
 * command grammar splits the command token on ANY whitespace — tab, newline
 * and non-breaking-space separators are retired-command invocations too,
 * exactly like an ordinary space; a word merely STARTING with the name
 * ("/newspaper") is not.
 */
function isRetiredCommandSubmit(trimmed: string): boolean {
  for (const name of RETIRED_COMMAND_NAMES) {
    if (new RegExp(`^/${name}(?:\\s|$)`, 'i').test(trimmed)) return true
  }
  return false
}

/** The server's command list with retired names removed — the palette and /help both consume this. */
function withoutRetiredCommands(commands: SlashCommand[]): SlashCommand[] {
  return commands.filter((cmd) => !RETIRED_COMMAND_NAMES.has(cmd.name.toLowerCase()))
}

/**
 * Send the composer unless the workspace-entry gate refuses. The runtime empties
 * the composer before the store's own guard runs, so the refusal must come first
 * and leave the draft in place (#1428 item 3).
 */
function sendComposerUnlessBlocked(composerRuntime: SlashComposer): void {
  if (blockSendForWorkspaceEntry('send')) return
  composerRuntime.send()
}

/** The server-run command ("/clear"): same refusal, before the draft is replaced by the label. */
function sendServerRunCommand(composerRuntime: SlashComposer, label: string, setInputValue: (value: string) => void): void {
  if (blockSendForWorkspaceEntry('send')) return
  composerRuntime.setText(label)
  setInputValue(label)
  composerRuntime.send()
}

/**
 * A held submit whose box was edited, with no draft binding to send the
 * frozen text through: the latest text is acted on, after the SAME WC-1
 * retirement check an immediate submit gets (a held submit edited to "/new"
 * never reaches the wire; review round 1, F4).
 */
function flushUnboundEdited(composerRuntime: SlashComposer, setInputValue: (value: string) => void, appendMessage: (message: ChatMessage) => void): void {
  const latest = (composerRuntime.getState().text ?? '').trim()
  if (latest === '') return
  if (isRetiredCommandSubmit(latest)) {
    composerRuntime.setText('')
    setInputValue('')
    refuseRetiredCommand(appendMessage)
    return
  }
  sendComposerUnlessBlocked(composerRuntime)
}

function refuseRetiredCommand(appendMessage: (message: ChatMessage) => void): void {
  appendMessage({
    id: generateId(),
    role: 'system',
    content: NEW_RETIREMENT_REPLY,
    timestamp: new Date().toISOString(),
    status: 'done',
  })
}

// Merge frontend-only client commands with the backend-served list so the
// synthetic entries participate in palette filtering, /help, and the
// send-path interception identically to a real backend command.
// /sessions is web-client-only: opens the Sessions view (the same one the
// sidebar search icon opens) in its default 'sessions' mode. There is no
// /resume alias — a typed /resume does not resolve here.
// /workspace is a second web-client-only entry, next to /sessions: opens the
// SAME SearchModal instance but in its 'workspaces' mode (openWorkspaceSwitcher,
// ui store) — ALL workspaces listed, session groups collapsed by default,
// ArrowUp/Down walks workspace headers, Enter switches (SearchModal
// WorkspaceHeader's switch arrow / handleSwitchWorkspace). Session-search
// enhancement, user-approved. Note: a hidden BACKEND command literally
// named "switch" exists — unrelated, untouched; this entry is a distinct
// client-only name/delivery.
//
// Extracted out of the hook body (pure relocation, 2026-10-10 — same move
// runClientSlashCommand made) so the hook function stays within its
// grandfathered function-size budget; the list it builds is byte-identical.
const SYNTHETIC_WEB_COMMANDS: SlashCommand[] = [
  {
    name: 'sessions',
    label: '/sessions',
    description: 'Open Sessions — search across all workspaces',
    delivery: 'client',
    available_while_streaming: true,
  },
  {
    name: 'workspace',
    label: '/workspace',
    description: 'Switch workspace — arrows to pick, Enter to switch',
    delivery: 'client',
    available_while_streaming: true,
  },
]

function withSyntheticWebCommands(serverCommands: SlashCommand[]): SlashCommand[] {
  return [...SYNTHETIC_WEB_COMMANDS, ...serverCommands]
}

interface ClientCommandDeps {
  allCommands: SlashCommand[]
  appendMessage: UseSlashMenuParams['appendMessage']
  activateStop: UseSlashMenuParams['activateStop']
  cancelIfStreaming: UseSlashMenuParams['cancelIfStreaming']
  sendRedirectFrame: UseSlashMenuParams['sendRedirectFrame']
  composerRuntime: SlashComposer
  setInputValue: (value: string) => void
  setSlashOpen: (open: boolean) => void
  typed?: TypedCommand
}

function runClientSlashCommand(name: string, argument: string, deps: ClientCommandDeps): boolean {
  const { allCommands, appendMessage, activateStop, cancelIfStreaming, sendRedirectFrame, composerRuntime, setInputValue, setSlashOpen, typed } = deps
  // /clear is not handled here (and /new — retired — is refused before this
  // function is ever reached). Selecting or typing /clear sends the server
  // command; this function never starts a chat for it.

  if (name === 'help') {
    // US-4/AC-2: help text is the command list the server returned, plus the
    // web-only entries. No tip about "@". /clear appears only then. A
    // retired command is filtered even from a stale server's list — the SPA
    // never offers /new, in the palette or here.
    // The system line draws its text as written, so the help text is plain:
    // a Markdown mark here would show up as a raw character.
    const helpLines = withoutRetiredCommands(allCommands)
      .map((c) => `- ${c.label} — ${c.description}`)
      .join('\n')
    const helpText = `Omnipus commands:\n${helpLines}\n\nTips:\n- Press Enter to send, Shift+Enter for newline\n- Click tool call headers to expand/collapse details\n- Hover over messages to copy them`
    appendMessage({
      id: generateId(),
      role: 'system',
      content: helpText,
      timestamp: new Date().toISOString(),
      status: 'done',
    })
    return true
  }

  if (name === 'model') {
    // US-4/AC-2: open the model selector in the composer card
    // (composer/ModelPicker.tsx).
    // Setting modelSelectorOpen=true drives the controlled Popover in
    // ModelSelector without the user having to click it directly. Per A4:
    // web-only client action; opens the chat model selector, not the
    // server agent default.
    useUiStore.getState().setModelSelectorOpen(true)
    return true
  }

  if (name === 'effort') {
    // Effort levels FR-023 / S-41: web /effort is handled here (delivery
    // client, like /model): it sets this conversation's effort shown on the
    // composer chip, replies locally and sends nothing to the server.
    runWebEffortCommand(argument, appendMessage)
    return true
  }

  if (name === 'agents') {
    // /agents still sets the ui flag. The composer picker that used to open
    // on it is gone (FR-007); nothing in the composer reads the flag.
    useUiStore.getState().setAgentSelectorOpen(true)
    return true
  }

  if (name === 'skills') {
    // D9: set input to "/skills" to trigger the skills-only filter in the
    // menu. The menu handles this: when inputValue === "/skills",
    // isSkillsFilter is true and only the Skills section shows. Re-open
    // the menu after the clear.
    composerRuntime.setText('/skills')
    setInputValue('/skills')
    setSlashOpen(true)
    return true
  }

  if (name === 'cancel') {
    // ADR-20260928 D9: /cancel is itself the Stop-all confirmation — one
    // invocation sends exactly one scope:"tree" cancel frame (the server
    // stops this session and its descendants, never up or sideways). No
    // confirmation window, no second activation. The caller wires the
    // tree-scoped cancel into this (historically named) parameter — see
    // UseSlashMenuParams.cancelIfStreaming.
    cancelIfStreaming(typed)
    return true
  }

  if (name === 'stop') {
    // Founder 2026-10-06: exactly one Stop/Esc activation, not /cancel's
    // immediate tree stop. Reuse its label and 3 s confirmation window.
    activateStop(typed)
    return true
  }

  if (name === 'stop-redirect') {
    // Founder 2026-10-06: redirect THIS chat's turn in any chat, not a
    // separate helper target. The dedicated frame still bypasses intake.
    // Usage gate: an empty instruction (bare command, or whitespace-only —
    // JS .trim() is Unicode-aware, so NBSP/em-space-only residue is empty)
    // replies usage and changes nothing: no frame, no message, no stop.
    if (argument === '') {
      appendMessage({
        id: generateId(),
        role: 'system',
        content: STOP_REDIRECT_USAGE,
        timestamp: new Date().toISOString(),
        status: 'done',
      })
      return true
    }

    // Target the CURRENTLY OPEN session (#955), root or helper. Read fresh
    // from the store in this write path, never a render-captured value.
    const sessionId = useSessionStore.getState().activeSessionId
    if (!sessionId) {
      appendMessage({
        id: generateId(),
        role: 'system',
        content: STOP_REDIRECT_NO_SESSION,
        timestamp: new Date().toISOString(),
        status: 'done',
      })
      return true
    }

    // Exactly one frame, exactly the generated shape — type, session_id,
    // instruction and nothing else (no scope property exists on
    // RedirectFrame; the schema's additionalProperties:false). The
    // instruction is delivered verbatim after the command parse (trimmed
    // at both ends above, internal spacing and multibyte content intact).
    // The caller's sendRedirectFrame owns the transport and surfaces a
    // visible error if the send fails — nothing here swallows one.
    //
    // Required in the type, but kept as a defensive runtime invariant: a
    // malformed untyped runtime call (plain JS) can still reach this line
    // with no transport — fail LOUDLY (never `?.`; a silently dropped
    // redirect would leave this chat's turn running while the UI pretends
    // it redirected).
    if (!sendRedirectFrame) {
      throw new Error(
        'useSlashMenu: /stop-redirect reached the send path with no sendRedirectFrame transport.',
      )
    }
    sendRedirectFrame(argument, typed ?? { text: `/stop-redirect ${argument}`, originKey: sessionId })
    return true
  }

  if (name === 'sessions') {
    // Web-only: open the Sessions view to pick a session — same single
    // instance the sidebar icon opens. /resume is not an alias (FR-007).
    useUiStore.getState().openSearchModal()
    return true
  }

  if (name === 'workspace') {
    // Web-only: open the SAME SearchModal instance /sessions opens, but in
    // its 'workspaces' mode — ALL workspaces listed, ArrowUp/Down walks
    // workspace headers, Enter switches (SearchModal's handleSwitchWorkspace,
    // same as clicking a group header's switch arrow), not a dedicated
    // picker of its own.
    useUiStore.getState().openWorkspaceSwitcher()
    return true
  }

  // Issue 3 fallback: unknown client command — do NOT silently drop.
  // Return false so the caller inserts it as text rather than clearing
  // the composer.
  return false
}

export function useSlashMenu(params: UseSlashMenuParams): UseSlashMenuResult {
  const { isStreaming, isReplaying, inputEnabled, composerRuntime, appendMessage } = params
  const { activateStop, cancelIfStreaming, sendRedirectFrame, origin } = params

  const [inputValue, setInputValue] = useState('')
  const [slashOpen, setSlashOpen] = useState(false)
  const [slashHighlight, setSlashHighlight] = useState(0)
  // Ghost text after skill selection — shown when value is exactly
  // `/<skill-id> `. F3-frontend: also store the skill's argument_hint so
  // the ghost can show it instead of the generic `<message>` when the
  // skill declares one.
  const [ghostSkillId, setGhostSkillId] = useState<string | null>(null)
  const [ghostArgumentHint, setGhostArgumentHint] = useState<string | null>(null)
  // SD-C7/R3: same ghost mechanism as skills, generalized for a
  // `delivery: agent` SLASH COMMAND (e.g. `/goal`) that declares an
  // `argument_hint` (contract row C16, Wave 0). Kept as a SEPARATE pair of
  // state vars rather than reusing ghostSkillId/ghostArgumentHint because the
  // two construct their "does the current text still match?" check
  // differently: a skill's stored id has no leading slash (`/${id} `), while
  // a command's `label` already includes it (`${label} `) — conflating them
  // would require a discriminant anyway, so two clearly-named pairs is
  // simpler than one pair plus a kind flag.
  const [ghostCommandLabel, setGhostCommandLabel] = useState<string | null>(null)
  const [ghostCommandArgumentHint, setGhostCommandArgumentHint] = useState<string | null>(null)
  // Fix A (bugfixes3 sign-off) — ref mirror of `ghostSkillId`, kept current
  // every render (not inside an effect). The composerRuntime subscription
  // effect below is registered once per `composerRuntime` identity, not
  // once per render, so its callback can't close over a same-render
  // `ghostSkillId` the way `onInputChange` (called directly from the
  // textarea's onChange) safely can — it would go stale the moment
  // `ghostSkillId` changed without the composer identity also changing.
  // Reading through a ref sidesteps that without forcing a
  // resubscribe/unsubscribe pair on every ghost-text change.
  const ghostSkillIdRef = useRef(ghostSkillId)
  ghostSkillIdRef.current = ghostSkillId
  // Same ref-mirror rationale as ghostSkillIdRef, for the command ghost pair.
  const ghostCommandLabelRef = useRef(ghostCommandLabel)
  ghostCommandLabelRef.current = ghostCommandLabel
  // Fix 2: the just-selected mention agent's name — see
  // mentionAnnouncement's doc comment on UseSlashMenuResult.
  const [mentionAnnouncement, setMentionAnnouncement] = useState<string | null>(null)

  // #472 root-cause fix (trace-evidenced slash-menu self-close race) — the
  // pending timer id `onInputBlur` schedules below (setTimeout(closeSlash,
  // 150)). A Playwright trace on `cancel-cross-channel.spec.ts` T24a caught
  // the exact failure mode this ref exists to prevent: the palette opened on
  // "/new" (passed a `toBeVisible` check, listbox + option in the DOM), then
  // the ENTIRE listbox vanished ~15ms later with the composer's text
  // unchanged the whole time (still exactly "/new") and nothing afterward
  // re-running `onInputChange` to reopen it — so the next `.click()` hung
  // until timeout.
  //
  // Mechanism: `onInputBlur` fires (e.g. from an agent-picker interaction
  // immediately before the "/new" step) and schedules a close 150ms out —
  // deliberately delayed so a mousedown-select on a menu item can beat it
  // (see that test coverage below). But the timer is fire-and-forget: if the
  // input instead just REGAINS focus and the user types a brand-new
  // "/"-prefixed value before those 150ms elapse — exactly
  // `input.click(); input.pressSequentially('/new')` in the real test, or
  // any real click-back-in-and-type — the timer has no idea a fresh menu
  // opened in the meantime. It fires anyway and closes THAT menu, even
  // though nothing about the CURRENT state warrants a close (no new blur,
  // no selection, text still slash-prefixed). That is "an unrelated state
  // settle closes a freshly-opened menu" precisely: the settle here is a
  // stale timer whose triggering blur is no longer current reality.
  //
  // Fix: track the pending timer's id and cancel it the instant the input
  // proves it's focused and being actively driven again — a keystroke
  // (`onInputChange`) or a menu keydown (`handleKeyDown`) can only fire
  // while the element has focus, so either one is unambiguous proof the
  // blur that scheduled this timer no longer describes reality. This
  // removes the causal close outright rather than widening the delay or
  // debouncing it — a longer delay would only move the race, not close it.
  const blurCloseTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  // Cancel a pending blur-close timer on unmount so it never fires
  // setState after the hook is gone.
  useEffect(() => {
    return () => {
      if (blurCloseTimeoutRef.current !== null) {
        clearTimeout(blurCloseTimeoutRef.current)
      }
    }
  }, [])

  function keepMenuOpen() {
    if (blurCloseTimeoutRef.current === null) return
    clearTimeout(blurCloseTimeoutRef.current)
    blurCloseTimeoutRef.current = null
  }

  // US-4 / FR-008: fetch the web-surface command list from the single
  // source of truth. On error the palette shows nothing crash-wise (per
  // integration boundary spec) — `commandsError` lets the caller render a
  // visible "Commands unavailable" row instead of a silent empty gap
  // (LOW S8).
  // `isLoading` (React Query v5: `isPending && isFetching`) is true ONLY
  // while the very first fetch of this list is in flight — it is false both
  // before the query is enabled (`enabled: inputEnabled` ⇒ `fetchStatus:
  // 'idle'`) and during any later background refetch, where `commands`
  // already holds a usable list. That is exactly the window in which
  // `allCommands` is a LIE: it holds only the two synthetic client-only
  // entries, so every backend-served command (`/new`, `/help`, `/cancel`, …)
  // looks like "not a command" to the send-path interception below. See
  // `commandsFirstLoadPending`'s use in `interceptClientCommand`.
  const { data: commands = [], isError: commandsError, isLoading: commandsFirstLoadPending } = useQuery<SlashCommand[]>({
    queryKey: ['commands', 'web'],
    queryFn: () => fetchCommands('web'),
    staleTime: 60_000,
    enabled: inputEnabled,
  })

  const allCommands: SlashCommand[] = withSyntheticWebCommands(commands)

  // Skills query: always enabled when input is enabled (not gated on
  // skill-arg mode). staleTime of 60s matches the commands query — skills
  // change rarely.
  const { data: skills = [] } = useQuery<Skill[]>({
    queryKey: ['skills'],
    queryFn: () => fetchSkills(),
    staleTime: 60_000,
    enabled: inputEnabled,
  })

  // Fix A (bugfixes3 sign-off — resolves a reviewer split on whether the
  // Send BUTTON's click path goes through ComposerPrimitive.Root's
  // onSubmit): verified against node_modules/@assistant-ui/react/dist/
  // utils/createActionButton.js + primitives/composer/ComposerSend.js —
  // ComposerPrimitive.Send renders a plain `type="button"` whose onClick
  // calls `composer.send()` DIRECTLY (via useComposerSend's callback), NOT
  // `form.requestSubmit()`. A mouse click on Send therefore NEVER fires
  // ComposerPrimitive.Root's onSubmit (ChatScreen.tsx) — the isStreaming
  // guard, `interceptClientCommand()`, and the Fix-4 mirror resync that
  // live there only ever ran on a keyboard Enter submit. AssistantUI's
  // composerRuntime clears its own text on a successful send either way,
  // WITHOUT dispatching a synthetic onChange for the textarea, so a
  // click-Send left `inputValue` above holding the just-sent text with
  // nothing downstream to correct it (a subsequent ArrowDown then read the
  // stale mirror and reopened the full "@" menu over a visually-empty
  // input).
  //
  // Rather than patch the click-Send path specifically, subscribe directly
  // to the runtime so the mirror is self-healing against ANY out-of-band
  // clear — not just this one — the instant the runtime's own text
  // diverges from what this hook believes it is. Registered once per
  // `composerRuntime` identity (assistant-ui hands back a stable runtime
  // object for the lifetime of a composer), so the callback below cannot
  // rely on this render's closures for anything that changes between
  // renders: `ghostSkillIdRef` (kept fresh every render, above) stands in
  // for `ghostSkillId`; everything else it touches is a useState setter,
  // which React guarantees is referentially stable.
  useEffect(() => {
    return composerRuntime.subscribe(() => {
      const runtimeText = composerRuntime.getState().text ?? ''
      setInputValue((mirrored) => (mirrored === runtimeText ? mirrored : runtimeText))
      const currentGhostSkillId = ghostSkillIdRef.current
      if (currentGhostSkillId && runtimeText !== `/${currentGhostSkillId} `) {
        setGhostSkillId(null)
        setGhostArgumentHint(null)
      }
      const currentGhostCommandLabel = ghostCommandLabelRef.current
      if (currentGhostCommandLabel && runtimeText !== `${currentGhostCommandLabel} `) {
        setGhostCommandLabel(null)
        setGhostCommandArgumentHint(null)
      }
      // #472 investigation note: this closeSlash call was also audited as a
      // candidate for the self-close race. Ruled out for the observed
      // trace (composer text unchanged at "/new" throughout): `getState()`
      // reads straight through to the live composer core on every call
      // (verified against @assistant-ui/core's ThreadComposerRuntimeImpl /
      // LazyMemoizeSubject — no caching of a stale prior snapshot), so
      // `runtimeText` here always reflects the actual current text, not a
      // lagging one — this branch only closes when the text has genuinely
      // stopped being "/"- or "@"-prefixed. Separately confirmed (same
      // source read) that the underlying core's `subscribe` fires on ANY of
      // ~12 composer fields changing (attachments, isEditing, runConfig,
      // role, queue, …), not just `text` — so this callback re-derives
      // open/closed state more often than "the text changed." That is a
      // real but DIFFERENT and narrower risk than #472 (it could in theory
      // re-open a menu the user just explicitly Escaped, if an unrelated
      // field changes before any further keystroke) and is left alone here
      // — fixing it is out of this task's scope (a close race, not a
      // reopen race) and not evidenced in the #472 trace.
      if (runtimeText.startsWith('/') || runtimeText.startsWith('@')) {
        setSlashOpen(true)
      } else {
        closeSlash()
      }
    })

  }, [composerRuntime])

  // FR-005: partitioned slash menu — Commands + Skills sections. Triggered
  // when input starts with "/" (no old skill-arg gate).
  const menuFilter = (() => {
    if (!inputValue.startsWith('/') || isReplaying || !inputEnabled) return null
    return inputValue.slice(1).toLowerCase() // the text after "/"
  })()

  // Mirrors menuFilter for the "@" trigger — leading position only, same
  // isReplaying/inputEnabled gate. "hello @x" must NOT trigger: only a
  // leading "@" (index 0 of the raw input) opens the mention menu. Restored
  // by founder decision 2026-10-11 Q1 B.
  const mentionFilter = (() => {
    if (!inputValue.startsWith('@') || isReplaying || !inputEnabled) return null
    return inputValue.slice(1).toLowerCase() // the text after "@"
  })()

  const isSkillsFilter = menuFilter === 'skills'
  const isMentionMode = mentionFilter !== null

  // Mention candidates: the SAME agent list and scoping the composer surfaces
  // elsewhere (useChatAgents — the ready, non-worker, chat-eligible,
  // workspace-scoped list), with one restored-menu difference: the agent that
  // OWNS the current chat is excluded — addressing yourself is meaningless,
  // and selection no longer switches agents (FR-029), so there is no
  // active-agent marker either.
  // Reactive slice only (Fix 5): activeAgentId is the one session-store field
  // this hook reads reactively; everything else is used as the hook returns it.
  const { chatAgents, teamRefreshFailed, retryTeamRefresh } = useChatAgents()
  const activeAgentId = useSessionStore((s) => s.activeAgentId)
  const mentionCandidates = useMemo(
    () =>
      chatAgents.filter((agent) => agent.id !== activeAgentId),
    [chatAgents, activeAgentId],
  )

  // Sorted by name (localeCompare) BEFORE ranking/capping — same rationale as
  // sortedSkills: deterministic cap survivors, alphabetical reads within a
  // rank. Memoized on the candidates' identity so the sort runs once per
  // agents-list change, not once per composer keystroke.
  const sortedAgents = useMemo(
    () => [...mentionCandidates].sort((a, b) => a.name.localeCompare(b.name)),
    [mentionCandidates],
  )
  // NAME only — no id clause (Fix 7, unchanged from the pre-cutover menu):
  // user-created agent ids are UUIDs/arbitrary, so matching the id too would
  // surface agents whose visible name has nothing to do with what was typed.
  const matchedAgents: Agent[] = (() => {
    if (mentionFilter === null) return []
    return rankByFilter(sortedAgents, mentionFilter, (a, lf) => matchRank(a.name, lf))
  })()
  // Overflow count for the "@" menu's own "+N more" footer.
  const agentsHiddenCount = Math.max(0, matchedAgents.length - SECTION_CAP)
  const agentItems: SlashItem[] = matchedAgents.slice(0, SECTION_CAP).map((agent) => ({
    key: agent.id,
    label: `@${agent.name}`,
    description: agent.description || agent.model || '',
    section: 'agents' as const,
    agent,
    onSelect: () => selectMentionAgent(agent),
  }))


  // Commands section — hidden when typing "/skills" (D9)
  //
  // Deferred item 4: prefix-then-substring ranking via rankByFilter, keeping
  // allCommands' own API order within each rank (no alphabetical pre-sort —
  // commands are a short, developer-authored, backend-ordered list; unlike
  // skills/agents there is no cap to make a stable pre-sort load-bearing).
  const visibleCommandItems: SlashItem[] = (() => {
    if (menuFilter === null || isSkillsFilter) return []
    // WC-1: a retired command (/new) is never offered, even against a stale
    // server that still lists it — the SPA filters it from the palette the
    // same way the compliant server's table already omits it.
    const listed = withoutRetiredCommands(allCommands)
    const all = rankByFilter(listed, menuFilter, (cmd, lf) => matchRank(cmd.label.slice(1), lf))
    const filtered = isStreaming ? all.filter((cmd) => cmd.available_while_streaming === true) : all
    return filtered.map((cmd) => ({
      key: cmd.label,
      label: cmd.label,
      description: cmd.description,
      section: 'commands' as const,
      // SD-C7/R3: surface the command's argument_hint as row help text, same
      // as skills — `/goal` shows `<condition>` instead of no hint at all.
      argumentHint: cmd.argument_hint,
      onSelect: () => executeSlashCommand(cmd.label),
    }))
  })()

  // Skills section — always shown when "/" typed, unless empty.
  //
  // Deferred item 3: sorted by name (localeCompare) BEFORE ranking/capping,
  // so which 8 survive the cap is deterministic rather than API-order luck,
  // and matches within a rank read alphabetically.
  // Deferred item 4: prefix-then-substring ranking (still against id OR
  // name, same two fields as before — only the matching STRENGTH changed,
  // not which fields are checked).
  // Perf (gate 5 LOW): memoized on `skills` identity, not recomputed on
  // every composer render. This localeCompare sort previously ran
  // unconditionally — including on renders where inputValue doesn't even
  // start with "/" (e.g. every keystroke of a normal chat message) — for a
  // result (`matchedSkills`) that the very next line discards unread
  // whenever `menuFilter === null`. `skills` only gets a new array identity
  // when the `['skills']` query actually refetches (staleTime 60s), so this
  // now sorts once per minute-ish instead of once per keystroke.
  const sortedSkills = useMemo(
    () => [...skills].sort((a, b) => a.name.localeCompare(b.name)),
    [skills],
  )
  const matchedSkills: Skill[] = (() => {
    if (menuFilter === null) return []
    const lower = isSkillsFilter ? '' : menuFilter
    return rankByFilter(sortedSkills, lower, (s, lf) => {
      const idRank = matchRank(s.id, lf)
      const nameRank = matchRank(s.name, lf)
      if (idRank === 'prefix' || nameRank === 'prefix') return 'prefix'
      if (idRank === 'substring' || nameRank === 'substring') return 'substring'
      return 'none'
    })
  })()
  // Deferred item 3: expose the overflow count so the caller can render a
  // "+N more" footer instead of silently hiding it — see ChatScreen.tsx's
  // slash-menu-footer render block.
  const skillsHiddenCount = Math.max(0, matchedSkills.length - SECTION_CAP)
  const visibleSkillMenuItems: SlashItem[] = matchedSkills.slice(0, SECTION_CAP).map((s) => {
    // F3-frontend/FR-014/R3: the skill's argument_hint drives the menu
    // help text and the inline ghost (Skill.argument_hint is on the
    // generated wire type).
    const argHint: string | undefined = s.argument_hint
    return {
      key: s.id,
      label: `/${s.id}`,
      description: s.name + (s.description ? ` — ${s.description}` : ''),
      section: 'skills' as const,
      argumentHint: argHint,
      onSelect: () => completeSkillName(s.id, argHint),
    }
  })

  // Unified list for keyboard nav. The "/" and "@" triggers are mutually
  // exclusive (inputValue can't start with both characters at once), so
  // mention mode simply swaps in agentItems as the whole list rather than
  // concatenating — commands/skills never mix with agent rows.
  const slashItems: SlashItem[] = isMentionMode
    ? agentItems
    : [...visibleCommandItems, ...visibleSkillMenuItems]
  // LOW S8: keep the menu open on a commands-query error even when it would
  // otherwise have zero items (e.g. no skills match either) — the caller's
  // "Commands unavailable" row needs somewhere to render. `menuFilter !==
  // null` reuses the same gate (starts with "/", not replaying, enabled) so
  // this never opens the menu for reasons unrelated to a "/" being typed —
  // in particular, it must NOT fire in mention mode: a commands-fetch error
  // has nothing to do with "@" and must not force that menu open when zero
  // agents match. `slashItems.length > 0` alone already covers "agents
  // matched" for mention mode, since agentItems IS slashItems there.
  const shouldShowSlash =
    (slashItems.length > 0 || (commandsError && menuFilter !== null)) && !isReplaying && inputEnabled

  // Reset highlight to 0 when the visible list changes (length or content)
  // so the cursor never points out-of-bounds as the filter narrows.
  const slashItemKeys = slashItems.map((i) => i.key).join(',')
  useEffect(() => { setSlashHighlight(0) }, [slashItemKeys])

  // #472 audit of every call site: a direct DOM event handler reacting to
  // something the user just did (a keystroke that no longer starts with
  // "/"/"@", an explicit Escape, an explicit item selection), the
  // composerRuntime-subscribe reconciliation above (reads the live core
  // fresh every time — see that call site's own note), or the
  // blurCloseTimeoutRef-guarded delayed blur-close below — see that ref's
  // own comment for the one call site that used to fire for reasons
  // divorced from current reality, and how it's now cancelled the instant
  // the input proves it's in active use again.
  function closeSlash() {
    setSlashOpen(false)
    setSlashHighlight(0)
  }

  // runClientCommand — thin per-render adapter over runClientSlashCommand
  // (module scope: extracted to bring this hook back under its grandfathered
  // function-size ceiling). Plain function, deliberately NOT useCallback, and
  // the deps object is rebuilt on every call — the module function receives
  // THIS render's values, the same closure semantics the pre-extraction
  // nested function had (see the "Deliberately NOT wrapped in useCallback"
  // note on interceptClientCommand below).
  function runClientCommand(name: string, argument = '', typed?: TypedCommand): boolean {
    return runClientSlashCommand(name, argument, {
      typed,
      allCommands,
      appendMessage,
      activateStop,
      cancelIfStreaming,
      sendRedirectFrame,
      composerRuntime,
      setInputValue,
      setSlashOpen,
    })
  }

  // executeSlashCommand — called when the user selects a palette entry.
  // `label` is the full label string from the SlashCommand (e.g. "/new").
  // FR-009 (as extended by D9): dispatch by `delivery` and argument:
  //   - 'client', bare       → run the local handler via runClientCommand;
  //                            do NOT send.
  //   - 'client' with an
  //     argument_hint        → complete "/label " into the composer (same
  //                            flow as 'agent'): the argument must be typed
  //                            before the send-path interception parses and
  //                            runs it ("/stop-redirect <instruction>").
  //   - 'agent'              → insert the label as text into the composer so
  //                            the user can complete it and forward it via
  //                            the message frame on send.
  function executeSlashCommand(label: string) {
    closeSlash()

    // Look up the full command definition by label to get the name + delivery.
    // Aliases (e.g. "clear" for "/new") never appear as separate palette
    // entries, but match here too so a caller resolving a typed alias label
    // still finds the real definition. LOW S7/C3: lowercase both sides —
    // commands are ASCII, so a caller-resolved label of a different case
    // (e.g. from a typed "/NEW") must still match the canonical entry.
    const labelLower = label.toLowerCase()
    const aliasLower = label.slice(1).toLowerCase()
    const def = allCommands.find(
      (c) => c.label.toLowerCase() === labelLower || c.aliases?.some((a) => a.toLowerCase() === aliasLower),
    )

    if (!def) {
      // Unknown label (shouldn't happen with API-driven palette, but be safe).
      return
    }

    // WC-1: /new is retired — a stale server table listing it must not put a
    // sendable row here either. Refuse visibly; never run, never send.
    if (RETIRED_COMMAND_NAMES.has(def.name.toLowerCase())) {
      composerRuntime.setText('')
      setInputValue('')
      refuseRetiredCommand(appendMessage)
      return
    }

    // /clear belongs to the server table. Selecting it sends that label; it
    // does not run locally and does not start a chat.
    if (isServerRunCommand(def)) {
      sendServerRunCommand(composerRuntime, def.label, setInputValue)
      return
    }

    // An argument-bearing command completes into the composer instead of
    // running: agent-delivery commands always need their text sent as a
    // message, and — since D9 — a client-delivery command that DECLARES an
    // argument_hint ("/stop-redirect <instruction>") needs its argument
    // typed before the send-path interception can parse and run it.
    // Completing both through the same "/label " + ghost-hint flow keeps
    // one interaction convention for "this command wants more text": bare
    // client commands ("/new", "/cancel", …) still run immediately below.
    if (def.delivery === 'agent' || (def.delivery === 'client' && def.argument_hint)) {
      // Insert "/name " as text so the user can complete it and send.
      composerRuntime.setText(`${def.label} `)
      setInputValue(`${def.label} `)
      // SD-C7/R3: show the command's argument_hint as ghost text (e.g.
      // `/goal ` → `<condition>`) when it declares one, reusing the same
      // ghost-overlay render path as skills (ChatScreen.tsx's `showGhostText`/
      // `ghostText`). Falls back to no ghost (generic `<message>` placeholder
      // is shown by the render layer) when the command has no argument_hint.
      if (def.argument_hint) {
        setGhostCommandLabel(def.label)
        setGhostCommandArgumentHint(def.argument_hint)
      } else {
        setGhostCommandLabel(null)
        setGhostCommandArgumentHint(null)
      }
      return
    }

    // delivery === 'client': clear the composer then run the handler. #1428 step 2
    // (spec 4.7): a pick is a typed command; it keeps the box text and its key.
    const picked = { text: (composerRuntime.getState().text ?? '').trim() || def.label, originKey: origin?.capture() ?? '' }
    composerRuntime.setText('')
    setInputValue('')
    const handled = runClientCommand(def.name, '', picked)
    if (!handled) {
      // Issue 3: unknown client command — insert text so it isn't silently lost.
      composerRuntime.setText(`${def.label} `)
      setInputValue(`${def.label} `)
    }
  }

  // completeSkillName — called when the user selects a skill from the
  // partitioned skill menu. Sets the input to `/<id> ` and shows ghost
  // text. Accepts the skill's argument_hint so the ghost shows it instead
  // of the generic `<message>` when the skill declares one (FR-006/R3).
  function completeSkillName(id: string, argumentHint?: string) {
    const text = `/${id} `
    composerRuntime.setText(text)
    setInputValue(text)
    setGhostSkillId(id)
    setGhostArgumentHint(argumentHint ?? null)
    closeSlash()
  }

  // selectMentionAgent — called when the user selects an agent from the "@"
  // mention menu (Enter or click). Restored by founder decision 2026-10-11
  // Q1 B with the ONE behaviour change (FR-029, no in-chat handover): the
  // selection NEVER touches the session store — no setActiveSession, no
  // selectAgent — the chat stays exactly where it is. Instead it replaces
  // the leading "@<typed>" with the exact text `@<Agent name> ` (the
  // mention menu only ever opens on a leading "@", so replacing the whole
  // text IS replacing the leading prefix), which marks that agent as the
  // message's recipient: the recipient is derived from this exact prefix at
  // SEND time (src/store/chat/recipientSend.ts →
  // src/lib/recipientAddress.ts) and rides the WS MessageFrame together
  // with the chat's session_id. The @-text itself travels verbatim in the
  // content; editing or deleting the prefix before sending simply sends no
  // recipient (the derivation is not sticky — it re-runs from the text on
  // every send).
  //
  // Unlike the pre-cutover menu there is nothing to reconcile with
  // AgentPicker: no store write means no external-switch drift, and the
  // announcement (Fix 2) never goes stale.
  function selectMentionAgent(agent: Agent) {
    const text = `@${agent.name} `
    composerRuntime.setText(text)
    setInputValue(text)
    closeSlash()
    // Fix 2 (a11y), restated for the restored menu: the selection's only
    // effect is the composer text, which screen readers do not announce on
    // change — the caller renders this name in the sr-only aria-live region.
    setMentionAnnouncement(agent.name)
  }

  // Send-path interception: before AssistantUI's onNew fires, check if the
  // trimmed input is exactly a client-delivery slash command. If it is, run
  // it locally and prevent the message from reaching the backend. `/new` and
  // `/clear` are server commands, so typing them is not a local command and
  // the text is sent.
  //
  // Deliberately NOT wrapped in useCallback: it (transitively, via
  // runClientCommand) closes over appendMessage/cancelAllTreeScoped,
  // neither of which is guaranteed referentially stable
  // across renders (cancelAllTreeScoped's dependencies rebind whenever
  // isStreaming toggles — see useCancelState). None of this hook's
  // returned functions are consumed by a memoized child or an effect
  // dependency list, so there is no performance case for memoizing them —
  // only a staleness risk from an incomplete dependency array. A plain
  // function always closes over the current render's values, matching the
  // original (pre-extraction) composer's own behavior exactly.
  // Resolves a trimmed, "/"-prefixed composer string to its client-delivery
  // command definition — plus the argument text when the command takes one —
  // or null. Shared by `interceptClientCommand` and the deferred-flush effect
  // below so both can never disagree about what counts as a client command.
  //
  // LOW S7/C3: lowercase both sides — commands are ASCII, so "/Clear" or
  // "/NEW" + Enter must resolve identically to the canonical-case form
  // instead of silently falling through to the LLM as chat text.
  function resolveClientCommand(trimmed: string): ResolvedClientCommand | null {
    const trimmedLower = trimmed.toLowerCase()
    const typedNameLower = trimmed.slice(1).toLowerCase()
    // Exact match first — the historical behavior, unchanged in precedence:
    // a bare "/stop-redirect" is the command with an EMPTY argument (usage
    // reply), not a prefix of something else.
    const exact = allCommands.find(
      (c) => c.delivery === 'client' && (c.label.toLowerCase() === trimmedLower || c.aliases?.some((a) => a.toLowerCase() === typedNameLower)),
    )
    if (exact) {
      // Server-owned /clear is an ordinary message, not a local command.
      if (isServerRunCommand(exact)) return null
      return { command: exact, argument: '' }
    }
    // D9: an argument-bearing client command — the command's label followed
    // by whitespace, the remainder being the instruction ("/stop-redirect
    // focus on the failing tests"). Matched only against the canonical
    // label: client-delivery commands carry no aliases (D9/F-20; the old
    // {clear}-alias row was retired with /new in WC-1), so an
    // alias-with-argument grammar would be an invention. Restricted to
    // commands that DECLARE an argument_hint — a bare client command
    // followed by text ("/cancel foo") is NOT a command match;
    // it stays whatever it always was (the readiness gate / not-a-command).
    const withArg = allCommands.find((c) => {
      if (c.delivery !== 'client' || !c.argument_hint || isServerRunCommand(c)) return false
      const labelLower = c.label.toLowerCase()
      if (!trimmedLower.startsWith(labelLower)) return false
      const rest = trimmed.slice(c.label.length)
      // The label must end at a word boundary — "/stop-redirectfoo" is not
      // "/stop-redirect". Whitespace (Unicode-aware, same class .trim()
      // strips) is the separator; without it there is no argument grammar.
      return rest.length > 0 && /^\s/.test(rest)
    })
    if (!withArg) return null
    return { command: withArg, argument: trimmed.slice(withArg.label.length).trim() }
  }

  // A slash submit that arrived before the command list had loaded, parked
  // until it does (see the readiness gate in `interceptClientCommand` and
  // the flush effect below). A ref, not state: setting it must not trigger a
  // render, and it has to survive the renders that happen while the query
  // resolves.
  const deferredSlashSubmitRef = useRef<{ key: string; text: string } | null>(null)

  function interceptClientCommand(): boolean {
    const currentText = composerRuntime.getState().text ?? inputValue
    const trimmed = currentText.trim()
    if (!trimmed.startsWith('/')) return false
    // WC-1: a retired command is refused before anything else — it must
    // never reach the wire (the SPA MUST NOT send /new), never start a
    // session (the retired behavior), and never be silently swallowed.
    // Unconditional on the command list's load state: the retirement is a
    // founder ruling, not a table row this client would have to fetch first.
    if (isRetiredCommandSubmit(trimmed)) {
      composerRuntime.setText('')
      setInputValue('')
      refuseRetiredCommand(appendMessage)
      return true
    }
    const resolved = resolveClientCommand(trimmed)
    if (!resolved) {
      // READINESS GATE. A miss means one of two very different things, and
      // conflating them is what let a correctly-typed command escape to the
      // LLM as chat: either this genuinely isn't a command (a skill, or
      // "/zzz"), or the command list simply hasn't arrived yet. While the
      // first fetch is in flight the answer is unknowable — `allCommands`
      // holds only the two synthetic client-only entries — so "not found"
      // must be read as NOT READY, never as NOT A COMMAND.
      //
      // Observed for real (CI trace): `GET /api/v1/commands` issued at
      // t=3424ms, "/new" submitted at t=3660ms. The lookup missed, this
      // function returned false, and the raw "/new" was dispatched to the
      // backend as a user message — which then answered it as a SERVER-side
      // command ("Chat history cleared!") and persisted "/new" into the
      // transcript. Typing a command a fraction of a second too early
      // silently took a different code path than the same keystrokes a
      // moment later.
      //
      // So: hold the submit (return true ⇒ every caller preventDefaults and
      // nothing is dispatched) and park it. The flush effect below replays
      // it the instant the list resolves — as the client command it always
      // was, or, if it turns out not to be one, as the ordinary message it
      // always was. Nothing is dropped and nothing is guessed at; the user
      // pays a wait bounded by the fetch that was already in flight.
      if (commandsFirstLoadPending) {
        deferredSlashSubmitRef.current = { key: origin?.capture() ?? '', text: currentText }
        // Length only — never the text itself (it is user content).
        logDiagnostic('slashSubmitHeldForCommandList', { textLength: trimmed.length })
        return true
      }
      return false
    }
    composerRuntime.setText('')
    setInputValue('')
    runClientCommand(resolved.command.name, resolved.argument, { text: trimmed, originKey: origin?.capture() ?? '' })
    return true
  }

  // Flush of the held slash submit above, once the command list has landed.
  //
  // #1428 step 2 (spec 4.6.1, 4.6.2): the held submission is frozen at the
  // original submit. Its text is what runs or is sent; an edit of the same
  // draft made while the list was in flight is a newer draft and stays in the
  // box. Eligibility is checked here, at the flush. Runs only on a
  // `commandsFirstLoadPending` transition, and the ref is cleared before
  // dispatch so a re-render cannot double-fire it.
  //
  // #472 investigation note: this effect was named as the OTHER candidate
  // for the slash-menu self-close race. Confirmed it is NOT one for the
  // "just typing, never submitted" shape the race actually has: the early
  // `return` on the next line means it does NOTHING unless a submit was
  // ACTUALLY deferred (`deferredSlashSubmitRef.current`), which only ever
  // becomes true from a real Enter press while the first fetch was still in
  // flight (see `interceptClientCommand`'s readiness gate above) — never
  // from typing alone. It also only runs once per mount (`isLoading` can
  // only go true->false a single time per React Query lifetime; a later
  // background refetch never re-triggers `isLoading`), so by the time a
  // command is already resolvable in the palette (proving the first fetch
  // already landed), this effect's one-shot transition is long past and
  // cannot fire again. Pinned by the "ruled-out suspects" tests in
  // useSlashMenu.test.ts.
  useEffect(() => {
    if (commandsFirstLoadPending) return
    const held = deferredSlashSubmitRef.current
    if (!held) return
    deferredSlashSubmitRef.current = null
    if (origin && origin.capture() !== held.key) return origin.refuseSwitched(held.key, held.text)
    const frozen = held.text.trim()
    const current = (composerRuntime.getState().text ?? '').trim()
    const unchanged = current === frozen
    const resolved = resolveClientCommand(frozen)
    if (resolved) {
      if (unchanged) {
        composerRuntime.setText('')
        setInputValue('')
      }
      runClientCommand(resolved.command.name, resolved.argument, { text: frozen, originKey: held.key })
      return
    }
    // Not a client command after all (a skill, an agent-delivery command, or
    // plain text that happens to start with "/"): complete the send the user
    // asked for. With the box unchanged that is the composer's own send
    // (`composerRuntime.send()`, where every submit path converges); the gate
    // may have closed while the list was in flight, and then the draft stays.
    if (unchanged) return sendComposerUnlessBlocked(composerRuntime)
    if (origin) return origin.sendHeld(held.key, frozen)
    flushUnboundEdited(composerRuntime, setInputValue, appendMessage)
  }, [commandsFirstLoadPending])

  function onInputChange(val: string) {
    // #472 hardening: a keystroke is unambiguous proof the input is focused
    // and being driven right now — cancel any still-pending blur-close timer
    // (see blurCloseTimeoutRef's own comment) so it cannot fire later and
    // close a menu this very keystroke just opened or is keeping open.
    keepMenuOpen()
    setInputValue(val)
    // Clear ghost if value no longer exactly matches `/<ghostSkillId> `
    if (ghostSkillId && val !== `/${ghostSkillId} `) {
      setGhostSkillId(null)
      setGhostArgumentHint(null)
    }
    // Same clearing rule for a command ghost (SD-C7).
    if (ghostCommandLabel && val !== `${ghostCommandLabel} `) {
      setGhostCommandLabel(null)
      setGhostCommandArgumentHint(null)
    }
    // Leading "/" opens the command/skill palette; a leading "@" opens the
    // agent-mention menu again (founder decision 2026-10-11 Q1 B, restoring
    // what the FR-007 cutover removed). Only a LEADING character opens —
    // "hello @x" is ordinary composer text.
    if (val.startsWith('/') || val.startsWith('@')) {
      setSlashOpen(true)
    } else {
      closeSlash()
    }
  }

  function onInputBlur() {
    // Delay so mouseDown on slash item fires first
    setGhostSkillId(null)
    setGhostArgumentHint(null)
    setGhostCommandLabel(null)
    setGhostCommandArgumentHint(null)
    // #472 hardening: replace, never stack, a pending blur-close timer — a
    // second blur before the first's 150ms elapses (e.g. blur, quick
    // refocus-then-reblur) must not leave two timers racing to close the
    // same menu independently.
    keepMenuOpen()
    blurCloseTimeoutRef.current = setTimeout(() => {
      blurCloseTimeoutRef.current = null
      closeSlash()
    }, 150)
  }

  function onHoverItem(index: number) {
    setSlashHighlight(index)
  }

  // Shown above the list, and also without a match, when there is no list.
  const teamRefreshFailure = teamRefreshFailed && isMentionMode && (slashItems.length > 0 || !parseAddressedAgent(inputValue, mentionCandidates)) ? { retry: retryTeamRefresh, keepMenuOpen } : undefined

  function handleKeyDown(e: ReactKeyboardEvent) {
    if (!shouldShowSlash && !teamRefreshFailure) return

    // #472 hardening: a keydown the menu is actually handling can only fire
    // while the input has focus, same rationale as onInputChange above — any
    // earlier blur's pending close timer is now stale and must not be left
    // to fire later and undo whatever this keydown does (e.g. reopening via
    // ArrowDown, or just keeping the menu open while the user navigates it).
    keepMenuOpen()

    // Fix D (bugfixes3 sign-off): shouldShowSlash stays true even when
    // slashItems is empty (the LOW S8 commandsError carve-out — see
    // shouldShowSlash's own comment above), which happens for real in
    // slash mode when the commands query has errored AND the typed prefix
    // matches no skill either (e.g. "/nomatch" — the "Commands
    // unavailable"-row-only menu). With zero items: ArrowUp/Down computed
    // `% 0` (NaN highlight), and Enter called preventDefault() then
    // no-op'd — the user could not send until Escape. There is nothing to
    // navigate or select, so skip straight to the Escape branch below;
    // Enter deliberately does NOT preventDefault here, so it falls through
    // to the caller's normal submit path instead of silently swallowing
    // the keystroke.
    if (slashItems.length === 0) {
      if (e.key === 'Escape') closeSlash()
      return
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setSlashHighlight((h) => (h + 1) % slashItems.length)
      setSlashOpen(true)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setSlashHighlight((h) => (h - 1 + slashItems.length) % slashItems.length)
      setSlashOpen(true)
    } else if (e.key === 'Enter' && slashOpen && !e.shiftKey && !e.nativeEvent?.isComposing) {
      // Fix 8: Shift+Enter is universally "insert a newline" in this
      // composer (and everywhere else) — intercepting it to select from the
      // menu instead silently ate the newline and wiped/mutated multiline
      // drafts that happened to start with "/" or "@". Falls through to the
      // textarea's native handling: the newline gets inserted, and the
      // menu's filter re-runs on the next onChange against text that now
      // contains that embedded "\n" — since no command/skill/agent name
      // ever contains a newline, that almost always matches nothing, so
      // the menu typically CLOSES rather than staying open and refiltering
      // (J.2 correction, bugfixes3 sign-off). That's fine: the user is
      // mid-multiline-draft at that point, not browsing the palette.
      //
      // Fix C (bugfixes3 sign-off): also bail while an IME composition is
      // in progress (`e.nativeEvent.isComposing`) — the Enter that COMMITS
      // a CJK/Japanese/Korean composition must never be read as "select
      // the highlighted row," or it silently selects an agent/command and
      // wipes whatever the user was still composing. This matters more
      // here than it might look: agent names (the "@" mention menu's
      // whole content) are far likelier to be non-ASCII than command
      // names, which are a fixed, ASCII, developer-authored list.
      e.preventDefault()
      slashItems[slashHighlight]?.onSelect()
    } else if (e.key === 'Escape') {
      closeSlash()
    }
  }

  // SD-C7: a skill-ghost and a command-ghost are mutually exclusive by
  // construction (completeSkillName and executeSlashCommand's agent branch
  // each clear the OTHER pair before/without setting their own), but derive
  // each "is it actually showing right now" check independently rather than
  // assuming that invariant, so `ghostText` never has to guess which pair is
  // the active one.
  const showSkillGhost = ghostSkillId !== null && inputValue === `/${ghostSkillId} `
  const showCommandGhost = ghostCommandLabel !== null && inputValue === `${ghostCommandLabel} `
  const showGhostText = showSkillGhost || showCommandGhost
  const ghostText = showSkillGhost
    ? (ghostArgumentHint ?? GHOST_TEXT_PLACEHOLDER)
    : showCommandGhost
      ? (ghostCommandArgumentHint ?? GHOST_TEXT_PLACEHOLDER)
      : ''

  return {
    inputValue,
    slashOpen,
    slashHighlight,
    shouldShowSlash,
    slashItems,
    commandsError,
    isSkillsFilter,
    isMentionMode,
    skillsHiddenCount,
    agentsHiddenCount,
    mentionAnnouncement,
    teamRefreshFailure,
    showGhostText,
    ghostText,
    onInputChange,
    onInputBlur,
    onHoverItem,
    handleKeyDown,
    interceptClientCommand,
  }
}
