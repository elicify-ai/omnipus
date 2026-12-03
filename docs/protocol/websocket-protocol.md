# WebSocket Protocol Reference

**Version**: 1.0
**Created**: 2026-04-01
**Status**: Explanatory guide (the AsyncAPI contract is authoritative)

This page is an explanatory protocol guide. The authoritative wire contract is the AsyncAPI specification (`contracts/asyncapi.yaml`); frontend and backend frame types are generated from it. When this guide and the generated contract disagree, follow the contract. The endpoint is `/api/v1/chat/ws` on the gateway's HTTP or HTTPS origin; use `ws` or `wss` accordingly.

---

## Connection Lifecycle

1. Client establishes WebSocket connection via HTTP Upgrade.
2. The web app authenticates through its HttpOnly `omnipus-session` cookie, automatically attached to the WebSocket handshake. It neither reads a bearer token from browser storage nor sends an `auth` frame. Programmatic clients without that cookie can use the gateway's supported first-frame bearer authentication (see `auth` below). The authentication handler is `WSHandler.authenticateWS` in `pkg/gateway/websocket.go`; the web app's connection manager only opens the socket.
3. Server authenticates; connection is ready for message exchange.
4. The client sends an application `ping` every 30 seconds via the connection manager; the gateway replies with `pong` for liveness tracking.
5. On disconnect, the client reconnects with a two-phase backoff (`src/lib/ws.ts::WsConnection._scheduleReconnect`):
   - **Fast phase** — `MAX_FAST_ATTEMPTS = 10` retries with exponential backoff (`2^attempt * 1000 ms`) capped at `MAX_FAST_DELAY_MS = 30_000` ms.
   - **Slow phase** — `MAX_SLOW_ATTEMPTS = 20` retries at a fixed `SLOW_RETRY_DELAY_MS = 60_000` ms interval.
   - **Give up** — after ten fast and twenty slow reconnect attempts, the connection manager reports the `gave_up` reconnect state. Chat shows its reconnect recovery control rather than a technical error banner. Authentication rejection is separate and can sign the user out.

---

### Bounded history and control catch-up

The gateway and web app must use matching generated contracts; reload older tabs after deploying the paged-history change. A snapshot reconstructs a bounded recent page, not the session's lifetime. Ordinary incremental catch-up still delivers the full servable journal tail; page-size options do not truncate it.

```text
attach → access/parameter checks → bind and hold live frames at W
  incremental: current session_state → journal tail → catch_up_complete(W)
  snapshot: session_snapshot(page metadata) → current session_state
            → source-owned history frames → replay done
            → uncovered active projection → catch_up_complete(W)
  snapshot history unavailable: session_state(history_state=unavailable)
            → current projection → catch_up_complete(W, live_only)
  servable journal with unavailable history: session_state(history_state=unavailable)
            → full journal tail → catch_up_complete(W, incremental)
then held live frames after W, in order
```

Replay `done` and `catch_up_complete` are distinct: current projection can arrive after replay done. Below the local attach-buffer cap, the web client holds the historical batch through successful complete and commits it once. If the buffer exceeds 8 MiB of retained serialized UTF-16 data or 4,096 frames, it shows the large-history notice and an initially blank reader can display saved frames progressively before completion; a cached reader stays in place. Partial display is not history-success proof. The client never treats a live done as attach completion and discards incomplete history on refusal/replay failure/disconnect, restoring prior cached history and preserving genuinely pending input. An incomplete socket/control delivery cannot complete catch-up or advance a successful cursor.

A person reading older history keeps that reader window, opened clear boundaries, focus and scroll anchor through a replacement snapshot. The new recent page goes into a separate bounded tail cache. After completed catch-up, the browser revalidates only the kept closed interval through REST window-refresh pages. A failed interval check leaves cached, explicitly out-of-date rows and range-only Retry; it does not roll back a completed live cursor or return the reader to latest.

## Client to Server Frames

These frames are sent by the frontend to the backend over the WebSocket connection.

### `attach_session` — bounded history and live catch-up

Attach names the authorized session. Optional `since_seq` / `boot_id` request journal catch-up from a previously completed live cursor. Optional `history_limit` targets 20–100 drawn-row units for a snapshot (default 40); `history_min_rows` is its advisory 1–limit two-screen floor (default 20). Null, wrong types, fractional/exponent and out-of-range values are rejected. Session syntax and addressed-session access are checked before these history values; invalid values never bind, wipe history or send successful completion. Inbound-validation on/off uses the same precedence. A malformed envelope that cannot decode into an attach frame is dropped before binding; the operator receives one sanitized `ws: malformed attach_session frame` warning with a fixed phase classification, never the raw body, credentials, session identity or decoder cause. This syntax warning is separate from an authorized history-page attempt; a following valid attach can still proceed.

| Branch | Ordered output | What completion proves |
|---|---|---|
| Servable incremental cursor | Current `session_state`, the complete journal tail, `catch_up_complete(mode=incremental)`, then held live frames. The state can still report `history_state=unavailable`. | Live/control catch-up to the announced sequence. History limits never cut the journal tail. Unavailable history stays unavailable; this is not reconstructed-history proof and does not clear its error. |
| Latest-page snapshot | Prepare the bounded page first; then `session_snapshot`, current `session_state`, selected source-derived historical frames, one replay `done`, uncovered active projection, `catch_up_complete(mode=snapshot)`, then held live frames. | The selected historical page and current live/control catch-up completed. It does not claim lifetime replay. |
| Snapshot history unavailable, authorized controls deliverable | No snapshot/wipe. Send typed unavailable `history_state` in current `session_state`, current active projection, `catch_up_complete(mode=live_only)`, then held live frames. | Current live/control catch-up only. It does not reconstruct history, clear the history error or acknowledge attention as seen. A servable journal instead follows the incremental branch above, even while history remains unavailable. |
| Control, socket or cancellation failure | Existing failed-attach recovery; no successful completion over an incomplete catch-up. | No new completed cursor or history proof. |

A missing/inconsistent index or suffix above 64 records is not a reason to stop a turn or to silently build partial history. A valid index that is only more than 64 records behind is instead rebuilt for that one chat during the attach's readiness check, within the self-heal limits in [Derived paging index and recovery](../operations/observability.md#derived-paging-index-and-recovery); if that rebuild is refused or fails, the attach reports unavailable history as before. The unavailable history area can show Retry while the composer, Stop, approvals, questions and other current controls remain independently usable. Explicit history Retry attaches **without** `since_seq`, attempts bounded recovery (including that self-heal, when it is still allowed) once, and never resends user input. A later journal-only catch-up is still not proof that history loaded.

`session_snapshot` carries canonical `page_info`, `has_earlier` / `has_later`, optional `next_before` / `next_after`, and the actual selected source range/context. It has no second messages array or ordinal ownership manifest. A historical reader keeps its loaded window, anchor and focus, stages the recent page into its separate tail cache, and revalidates only its already loaded closed interval through REST. A snapshot reason such as `boot_mismatch` or `retention_exceeded` does not authorize a passive jump to latest.

Replay `done` and `catch_up_complete` are different boundaries: active projection can follow replay done. Replay done's `stats.frames_emitted` counts the actual prepared content frames, excluding the done terminator; it is not a lifetime-history count. Below the local attach-buffer cap, matching clients stage historical replay through successful catch-up completion and commit the batch once, not once per content frame; the progressive exception is described above. The completion mode must be handled explicitly; `live_only` releases live/control attach locks but never sets history-loaded or replay-completed state. Deploy the matching server and client together and reload old tabs.

### Recorded session usage during attach

A session-scoped `session_state` includes optional `session_tokens_total` only when the lifetime accounting baseline is **known**, including on `live_only` attach. It is a nonnegative integer reporting recorded session consumption, independent of the selected history page. It does not imply that history loaded. Unscoped connection-open state omits it; unavailable accounting is unknown and also omits it. A verified unused session can supply real zero. The corresponding REST page uses the same optional absolute field and known-baseline check.

Session detail's legacy `session.stats.tokens_total` uses the same provider/cache accounting definition but does **not** guarantee that the lifetime baseline is valid. After baseline loss it can contain zero or a partial, unproven number while the optional `session_tokens_total` field correctly remains absent. New activity does not reconstruct the missing historical baseline. **Sessions badges and Usage → By session remain affected until [#1430](https://github.com/elicify-ai/omnipus/issues/1430)**; their legacy values are not proof of authoritative lifetime usage in that state. Legacy metadata can also seed the chat counter; later omission of an absolute observation neither validates nor clears that seed.

Apply an absolute observation only to its addressed session/view, retaining a newer known total when a stale page or replay arrives. Do not add an absolute value to the per-turn delta. Replay completion, duplicate delivery and an omitted field must not reset or double-count usage. No extra field on `session_snapshot` is required: its current-state frame carries the optional known-baseline observation.

### `auth`

First-frame bearer authentication for programmatic clients that do not carry the `omnipus-session` cookie. The web app does not send this frame.

```json
{
  "type": "auth",
  "token": "<bearer_token>"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"auth"` |
| token | string | yes | The bearer token. |

**Schema**: `contracts/asyncapi.yaml::AuthFrame`
**Consumer**: `pkg/gateway/websocket.go::WSHandler.authenticateWS`

---

### `message`

Sends a user chat message to the agent for the given session.

```json
{
  "type": "message",
  "content": "What is the weather in London?",
  "session_id": "sess_abc123",
  "agent_id": "agent_def456"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"message"` |
| content | string | yes | The user's message text |
| session_id | string | no | Include to continue an existing session; omit to start a new session. |
| agent_id | string | no | The agent to handle the message. If omitted, uses the active session's agent. |
| client_message_id | string | no | Your ID for this message (1 to 128 characters). With it the gateway reports the message's delivery with `message_status` frames and ties any refusal to the message. |
| recipient | object `{workspace_id, agent_id}` | no | Send the message as a request to a peer agent, the way the web app's `@` menu does. Valid only together with `session_id`; refused otherwise. The request is delivered to that agent's own chat under a header the server writes (who sent it, and how to answer); an answer comes back into this chat only when the receiving agent answers with the `answer_request` tool. If the receiver is stopped, the request is held (`message_status` `held`) and delivered when it runs again. |
| auto_approve | boolean or null | no | Auto-approve choice for a **new** session only: `true` turns Auto on for that chat, even if the global default is off; `false` turns it off; `null` or omission leaves it following the global default. Ignored when `session_id` is present; use `session_mode_update` to change an existing session. |

To start a new chat with Auto off from its first tool call, carry the choice on the first `message` and omit `session_id`:

```json
{
  "type": "message",
  "content": "Review the project before making changes.",
  "agent_id": "agent_def456",
  "auto_approve": false
}
```

The gateway records this choice before dispatching the new session's first turn. Sending a separate `session_mode_update` only after the `session_started` acknowledgement can be too late for the first tool call. Auto is a separate setting for tools whose effective policy is `ask`; it does not change an `allow` or `deny` policy and does not require an enforcing kernel sandbox.

**Schema**: `contracts/asyncapi.yaml::MessageFrame`
**Producer**: Chat input component in `src/components/chat/`
**Consumer**: `pkg/gateway/websocket.go::dispatchFrame`, then `pkg/gateway/websocket_chat.go::applyMintTimeAutoApproveChoice` for a new session

---

### `session_mode_update`

**Direction**: Client → server. Set or clear the Auto-approve choice for an existing session. This per-chat choice may turn Auto on even when the global default is off, because a human is making the choice in that chat. It does not change the global configuration or the tool's `allow`/`ask`/`deny` policy.

```json
{
  "type": "session_mode_update",
  "session_id": "sess_abc123",
  "auto_approve": false
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"session_mode_update"` |
| session_id | string | yes | Non-empty ID of an existing session known to the gateway |
| auto_approve | boolean or null | yes | `true` turns Auto on for this chat; `false` turns it off; `null` clears the choice so the chat follows the current global default and future changes to it. Omission is invalid. |

A valid request receives `session_mode_updated` with the resolved per-session setting. A malformed request or unknown session receives an `error` frame instead. The per-chat choice is held in the session-mode store, not written to `config.json`, and does not survive a server restart.

**Schema**: `contracts/asyncapi.yaml::SessionModeUpdateFrame`
**Producer**: Chat store's `sendSessionModeUpdate` action in `src/store/chat/slices/outbound-responses.ts`
**Consumer**: `pkg/gateway/ws_session_mode.go::handleSessionModeUpdateFrame`

---

### `attach_session`

Attach to an authorized existing session. `since_seq` plus `boot_id` requests incremental catch-up when the journal can serve that cursor; otherwise the server selects a recent snapshot. Access and session eligibility precede paging validation and binding.

| Field | Meaning |
|---|---|
| `session_id` | Addressed session; no parent/other-session fallback. |
| `since_seq`, `boot_id` | Live transport cursor, separate from REST occurrence positions. Omit for an explicit fresh history Retry. |
| `history_limit` | Optional integer 20–100, default 40; logical drawn-row target for snapshots only. |
| `history_min_rows` | Optional integer 1–effective limit, default 20; advisory estimated two-screen floor. Whole source groups and this floor take precedence over the 4 MiB soft historical-page target. |

With known geometry, the browser estimates roughly three screens for opening and two for the floor. Otherwise it omits the size fields and uses server defaults; it does not send a second attach merely to correct sizing. REST contiguous top-ups correct actual height underfill. Invalid size fields reject before bind/wipe, never become an unlimited replay.

### `cancel`

Stops the turn that is running in the given session. With `scope: "tree"` it also stops the helper sessions started from it (down only, never a parent or a sibling).

```json
{
  "type": "cancel",
  "session_id": "sess_abc123",
  "shown": {
    "turn_id": "turn_42",
    "message_id": "msg_7",
    "code_points": 128
  }
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"cancel"` |
| session_id | string | yes | The session whose running turn is stopped |
| scope | string | no | `"session"` (default when absent) stops this session only. `"tree"` also stops the helper sessions below it |
| shown | object | no | Checkpoint of token text this client had applied to the requested session's answer when Stop froze it. For a native turn, a usable checkpoint limits text not already saved; it does not rewrite saved text |
| shown.turn_id | string | no | The `turn_id` of the stopped answer's tokens, when the client knows it. 1 to 1024 characters |
| shown.message_id | string | no | The wire `message_id` of the last `token` frame the client applied to the stopped answer. Absent when no token had been applied. 1 to 1024 characters |
| shown.code_points | integer | yes (inside `shown`) | Unicode code points of token `content` the client applied for `message_id`, 0 or more |

**When `shown` is sent.** A Stop that freezes a streaming answer sends `shown` when the client can identify the applied token text, or when no text has been applied yet. This is independent of `scope`: it applies to a first Stop or Escape, `/stop`, and a typed `/cancel` (which requests a tree Stop in one activation). The client reads the checkpoint from the answer it freezes, in the same synchronous step, before sending the frame. The checkpoint describes text applied to the client's state, not the part already revealed by the typing animation.

- **Counting.** `code_points` counts Unicode code points (a single-code-point emoji is 1, a letter followed by a combining mark is 2, and an emoji sequence may contain several code points), not bytes or UTF-16 units. It counts token text per wire `message_id`: a `token` with `replace: true` resets the count for its `message_id` to that frame's text, and other tokens add to it. Text the client inserts itself, such as the blank line between two steps of one answer, is not counted. Frames received but not yet applied to the client's state are not counted.
- **Nothing shown yet.** When the answer is still an empty placeholder, the client sends `{ "code_points": 0 }`, plus `turn_id` when it is known. It never sends a local placeholder id as `message_id`.
- **No `shown`.** The client omits it for a confirming second Stop (the first press already sent it, and the answer is no longer streaming), for a Stop while nothing streams (for example between two rounds of a goal), and for an answer whose text came only from tokens without a `message_id`.

Without a usable `shown` (also from an older client), a native turn keeps the server-side text up to the moment the turn claims the Stop. A checkpoint naming a different turn or a message that turn never minted falls back to that cutoff. For a usable checkpoint, the named message is kept through `code_points`; earlier messages are unchanged, and later still-unsaved messages keep no text. A usable checkpoint without `message_id` keeps no still-unsaved answer text. A count greater than the available text keeps only the available text.

When several Stops reach the same turn, the first winning cancellation claim decides; a later `shown` cannot replace it. Text already saved before that claim, such as narration saved before a tool call, stays whole.

With `scope: "tree"`, helper sessions are also stopped, but their saved answers are not cut to the requesting session's `shown` checkpoint. External command-line helper output does not use the native checkpoint cut.

**Producer**: Stop button, Escape, `/stop` and `/cancel` in the chat composer (`src/store/chat/slices/outbound-lifecycle.ts::cancelStream`)
**Consumer**: Gateway WebSocket handler. It requests the turn's Stop; for a native turn, the winning Stop claim and answer writers apply a usable `shown` checkpoint to still-unsaved answer text

---

### `ping`

Application-level keep-alive sent every 30 seconds to prevent proxy/firewall timeout. The gateway replies with a `pong` frame (distinct from WebSocket protocol-level ping/pong).

```json
{
  "type": "ping"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"ping"` |

**Producer**: `WsConnection._startHeartbeat()` in `src/lib/ws.ts`
**Consumer**: `pkg/gateway/websocket.go::wsHandlerReadLoop.dispatchFrame` replies with `pong`. The connection manager consumes `pong`; chat reducers do not receive it.

---

### `whatsapp_pairing_subscribe`

Registers or clears THIS connection's interest in a channel's `whatsapp_pairing` (QR/status) frames. The SPA sends `active: true` when an operator opens a channel's pairing UI and `active: false` when they leave, so the QR pairing secret is delivered only to the connection that is watching it rather than to every authenticated admin connection (#283).

```json
{
  "type": "whatsapp_pairing_subscribe",
  "channel_id": "whatsapp_native",
  "active": true
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"whatsapp_pairing_subscribe"` |
| channel_id | string | yes | The channel whose pairing frames this connection wants (e.g. `"whatsapp_native"`) |
| active | boolean | yes | `true` to start receiving pairing frames for `channel_id` on this connection, `false` to stop |

**Producer**: `useWhatsAppPairingStore` / `WhatsAppNativeNotice` in the Configure panel (`src/store/whatsappPairing.ts`)
**Consumer**: Gateway WebSocket handler — gates per-connection delivery of `whatsapp_pairing` frames.

---

## Server to Client Frames

These frames are sent by the backend to the frontend over the WebSocket connection.

### History metadata, ownership and availability

| Frame/field | Contract |
|---|---|
| `session_snapshot` | Carries the selected page's `page_info`, `has_earlier`/`has_later` and matching optional cursors. No duplicate entries array or ordinal/frame-range manifest. A rejected history read sends no successful snapshot or history wipe. |
| Source frame `history_origin` | `{position, entry_id?, turn_id?}` names the actual persisted occurrence. Narration, tool start/result, source-derived special/media/span/question frames carry it when replayed from a page. A tool-only source does not borrow the previous assistant bubble. |
| Session-only frames | Replay warning/done, current controls and session-only terminal-card rehydration have no invented chronological owner. A replayed pending tool has no fabricated terminal result. |
| Session-scoped `session_state.history_state` | `available`, or `unavailable` with sanitized `reason` and `message`. Missing history metadata is not successful empty history. Reasons are `index_missing`, `index_inconsistent`, `catchup_limit`, `storage_error`, `projection_error`. |
| `catch_up_complete.mode` | `snapshot`, `incremental`, or `live_only`. Only completed control/projection delivery advances the live cursor. `live_only` is explicitly not reconstructed history, a history-derived restart/unanswered sweep or an attention-seen acknowledgement. |

When history is unavailable but access and current control delivery succeed, the connection remains bound. The web app shows a persistent history-only ErrorState/Retry while Stop, current approvals/questions and the normal composer remain in their independent owners. Existing question/read-only/connection locks still apply. New output is distinguished as **Live output — earlier history unavailable**, not concatenated into a falsely gap-free history. New sends follow ordinary durable-save rules and are not automatically resent.

History Retry sends `attach_session` **without** `since_seq`/`boot_id`, preserving already-ready current controls and pending input. A repeated history refusal can complete controls as `live_only` again; it does not start a repair poll or lifetime rebuild. An incremental live reconnect while history remains unavailable does not clear that error. Only validated history success clears the matching history error. See [paged REST history](../operations/observability.md#paged-session-api).

### Prepared historical media and readiness

Each entry-derived historical frame has generated `history_origin={position, entry_id?, turn_id?}`. The opaque 47-character position names its actual persisted source occurrence; the optional entry ID is that occurrence's recorded nonempty ID. The optional `turn_id` is that saved record's own recorded turn, on every origin-stamped frame including `tool_call_start` and `tool_call_result`; it is omitted when the record has no recorded turn, which means the turn is unknown, and it is never filled in from the active turn or a neighbouring record. The `history_origin` object is closed, so a gateway that sends `turn_id` needs the matching web app: an older cached web app rejects the snapshot until it reloads. It is not an ordering number, transport sequence, model position or permission grant. A tool-only entry can own tool frames without a preceding prose bubble. Every source group the page counts carries at least one frame with its origin: a record that has nothing of its own to replay (for example the content-less assistant record that starts an agent turn) is sent as one empty `replay_message` with that origin, so `source_group_count`, the first/last positions and `row_count` always match the frames. The web client hides such a record when it is a blank, otherwise-successful assistant record with no tools, media, status explanation or other visible content; this is not a guarantee for every empty system or special record, and a system-role carrier can still draw an empty container. Reserving that source's recorded ID for an early tool does not count as already-applied narration: later prose for the same source is retained once, with its tool rows. Finished start/result frames share their owning source; relevant span dependencies are bounded public facts, not a child's full history. For a legacy delegation with no saved task or label, its span uses the recorded tool name as a display label rather than inventing task text.

Tool-derived media is deduplicated across the selected page by its resolved underlying file, not merely by reference string or source group. If two distinct references name the same file, the earliest selected occurrence keeps the media frame and its original `history_origin`; a different file keeps its own media frame. Tool rows and their saved results remain intact. Selection reuses prepared media and resolved references rather than resolving or replaying each cumulative candidate again. An unknown sent-file reference (`media.ErrNotFound`) produces no media part, and a frame left with no parts is not sent; the group's other frames stay, the `tool_call_result` keeps its saved `result` unchanged, and the gateway logs a warning with the session and reference. When preparing a history page or snapshot, any other media-store error fails that preparation. Incremental catch-up reuses journal frames without resolving their media again.

A history snapshot can still carry a sent file's `media` frame, subject to the unknown-reference rule above. The web app does not currently show the sent-file card from that frame after a reload. Earlier-page requests return saved messages rather than separate `media` frames, and do not restore the card either. A sent file does not expire: reloading or restarting does not remove it from the server or invalidate its reference. A download URL that was already opened or saved keeps working after a reload, in another tab and after a restart, while the file still exists and can be read. This version provides no sent-file card, link or download button after a reload.

Ownership applies to replay messages, tool starts/results, replay errors, provider-fallback and context-window notices, judge verdicts, handover/helper/goal events, persisted subagent lifecycle frames, tool-derived media and source-positioned historical question cards. Session-only replay warnings, replay done and terminal-card rehydration have no chronological source origin. Current session state, active projection and held live output retain their separate current/live authority.

Attach's session-scoped `session_state` includes generated `history_state`. `status=available` omits reason/message. `status=unavailable` requires both: reason is `index_missing`, `index_inconsistent`, `catchup_limit`, `storage_error` or `projection_error`, and message is fixed sanitized copy, never the storage cause. The unscoped connection-open state does not claim history readiness. Readiness is not proof that this client has loaded a page; only actual successful history application clears that client-side error.

Session-scoped attach state can also carry optional generated `session_tokens_total`, the nonnegative absolute recorded session consumption, including during `live_only`. It has the same meaning as `SessionStats.tokens_total` and the REST history envelope's field. The unscoped connection-open state supplies no session usage baseline. A missing value is unknown, not a zero or a reason to erase a known total.

### `session_mode_updated`

**Direction**: Server → client. Acknowledges a valid `session_mode_update` request with the resulting Auto-approve setting for that session, including when the request cleared the per-chat choice.

```json
{
  "type": "session_mode_updated",
  "session_id": "sess_abc123",
  "auto_approve_effective": false
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"session_mode_updated"` |
| session_id | string | yes | Non-empty ID of the session whose setting was updated |
| auto_approve_effective | boolean | yes | Resolved Auto-approve setting for **this session** after applying or clearing the choice. Unlike the gateway-wide default in `SandboxStatus.auto_approve_effective`, this value includes the per-chat modifier. It is not a kernel-enforcement signal; tool-specific Auto checks can still require a prompt. |

**Schema**: `contracts/asyncapi.yaml::SessionModeUpdatedFrame`
**Producer**: `pkg/gateway/ws_session_mode.go::handleSessionModeUpdateFrame`
**Consumer**: Chat store's `session_mode_updated` case in `src/store/chat/slices/replay-and-status-frames.ts`, which updates the session's `autoApproveEffective` value

---

### `token`

A single token chunk from a streaming LLM response. Tokens are appended to the current assistant message as they arrive.

```json
{
  "type": "token",
  "session_id": "sess_abc123",
  "content": "Hello"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"token"` |
| session_id | string | yes | The session this token belongs to. Required by the AsyncAPI component schema (`TokenFrame`). |
| content | string | yes | The token text to append to the current assistant message |

**Producer**: Agent loop streaming path in `pkg/agent/`
**Consumer**: Chat message component — appends to streaming buffer with blinking cursor

---

### `done`

Signals that a streaming response has completed. The partial buffer is finalized and rendered as markdown.

```json
{
  "type": "done",
  "session_id": "sess_abc123",
  "stats": {
    "tokens": 342,
    "duration_ms": 4120
  }
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"done"` |
| session_id | string | yes | Session whose turn has completed |
| stats | object | no | Usage statistics for the completed turn (always an object, never null, when present) |
| stats.tokens | number | no | Accounted tokens consumed by this turn; retains its existing per-turn meaning |
| stats.session_tokens_total | integer | no | Authoritative absolute session-wide consumed-token total, minimum zero; omitted when unknown and on replay-only done, never JSON null |
| stats.frames_emitted | number | no | Replay-only count of prepared content frames, excluding the terminator; not tokens or lifetime history |
| stats.cost | number | no | Estimated cost in USD |
| stats.duration_ms | number | no | Wall-clock duration of the turn in milliseconds |

The footer uses the absolute session observation, not that value plus `stats.tokens`. Merge known observations for the addressed session without decreasing a newer total. A replay-terminating `done` carries replay diagnostics, not an absolute usage baseline; duplicate/live/replay overlap and stale pages must not add the same turn twice. A recorded zero is distinct from missing usage.

**Producer**: Agent loop turn completion in `pkg/agent/`
**Consumer**: Chat message component — removes cursor, renders markdown, shows stats below message

---

### `error`

Signals an unrecoverable error during a turn. Renders inline as an error message.

```json
{
  "type": "error",
  "message": "Model context limit exceeded"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"error"` |
| message | string | yes | Human-readable error description |
| session_id | string | no | The session the error relates to. |
| client_message_id | string | no | Present when the error is about one message you sent. |

**Model and provider failures.** When a turn ends because a model call failed, the frame also carries `payload.llm_error`:

| Field | Persisted | Description |
|---|---|---|
| `code` | yes | The error code, for example `network`, `provider_error`, `rate_limited`, `provider_stalled` or `turn_timed_out` |
| `message` | yes | The sentence to show |
| `retryable` | yes | Whether retrying can help |
| `message_assembled` | yes | `true` when the server wrote `message` from the facts of the failing attempt (provider, address, cause, the provider's own words). Show `message` then; when absent or `false`, show the standard sentence for `code`. Replaces the former `provider_message` flag |
| `provider_says` | yes | The provider's own error message, masked, at most 2,000 bytes |
| `failure_class` | yes | `network` (no reply came back from the provider's address) or `api` (the provider answered with an error); absent for other failures |
| `facts.host` | yes | The address of the failing attempt's provider |
| `facts.provider`, `facts.model` | no — live only | The failing attempt's provider display name and model; after a reload they are already part of `message` |
| `facts.http_status`, `facts.request_id` | no — live only | For the technical details; never shown on the main line |
| `detail` | no — live only | Technical detail |

"Persisted" means the same value comes back when the chat is reopened (in the replayed error); live-only fields are not saved.

An error that carries both `session_id` and `client_message_id` (and no `first_message_error`) is about that one message: it was refused, the error ends no turn, and the chat's running turn continues. A `message_status` frame with `state: "failed"` for the same message follows it.

**Producer**: Gateway and agent loop error handlers in `pkg/gateway/`, `pkg/agent/`
**Consumer**: Chat message component — renders inline error with retry button

---

### `tool_call_start`

Signals that the agent has invoked a tool and execution is beginning. Renders an in-progress tool call badge.

```json
{
  "type": "tool_call_start",
  "session_id": "sess_abc123",
  "tool": "bash",
  "call_id": "call_abc123",
  "params": {
    "command": "ls -la"
  }
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"tool_call_start"` |
| session_id | string | yes | The session this tool call belongs to. Required by the AsyncAPI component schema (`ToolCallStartFrame`). |
| tool | string | yes | Tool name (e.g., `"bash"`, `"read_file"`, `"web_search"`) |
| call_id | string | yes | Unique identifier for this tool invocation |
| params | object | yes | Tool input parameters (tool-specific schema). **Always an object — never `null`** (nil-safety contract enforced in `ToolCallStartFrame`). |

**Producer**: Tool execution layer in `pkg/tools/`
**Consumer**: Tool call badge component — shows tool name + spinner, collapsed by default

---

### `tool_call_result`

Signals that a tool invocation has completed. Updates the tool call badge with result status.

```json
{
  "type": "tool_call_result",
  "session_id": "sess_abc123",
  "tool": "bash",
  "call_id": "call_abc123",
  "result": "file1.txt\nfile2.txt\n",
  "status": "success",
  "duration_ms": 142
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"tool_call_result"` |
| session_id | string | yes | The session this tool call belongs to. Required by the AsyncAPI component schema (`ToolCallResultFrame`). |
| tool | string | yes | Tool name — matches the corresponding `tool_call_start` |
| call_id | string | yes | Tool invocation ID — matches the corresponding `tool_call_start` |
| result | any | yes | Tool output (type depends on tool; may be string, object, or null) |
| status | string | yes | One of `"success"`, `"error"` or `"cancelled"`; saved cancellation is not converted to error during replay |
| duration_ms | number | no | Tool execution time in milliseconds |
| error | string | no | Error message if `status` is `"error"`; omit the field rather than sending JSON null |

**Producer**: Tool execution layer in `pkg/tools/`
A confirmed cancelled native call retains its original call identity, parameters and owner in saved history, with known duration and `result: null` when no result was admitted. This terminal event also follows the normal attach bind/hold journal ordering. A late execution return cannot replace cancellation, and reload does not execute a tool. The separate `turn_canceled` marker describes the interrupted turn; it is not a substitute tool result. Historical calls that were never saved are not invented during replay.

**Consumer**: Tool call badge component — consumes success/error/cancelled state, expandable for available detail

For a cancelled call, required `result` can be null when no result is available; it is not fake successful output. The original call ID, tool and owning source remain intact through REST paging and snapshots. Replaying those facts does not execute the tool again or cancel an unrelated call.

On a history-origin `tool_call_result` frame of a snapshot page, `result` can be the reserved-key `HistoryResultPreview` marker (`{"_history_preview": true, "original_size_bytes": N, "preview": "…"}`) when the saved result's JSON encoding exceeds 51,200 bytes; the full value is read through REST `GET /api/v1/sessions/{session_id}/messages/{history_position}` using the frame's `history_origin.position` and `call_id`. Likewise a history `replay_message` of an ordinary message over 65,536 bytes carries its first at most 65,536 bytes and `content_original_size_bytes`. Snapshot page metadata can report `stop_reason: "byte_ceiling"` with the server's `byte_ceiling` (see [paged REST history](../operations/observability.md#paged-session-api)). Live frames are unchanged: a large live result still uses the `ToolResultRef` offload, which is published only for a body of at most 1 MiB; a larger live result is sent as the `TruncatedResult` sentinel. A stored `ToolResultRef` body is readable through `GET /api/v1/sessions/{session_id}/tool-results/{ref}` only while that session is readable under the history page's access rules, and is removed when the session is deleted.

A call still recorded as `pending` or `running` in saved history replays only its `tool_call_start`; no `tool_call_result` is invented for it from that status alone. This covers ordinary calls and delegation calls whose span carries no saved closing evidence; a delegation call whose span already has a saved end is reconstructed from that span evidence, and a contradictory record (a `pending` call whose span evidence says closed) can then surface a result mapped to `error`. On attach, a historical start and its terminal result are covered independently: when history replayed only the start (the call was still pending at the history cut), the active projection still delivers that call's terminal `tool_call_result` once, without a second start. A result is never delivered without its start.


---

### `task_status_changed`

Notifies the frontend that a task's status has changed, enabling real-time task board updates without polling. (MAJ-004, agent-task-management-spec)

```json
{
  "type": "task_status_changed",
  "session_id": "sess_abc123",
  "task_id": "task_abc123",
  "status": "in_progress",
  "agent_id": "agent_def456"
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"task_status_changed"` |
| session_id | string | yes | The session the task belongs to. Required by the AsyncAPI component schema (`contracts/components/schemas/TaskStatusChangedFrame.yaml`). |
| task_id | string | yes | The ID of the task whose status changed |
| status | string | yes | New status: one of `"inbox"`, `"next"`, `"in_progress"`, `"blocked"`, `"done"` or `"failed"` (`contracts/components/schemas/TaskStatusChangedFrame.yaml`) |
| agent_id | string | no | The agent managing the task |

`updated_at` is not a property of this frame.

**Producer**: Task executor in `pkg/agent/task_executor.go`
**Consumer**: Task board component (`TaskList.tsx`) — invalidates TanStack Query cache for the task list, triggering a re-render. The frame is broadcast to all authenticated WebSocket connections for the workspace (not session-scoped).

---

### `whatsapp_pairing`

Emitted by the WhatsApp native/QR channel during linked-device pairing so the SPA can render the QR code and live status in the browser instead of requiring the operator to read the gateway terminal (#283). Delivered only to connections that have sent a `whatsapp_pairing_subscribe` with `active: true` for the matching `channel_id`.

```json
{
  "type": "whatsapp_pairing",
  "channel_id": "whatsapp_native",
  "status": "code",
  "qr": "2@abc123...",
  "message": ""
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| type | string | yes | Always `"whatsapp_pairing"` |
| channel_id | string | yes | The channel emitting the pairing event (e.g. `"whatsapp_native"`) |
| status | string | yes | Pairing lifecycle: `"waiting"` (connecting), `"code"` (a QR is available to scan), `"linked"` (device paired), `"timeout"` (the displayed QR expired and a fresh one follows), `"error"` (pairing failed — see `message`) |
| qr | string | no | The QR payload to render (whatsmeow linked-device code). Present when `status` is `"code"`; empty otherwise. Transient pairing secret — the SPA holds it only while the config panel is open and never persists it |
| message | string | no | Optional human-readable detail, e.g. the error reason when `status` is `"error"` |

**Producer**: WhatsApp native channel (`pkg/channels/whatsapp_native/`), forwarded by the gateway WebSocket handler (`pkg/gateway/websocket.go`)
**Consumer**: `WhatsAppNativeNotice` in the channel Configure panel — renders the QR (`qrcode.react`) when `status === "code"` and the live waiting → linked status otherwise.

### `system_line`

A chat line written by the server, for a message that has no frame of its own: the outcome of a **Stop** request that could not finish cleanly, and the record line saved when a retry succeeds after a provider could not be reached or answered with an error ("Connection to OpenRouter restored after 2 retries (14 s).").

```json
{
  "type": "system_line",
  "session_id": "…",
  "seq": 42,
  "line": {
    "line_id": "…",
    "line_type": "warning",
    "text": "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
    "min_level": "normal",
    "created_at": "2026-12-03T10:15:00Z"
  }
}
```

| Field | Description |
|---|---|
| `session_id` | The chat the line belongs to |
| `seq` | Present on a live copy |
| `history_origin` | Present instead of `seq` on a copy sent from saved history; every copy carries one of the two |
| `line.line_id` | Stable id; a client shows one line once even when it receives both the live and the history copy |
| `line.line_type` | `info`, `warning`, `error`, `resolved` or `needs_you` |
| `line.text` | The finished sentence; the client never composes or changes it |
| `line.min_level` | `normal` (always shown) or `verbose` (only in the detailed view). Stop outcomes are `normal` warnings; retry record lines are `verbose` |
| `line.created_at` | When the line was created |

The line is saved with its chat and comes back when the chat is reopened. If it cannot be saved, the server logs an error and the line is sent live only.

### `provider_retry` and `provider_fallback` text

`provider_retry` (a provider call failed and will be retried) carries `text`: the finished cause sentence, without the retry part, for example "I can't reach OpenRouter: connection refused." The client adds the retry part itself, counting down from `retry_at` and `sent_at` and showing `attempt` of `max_attempts`. The frame may also carry the cause behind the sentence: `reason`, `http_status` and `provider_says` (masked).

`provider_fallback` (a fallback model answered) carries `text`: the finished note, the same text that is saved with the reply and replayed as `replay_provider_fallback`. Both frames may carry `provider_says` and `failure_class`, saying why the first model failed.

### Notification centre frames

The notification centre sends four frame types. Each is delivered only to the connections of the account the entry belongs to. Every frame type is defined in `contracts/asyncapi.yaml`.

| Frame | Fields | Meaning |
|---|---|---|
| `notification_created` | `notification`, `popup` | A new entry. `popup` is the server's decision: `true` only when both the kind's **Notify** and **Pop-up** switches resolve on for this account. |
| `notification_changed` | `notification`, `change` | An existing entry changed. `change` is `updated` (the same event happened again and the entry was refreshed; its read state is kept), `read`, or `resolved` (the thing it was about was handled anywhere; the entry is also read). This frame never carries `popup`. |
| `notification_deleted` | `id`, `revision` | One entry was removed. |
| `notification_cleared` | `cleared_ids`, `revision` | Several entries were removed by one operation. Clear all sends exactly one of these frames. |

**The entry.** `notification` carries `id`, `type` (the kind), `category` (`needs_you`, `tasks_plans` or `system_wide`), `title`, an optional `body`, `severity`, `read`, `created_at_ms`, optional `updated_at_ms` and `resolved_at_ms`, `revision`, optional `workspace_id` and `agent_id`, and `target`. Provider and resource incident entries also carry optional `provider_id`, `provider` (the provider's display name), `affected_chat_count`, `causes` (a list of `{provider, reason}`, at most 10, where `provider` is the failing provider's display name) and `causes_omitted` (how many more providers were left out of `causes`). Title and body are masked before they are saved (see [Security for users](../security.md#notifications)).

**The target.** `target.screen` names where the entry leads, and the ids that screen needs come with it: `chat` with `session_id`; `task` with `workspace_id` and `task_id` (plus `run_id` and the run's `session_id` when a run record exists); `plan` with `workspace_id` and `plan_id`; `agent` with `agent_id`; `knowledge_base` with `workspace_id`, `root_path` and `collection_id`; `providers_settings`, with `provider_id` when the entry is about one provider; `performance_settings` for memory, disk and reduced-concurrency entries.

**Ordering.** Each account's entries have one `revision` counter that goes up for every saved change — normally by one. When the server replaces an entries file it could not read, the counter jumps to a value above every revision the lost file produced, so the step between two revisions is not always exactly one. An entry carries the revision of its last change; `notification_deleted`, `notification_cleared` and the `GET /api/v1/notifications` list carry the current revision. A client applies a pushed frame and replaces its list with a fetched one unless the fetched list's `revision` is lower than the newest revision it has already applied — compare revisions, never assume the step is exactly one.

---

## Frame Type Summary

| Direction | Type | Description |
|-----------|------|-------------|
| C→S | `auth` | First-frame bearer authentication for programmatic clients (the web app uses its session cookie) |
| C→S | `message` | Send a user chat message; optional `auto_approve` sets the initial choice when starting a new session |
| C→S | `session_mode_update` | Set or clear an existing session's Auto-approve choice |
| C→S | `cancel` | Cancel in-progress turn |
| C→S | `ping` | Keep-alive |
| C→S | `attach_session` | Attach to an authorized session. Use `since_seq` and `boot_id` for servable incremental catch-up; otherwise receive a bounded recent snapshot or an unavailable-history live/control result. |
| C→S | `device_pairing_response` | Admin approval/rejection of a pending device pairing request |
| C→S | `whatsapp_pairing_subscribe` | Start/stop receiving WhatsApp pairing frames on this connection (#283) |
| C→S | `chat_presence` | This tab is (`watching: true`) or stopped being (`watching: false`) on screen showing the chat `session_id`. Re-sent every 15 seconds while watching; a report expires after 45 seconds and is dropped when the connection closes. Not journaled, not replayed, not persisted. Accepted for any existing chat the connection may attach to. |
| S→C | `session_started` | New session ID minted by the server (response to a `message` without `session_id`) |
| S→C | `session_mode_updated` | Acknowledge a per-chat mode change with the resolved Auto-approve setting |
| S→C | `token` | LLM response token chunk |
| S→C | `done` | Turn complete, with usage stats |
| S→C | `error` | Unrecoverable error (does not terminate the connection) |
| S→C | `message_status` | Delivery state of one message you sent with a `client_message_id`: `received`, `working`, `failed`, `discarded`, or `held` (an `@` request waiting because the recipient is stopped; it is not a failure) |
| S→C | `tool_call_start` | Tool invocation began |
| S→C | `tool_call_result` | Tool invocation completed |
| S→C | `subagent_start` | Subagent span opened (FR-H-004) |
| S→C | `subagent_end` | Subagent span closed (FR-H-004) |
| S→C | `task_status_changed` | Task status updated (MAJ-004) |
| S→C | `replay_message` | One replayed transcript entry during an `attach_session` |
| S→C | `rate_limit` | Rate-limit denial applied to an agent action (SEC-26) |
| S→C | `media` | One or more media attachments from a tool (parts array, never null) |
| S→C | `open_in_library` | A request from `show_to_user` to open the Library at `workspace_id`/`path`. Live only: no `seq`, not in the journal, never replayed on reconnect or reload; sent only to connections attached to that session when the call succeeds. The client de-duplicates on `session_id` + `request_id` (32 lowercase hex characters) and decides once, on arrival, whether to open the Library or show a notice. |
| S→C | `tool_approval_required` | Tool call paused for ask-policy approval (FR-011, FR-082); `args` always an object, never null |
| S→C | `tool_approval_resolved` | A pending tool approval was resolved (approved, denied, or expired) — sent to every connected tab so all of them drop the request together |
| S→C | `session_state` | One-shot approval-state snapshot on every WS reconnect (FR-052, FR-073, FR-081) |
| S→C | `system_overload` | System at capacity — an agent action was blocked (FR-016, MAJ-009) |
| S→C | `replay_warning` | Transcript contained duplicate `tool_call_id`s during replay |
| S→C | `cancel_stage` | Cancel progress notification (B3) — `graceful`, `hard`, or `detached` |
| S→C | `pong` | Server-originated heartbeat reply to a client `ping` (consumed by SPA for liveness; not surfaced to reducers) |
| S→C | `device_pairing_request` | A remote device requests pairing; SPA shows the approval modal |
| S→C | `whatsapp_pairing` | WhatsApp linked-device pairing QR/status (#283) |
| S→C | `system_line` | A server-written chat line (a Stop outcome, or a retry record line); saved and replayed with the chat |
| S→C | `notification_created` | A new notification-centre entry for this user, with the server's pop-up decision; delivered only to that user's connections |
| S→C | `notification_changed` | An existing entry changed: refreshed by a repeat of the same event (`updated`), marked read (`read`) or handled (`resolved`) |
| S→C | `notification_deleted` | One entry was removed, by you or by the 30-day age rule |
| S→C | `notification_cleared` | Several entries were removed by one operation (Clear all, an age sweep, or the size limit) |

The current complete frame discriminator set and every field constraint are defined by the generated AsyncAPI contract (`contracts/asyncapi.yaml`, `WsFrameType` and the per-frame component schemas). This page's examples are not a complete frame inventory. In particular, current session-core clients also use redirect, message delivery/status, subagent state/message, tool-result projection, snapshot/catch-up and attention-acknowledgement fields. Consult the corresponding current component schema before implementing a client. Any new frame type must be added to the AsyncAPI spec first, then to this document.

The `timeout`, `compaction`, `session_close` and `session_close_ack` frame types are not part of the current protocol. Context relief changes the retained model view without a summarization call. Stop uses `cancel` with `scope: "session"` or `scope: "tree"`; it ends selected turns, not their goals. Do not wait for an explicit session-close acknowledgement.

---

## Unknown Frame Types

The web app drops invalid or unknown inbound frames and reports five consecutive invalid frames through its error callback (`src/lib/ws.ts::WsConnection`, `droppedFrameThreshold`); it does not crash or disconnect.

The current server logs and ignores an unknown client frame type, then continues the connection; it does not promise an error response for every unknown type (`pkg/gateway/websocket.go::wsHandlerReadLoop.dispatchFrame`).

---

## Maintenance

This document is owned by the backend-lead. Any spec adding a new WebSocket frame type must:
1. Add the frame definition to this document before implementation.
2. Update the Frame Type Summary table.
3. Specify producer and consumer components.
4. Reference this document from the relevant spec.
