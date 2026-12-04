# Observability: session history and the event stream

Every action an Omnipus agent takes is visible. There are two complementary surfaces.

The **session transcript** is the persistent, on-disk record of a conversation. The server builds chat history from a filtered view of it. Private continuation inputs remain in the archive for model delivery and recovery; they are not displayed as messages from you.

The **event stream** is the live runtime feed of typed events emitted as the agent loop runs. It powers the SPA in real time, drives subprocess hooks, and feeds the audit log.

You don't enable these. They run on every install, by default, with no extra services.

## Session transcript

Each session has a folder at `$OMNIPUS_HOME/sessions/<session-id>/` (`~/.omnipus/sessions/<session-id>/` by default). All sessions live in this one shared store; there are no per-agent session folders. The history is one append-only stream of entries, split into one file per UTC day. The canonical archive appends one newline-framed JSON entry at a time and fsyncs each accepted append. If writing or fsync fails, the writer attempts to truncate back to the pre-append size; transcript appends do not use temp-file-rename replacement. Per day: `transcript.jsonl` holds the current day, and earlier days are frozen as `<YYYY-MM-DD>.jsonl` beside it (a small `transcript.day` file records which day `transcript.jsonl` holds). A script that reads a whole session must read all of these files in date order. Paged APIs project requested ranges. Clients that need all retained chat history must explicitly enumerate pages.

### Entry types (`pkg/session/daypartition.go::EntryType`)

| `type` value | What it records |
|---|---|
| `message` (or empty) | A user or assistant chat turn |
| `tool_call` | A tool invocation — name, args, status, duration, result |
| `compaction` | Legacy context-compression summary records. Current context relief trims the retained model window without generating a new summarization response. |
| `system` | System-level event (boot, shutdown, sandbox state change). An entry with `system_subtype: system_line` is a saved chat line written by the server, such as a Stop outcome or a "Connection to … restored" record line; its `system_line` field holds the line |
| `turn_canceled` | A turn that was cancelled mid-stream, with cancel method + descendants |
| `provider_fallback` | The note that a fallback model answered, with the models involved, written once per reply and model pair |
| `judge_verdict` | The Judge agent's verdict on a task's completion claim |
| `context_window_notice` | A context-window diagnostic shown only at the Verbose and Debug chat detail levels; never part of the model's history |
| `saved_input` | A private, deferred continuation input. Retained for model delivery and recovery, but excluded from REST chat history and WebSocket snapshot replay. |
| `model_ref`, `tool_call_effect` | Internal records that point at, or correct, an earlier entry. They are written into the same files and are not shown in chat |

### What's on every entry (`pkg/session/daypartition.go::TranscriptEntry`)

```json
{
  "id":         "01HMXG…",          // ULID
  "type":       "tool_call",         // see table above
  "role":       "assistant",         // user | assistant | system
  "content":    "…",
  "timestamp":  "2026-05-21T13:45:02.123Z",
  "tokens":     247,
  "cost":       0.0019,
  "status":     "ok",                // ok | error | interrupted
  "attachments": [/* media */],
  "tool_calls": [
    {
      "id":         "call_…",
      "tool":       "search_web",
      "status":     "success",      // success | error | pending | denied | running | cancelled | interrupted | parked
      "duration_ms": 1230,
      "parameters": {"query": "…"},
      "result":     {"…"}
    }
  ],
  "agent_id":   "mia"
}
```

Every entry carries `agent_id` so multi-agent transcripts can be filtered to a single agent's contribution (FR-002).

### Tool call fidelity

Each saved `ToolCall` retains its parameters and available result. A confirmed cancellation of a dispatched native call records the original call ID, tool, parameters, turn, owner and known duration even when hard Stop prevents normal model-result admission or the controller abandons the execution. The terminal status is `cancelled`; absent admitted output stays `null`, not invented success text. Completed calls remain completed, queued calls are not fabricated as executed, and a late return cannot replace that cancellation. REST pages, detail and snapshot replay preserve the same saved call. When sub-agents are involved, `parent_tool_call_id` correlates child calls to their parent spawn (FR-H-001), so a deeply nested `subagent` → `spawn` → tool chain is reconstructable.

Each `ToolCall` preserves its recorded parameters and known result facts; a cancelled call can have no result. Its original call ID and `cancelled` outcome survive projection separately from the interrupted assistant reply. A `turn_canceled` marker alone is not a replacement tool row, and a call missing from an old archive cannot be recreated from that marker. When sub-agents are involved, `parent_tool_call_id` correlates child calls to their parent spawn (FR-H-001), so a deeply nested `subagent` → `spawn` → tool chain is reconstructable.

The entry-level `parent_spawn_call_id` is different: it is private archive provenance for internal readers, **not a public `Message` property**. Paged REST messages and session detail omit that key, including for older archives that retain it. The tagged entry and its public narration still appear; this is field projection, not an entry filter. API clients must not depend on that private key. Contracted event relationships such as `parent_call_id`, `span_id` and `child_session_id` keep their existing meanings; none is an alias for the omitted archive field.

### Cancel context

When a turn is cancelled, a dedicated `turn_canceled` entry is appended carrying `turn_id`, `canceled_by_user`, `canceled_by_channel`, `cancel_method` (graceful or hard), and any `descendants_canceled` (sub-agent IDs that were cascade-cancelled). Plus the assistant entry that got interrupted is marked `truncated: true`. This marker is separate from the cancelled tool's saved terminal outcome: the marker adds no drawn row, while the tool remains one logical tool row. Reload never executes it again. An older archive that never saved the started call/outcome cannot be repaired from the interrupted annotation; no historical tool evidence is fabricated.

### Replay

REST history and WebSocket snapshot replay use the bounded `UnifiedStore.ReadChatHistoryPage` path. The latest page stops at the last exact `/clear` marker, applies input-disposition and correction rules, and excludes private continuation inputs. Earlier segments require explicit paging across the marker. A page does not read the whole transcript before selecting its recent end.

`UnifiedStore.ReadTranscriptView(sessionID)` remains a full current-segment helper for internal callers and tests: its display-oriented `Entries` start at the last `/clear` marker, apply input-disposition labels and exclude private continuation inputs. `UnifiedStore.ReadTranscript(sessionID)` returns the complete merged transcript for internal readers, including saved inputs. These readers are not interchangeable, and neither full reader is the paged API implementation. The archive remains the single on-disk content record.

### Recorded session usage

The optional generated `session_tokens_total` on a `SessionHistoryResponse`, session-scoped `SessionStateFrame`, or live turn's `DoneStats` is supplied only when the lifetime accounting baseline is **known**. It reports absolute recorded session consumption, using the same provider/cache accounting definition as `SessionStats.tokens_total`, independently of the selected page's size or contents. The shared definition does not give the legacy field the same validity guarantee. Existing message usage and `DoneStats.tokens` retain their per-entry/per-turn meanings; `frames_emitted` is replay diagnostics, never a token baseline.

Consumers merge absolute observations for the addressed session without lowering a newer observation or adding the turn delta again. Repeated pages, overlapping snapshot/live delivery and replay terminators must not double-count usage. A verified recorded zero is valid; omission means that observation is unknown, not zero, and preserves the previously held value. View-generation and transport-cursor fences still apply. This uses bounded aggregate metadata, not a hidden lifetime transcript scan. If a historical aggregate is lost, or its recorded total is absent/null, later user messages and provider calls do not establish the missing lifetime baseline. Their per-call/per-turn usage remains recorded, but the optional absolute field stays absent across flush and reopen until authoritative accounting is restored; a partial new total is not promoted to a whole-session total by that field.

The legacy session-list/detail `session.stats.tokens_total` still copies the numeric aggregate without that known-baseline guarantee. After accounting-baseline loss it can contain zero or a partial, unproven number, even while `session_tokens_total` is omitted. **Sessions badges and Usage → By session remain affected until [#1430](https://github.com/elicify-ai/omnipus/issues/1430)** and are not authoritative lifetime accounting in that state. Legacy session metadata can also seed the chat counter, so a displayed number alone is not proof of a valid lifetime baseline; omission of a later absolute observation does not clear that seed. **Usage unavailable** applies when the counter has no numeric value. This is a documented limitation, not a claim that the deferred legacy path has been fixed.

### Derived paging index and recovery

Paged history keeps content in the canonical archive. Its separate, content-free index stores occurrence locations and correction references, not another copy of messages or tool results. Fresh sessions publish a durable empty baseline before their identity becomes readable. Each accepted archive or discarded-input record is saved before the derived checkpoint advances. A derived write failure does not make an already saved message unsaved. A checkpoint with a missing/null root, or a zero root despite nonempty occurrence coverage, is inconsistent and produces unavailable history—not a successful empty page or snapshot. A genuinely empty, valid checkpoint may use root zero. If initial creation stops after that empty baseline is durable but before identity publication, retrying the same session creation can resume it only after verifying absent identity, empty canonical/disposition state and the intact empty commit footer. This does not adopt historical content or replace a conflicting identity; ambiguous or inconsistent state is refused without rewriting it.

Startup, open and Retry may reconcile **at most 64** combined records after a valid checkpoint: archive records (including private model records), discarded-input records, and confirmed missing rolled partitions. Zero pending records is a no-op. A gap of 65 or more records is not repaired in repeated batches. Within that bound, complete checksummed derived node frames after the published mutation end but without any commit footer are provably unpublished: they can be discarded and rebuilt from canonical facts. The limit counts unique mutations, not the number of tree nodes they wrote. Complete matching committed tails can be reused. A valid uninstalled commit followed by a torn later frame instead causes the unpublished suffix to be discarded back to the published checkpoint; recovery may rebuild it from canonical facts within the same 64-mutation bound rather than reuse that commit. Checksum damage and foreign commit identity remain refusals rather than permission to trim. An incomplete final frame in the unpublished tail is trimmed and redone unless the checks below prove its bytes cannot be the start of a frame the server was writing when it stopped. The checks use plain JSON rules, not the exact record shape the server writes. Damage that these checks prove cannot be such a start is refused instead, even when the file also looks cut short: a damaged frame marker; a frame length of zero, over 16 MiB, or pointing past the end of the file while a complete frame body is already present; or a frame body that does not start as a JSON object, is not valid JSON so far, or provably needs more bytes to finish than its stated length allows. Damage that still leaves a possible start of a frame cannot be told apart from an interrupted write, so it is trimmed and redone like one. When damage is refused, the chat stays unavailable with reason `index_inconsistent` on every open, reload and **Retry**; retrying does not self-heal it, and the damaged index file is left unchanged for diagnosis. Saved messages are not affected: they stay in the canonical archive, and only the derived index is refused. Separately, a page read gets at most three total attempts when retention changes its cut (the initial attempt plus two reselects). A third moved cut fails visibly with the existing `index_inconsistent` unavailable-history reason; every discarded attempt remains counted in `retention_retries`. This is a safety bound, not a sizing or performance setting. Missing, incompatible or inconsistent baselines are not repaired by the product (the standalone offline repair command was removed by founder decision on 2026-10-27); ordinary sending does not build a newest-only replacement index.

An earlier day partition that is **empty** (0 bytes) holds no record address, so it cannot re-point one. Ordinary reconciliation treats it as known-and-empty and records its end (0), exactly as the offline builder records every stream end; it is a catalog fact and does not consume the 64-record allowance. An earlier day partition that is **not** empty, and that the checkpoint does not know, still refuses as an inconsistent archive catalog: it may hold addresses the index has already issued.

**Self-heal of an index that is only too far behind.** When opening or reloading a chat (a history page read), a WebSocket attach, or history **Retry** finds a valid index more than 64 records behind (`catchup_limit`), the server rebuilds that one chat's derived index from its saved conversation files, then runs the bounded reconcile above once more to fold in anything saved meanwhile. Startup and the retention sweep never rebuild. The rebuild writes only the `.chat-history` index; saved conversation files are never changed. Every other unavailable case stays refused: missing index, incompatible format, any `index_inconsistent` cause (for example a shortened saved file, a non-empty unknown earlier day file, or damage in the index's published root or unpublished tail, which is checked before the 64-record count) and storage errors. A saved record that cannot be read during the rebuild also keeps the chat unavailable. The rebuild first checks the whole existing index; if a published part of it or a saved position mapping is damaged, nothing is rebuilt and the chat stays unavailable with reason `index_inconsistent`. Limits: one rebuild at a time per server process; a chat whose folder, not counting `.chat-history`, is larger than 32 MiB (33,554,432 bytes) is refused; each rebuild has a 30-second limit. If the rebuild slot is busy, saved files are proven to have changed during the rebuild (for example a day rollover, or a reply being saved), or the time limit is hit, a later open or Retry may try again at least 60 seconds after the previous attempt. A busy slot or a source change is not a failure of the rebuild itself, so it never uses up an attempt: such a chat is retried, 60 seconds apart, until the rebuild runs on a quiet moment. Hitting the time limit counts: at most 3 timed-out attempts per chat per server run. Any other failure, or the third timed-out attempt, stops further attempts for that chat until the server restarts. When no attempt is allowed, or the rebuild fails or is refused, the request returns the original `catchup_limit` unavailable state, with two exceptions. First, the attempt that finds damage in the existing index returns `index_inconsistent`, publishes nothing, and stops further rebuilds of that chat until the server restarts; a later open reports `catchup_limit` again, because the bounded reconcile does not check that part of the index and no new rebuild is attempted. Damage that the bounded reconcile does check before the 64-record count (published root or unpublished tail) stays `index_inconsistent` on every open. Second, if the rebuild was published and the follow-up reconcile fails for a reason other than the 30-second limit, that reconcile's reason is returned and further attempts stop until restart. If the 30-second limit expires during that follow-up reconcile, the published index is kept, the request returns the original `catchup_limit`, and the attempt counts as a timed-out one (class `deadline`): the next open normally only needs the bounded reconcile against the published index, and any further rebuild waits the usual 60 seconds within the 3-attempt limit. A client that disconnects during a rebuild does not stop it or count as a failure; the next open shows the rebuilt history.

The retention sweep does not fail because one chat's index is unavailable for `catchup_limit`, `index_inconsistent` or `index_missing`: that chat is reported only by the `chat history: derived index unavailable` warning below, the sweep's other cleanup (aged sessions, goals, tool results, task runs) still runs, and a manual sweep still succeeds. A storage failure of a chat's index still counts as a sweep failure: the scheduled sweep logs `retention_sweep: sweep failed` at error level, still runs the tool-result and task-run cleanup, and then ends with a warning `retention_sweep: completed with session sweep errors` (`event=retention_sweep_partial`, `session_sweep_failed=true`, plus `removed`, `tool_result_removed`, `task_runs_visited` and `duration_ms`; no error text) instead of the usual info-level `retention_sweep: completed`. A manual sweep answers HTTP 500.

Each rebuild attempt writes one warning-level log line with metadata only (no message content, no file paths). A failed attempt also names its cause: the underlying error text with every path and file name replaced by `<path>` or `<file>`, at most 512 characters, for example `open <path>: permission denied` or `no space left on device`. Separately, the first time a chat's index becomes unavailable for a given reason and cause, one `chat history: derived index unavailable` warning is written:

| Message | Fields |
|---|---|
| `session: chat history index rebuilt` | `session_id`, `trigger` (`catchup_limit`), `action` (`rebuild`), `records` (archive records read), `source_groups`, `partitions`, `bytes` (folder size checked against the limit), `duration_ms`, `attempt` |
| `session: chat history index old generations not retired` | The rebuild published its new index, but removing the old index file failed (for example a permission problem in the `.chat-history` folder): `session_id`, `trigger`, `cause` (sanitized as above). The rebuild still counts as done and spends no attempt; the old file is removed by a later read once the cause is fixed. If the follow-up reconcile cannot remove it either, that request reports `storage_error` until it can. |
| `chat history: derived index unavailable` | Any derived-index failure (from open, reload, attach, Retry, startup reconcile or a save whose index update failed): `session_id`, `reason` (the public unavailable reason, such as `catchup_limit`, `index_inconsistent`, `index_missing`, `storage_error`), `cause` (the internal error text; it can name a file inside the data folder, never message content). Logged once per failure episode: repeats of the same reason and cause are silent until the index is healthy again. |
| `session: chat history index rebuild failed` | `session_id`, `trigger`, `class` (`busy`, `too_large`, `source_changed`, `deadline`, `readiness`, `index_inconsistent`, or the rebuild's own class such as `corrupt_archive`, `unconverted`, `invalid_reference`, `storage_error`), `duration_ms`, `attempt`, `retry` (`after_backoff` or `after_restart`), `cause` (sanitized as above; for `readiness` it starts with the follow-up reconcile's reason, such as `index_inconsistent: ...`) |

Positions identify occurrences, not message IDs, timestamps, model positions or live WebSocket sequence numbers. Treat them as opaque strings; do not sort or decode them. A known expired position remains an ordering boundary. Retention keeps only its opaque token and private rank, not its former ID, timestamp, size, content or disk address. This ledger can grow with expired occurrences on disk; deleting the session removes it. Rich expired index fragments are retired when old-cut readers close. A real removal failure remains pending and is surfaced as a storage failure to the releasing operation, rather than logged and forgotten or hidden by a reselect. Every normal read/reconcile retries retirement even without new expiry, including discovering obsolete generations after restart. An already absent file is successful cleanup. Restore the required filesystem access or release a blocking handle before retrying; canonical accepted content is not rewritten to hide the error.

A page captures a short immutable read cut. Content reads then open and close one bounded record handle at a time, outside session and append locks. Later writes are excluded from that cut. If retention changes the retained set during a read, the result is discarded and selected again. On Windows a genuine sharing violation postpones only that present partition's removal; later eligible partitions are still processed, and the next ordinary sweep retries after the handle closes. Other permission or storage failures are not treated as expiry.

### Paged session API

The messages response is a **`SessionHistoryResponse` envelope**, not a bare array. Read `entries` together with `page_info`, `has_earlier`, `has_later`, and their optional `next_before` / `next_after` positions. The old `X-Has-Earlier-Messages` header is not paging authority. Matching server and browser assets must be deployed together; reload old browser tabs after deployment.

Renaming or deleting one chat uses only `PUT /api/v1/sessions/{session_id}` and `DELETE /api/v1/sessions/{session_id}`, with no sub-path. Unknown sub-paths return `404`. Known sub-paths (`messages` and `tool-results`, including their descendants) answer every method other than `GET` and `OPTIONS` with `405` and `Allow: GET`. The gateway answers `OPTIONS` itself, before the sessions handler runs; browsers send it as the preflight request. Refused requests never rename or delete the chat. The read-only sub-paths are `GET /api/v1/sessions/{session_id}/messages` for history, `GET /api/v1/sessions/{session_id}/messages/{history_position}` for the full-content read of one item, and `GET /api/v1/sessions/{session_id}/tool-results/{ref}` for a stored tool result. A malformed position or ref is refused by that read (for example `400 invalid history position`), never treated as the chat.

| Read | Request example | Meaning |
|---|---|---|
| Latest | `GET /api/v1/sessions/{session_id}/messages` | Default target 40 drawn-row units, ascending results from the recent end, stopping at the latest exact clear marker if reached. |
| Older | `GET /api/v1/sessions/{session_id}/messages?limit=20&before={next_before}` | Nearest predecessors, excluding the supplied position. Use the actual position returned by the preceding response. |
| Newer | `GET /api/v1/sessions/{session_id}/messages?limit=20&after={next_after}` | Nearest successors, excluding the supplied position. This reloads a newer edge dropped while browsing backward. |
| Refresh a loaded interval | `GET /api/v1/sessions/{session_id}/messages?window_start={first_position}&window_end={last_position}&limit=100` | The two bounds are inclusive. Continue backward within this same interval with `before={next_before}` until its own continuation ends; this is not a message-ID lookup. |

For an all-retained-history operation, start with latest and follow `next_before` while `has_earlier` is true. Deliberately continue before reached clear markers when that operation really intends to include pre-clear history. Require progress and valid envelopes on every request; a failed or wrongly shaped response is not an empty page. Do not infer continuation from a full page, a sequence gap or the lexical order of opaque positions. A window-refresh page describes only its requested interval, not the whole conversation.

`limit` is a digits-only integer from 20 through 100; omission means 40. `min_rows` is a digits-only integer from 1 through the effective limit; omission means 20. Duplicates, explicit zero, blank, signed, fractional, exponent and overflowing values are rejected, not clamped. Position syntax, multiplicity and range combinations are also strict. Authentication and addressed-session access precede paging validation. A malformed unknown raw query key or value returns `400` with `invalid history query`; malformed recognized fields retain their field-specific errors. A well-formed unknown or foreign position returns `404`, not a latest-page fallback.

Whole source groups stay together. A finished tool's start/result is one drawn tool row, not two. Cancellation entries remain retained source metadata but add no drawn row; a visible clear divider counts as one. Source-group count and drawn-row count can therefore differ. A group's drawn weight can exceed the requested target. The server's current **4 MiB soft projected-byte target** uses the larger of prepared REST and historical WebSocket encodings, including ownership and relevant context. Once the estimated floor is met, unnecessary additional groups can stop at the budget. The floor and whole groups win: `byte_budget_exceeded` and `budget_override=height_floor|atomic_group` explain an intentional overshoot; `stop_reason` distinguishes soft-byte (`byte_budget`), hard-ceiling (`byte_ceiling`), row, source-cap, clear, end and range-end stops. The advertised budget is a positive integer, not a fixed-value enum.

The 4 MiB soft target is not the only byte rule. `page_info.byte_ceiling` (currently **8,388,608 bytes**, server-owned, not a setting) is a hard **page selection limit** on the same meter: before adding any group after the first, a page whose metered size would cross it stops with `stop_reason=byte_ceiling`, even below `min_rows`. The first group is always returned whole, so a page that consists of exactly one group can be larger than the ceiling; otherwise `projected_bytes` never exceeds `byte_ceiling`. A below-floor `byte_ceiling` page is continued with ordinary contiguous top-ups. The ceiling is not a heap or absolute response-size guarantee.

`min_rows` is an authenticated caller's advisory height estimate, not proof of viewport geometry or a denial-of-service defense. The soft target alone never cuts below it; only the hard ceiling can. Clients measure actual drawn height and request contiguous top-ups where needed; they must not split tools to fit bytes.

Pages carry what is displayed. After all saved corrections are applied, a tool result whose JSON encoding is over 51,200 bytes appears as a `HistoryResultPreview` marker — `{"_history_preview": true, "original_size_bytes": N, "preview": "…"}`, where `preview` is the first at most 4,096 UTF-8 bytes of that encoding, cut on a character boundary. An already-offloaded `_ref` result is unchanged. An ordinary user or assistant message (type `message` or omitted) over 65,536 bytes appears as its first at most 65,536 bytes plus `content_original_size_bytes`; structured entry types (verdicts, fallback notes, system, compaction, notices, cancellation) are never shortened. Tool media and delegate child-session facts are taken from the full value, so they appear exactly as before. This is display only: saved archive bytes, positions and the model's context are unchanged. The `_history_preview` key is reserved for markers the server creates while reading. A saved tool result that itself carries that key is a malformed item, whether or not it looks like a valid marker and whatever its size: the page carriers (messages, session detail and the WebSocket snapshot) and the full-content read all return the existing placeholder for that item, and the key is never sent.

The page reader streams each saved record from disk instead of reading it whole first. While doing so it still counts the record's bytes and checks its saved SHA-256 digest. It does not keep everything out of memory. A string whose JSON encoding is over 51,200 bytes is held only as a bounded preview: roughly its first 64 KiB of text, its first 4 KiB of encoding and its exact sizes. Small values, keys, numbers and the structure of the record are still decoded in full. When a large string must be shown whole, for example tool arguments, media descriptors, a child-session ID or the content of a non-message entry, the owning record and its dependencies are read whole, as before. The private `model_message` member is never sent and keeps no text. For a moment, however, its outline (structure, keys and numbers, with every string emptied) is held so that its types can be checked, then it is dropped. How a read failure shows depends on where it happens. If the record's full byte count and digest still check out but the streamed reading of it failed, only that item becomes the placeholder (**This saved message could not be displayed.**, diagnostic reason `display_stream_unreadable`), never partial or guessed text, and its neighbours still load. Known causes are a field name over 65,540 bytes and a disk read error that clears before the rest of the record has been read. The saved record is unchanged, and the full-content read below reads it whole the ordinary way, so it can still return that message at the placeholder's `history_position`. Other failures make the whole page attempt unavailable rather than one item: a read error that persists while the rest of the record is read, a record shorter than its indexed length, a digest mismatch, or a record that does not decode, including a private `model_message` with the wrong types (`corrupt_archive`). The messages endpoint then returns the sanitized storage `500`, session detail reports unavailable history, and WebSocket attach takes its `live_only` path with `storage_error`, as for any other history storage failure. Neither read shows content when an item carries the reserved `_history_preview` key: both return the placeholder.

At most **2 history page preparations** run at the same time in one server process: messages pages, session detail with history and the WebSocket attach snapshot share these two places. A further request waits for a free place instead of being refused. The wait ends with the request: if the client cancels or disconnects first, no page is prepared and the attempt is recorded with `outcome=abort`. This limit covers only page preparation. It does not limit full-content reads, session metadata loading, response delivery to slow clients or the number of waiting requests, and it is not a limit on the server's total memory use.

| Full-content read | `GET /api/v1/sessions/{session_id}/messages/{history_position}` |
|---|---|
| Returns | `200` with one `Message`: the full public projection of that occurrence after corrections, cancellation and disposition, at the current read cut — never a preview marker, never `content_original_size_bytes`. |
| Access order | The same authentication, main-chat eligibility and session-existence checks as the messages page, before any position work: `404 "session not found"` for a missing session, an ineligible main or absent session metadata. Unreadable metadata or an unreadable workspace record is the existing sanitized `500`, which a client may retry. |
| Position errors | `400 "invalid history position"` for a malformed position; `404 "history position not found"` for an unknown or another session's position; `410 "history entry expired"` only when retention has provably removed that occurrence of this session. No `410` reply carries content. |
| Failures | A missing or corrupt index is the existing `500`, never `410`. A history storage-cleanup failure stays the sanitized storage `500` even when combined with cancellation or an unknown position. |

Session detail remains useful when history is unavailable. An available detail contains `messages`, `page_info` and continuation fields with `history_state.status=available`. An unavailable detail retains authorized `session` / optional `agent_removed` metadata and has `history_state.status=unavailable` with a fixed `reason` / `message`; it **omits** messages and every page/continuation field. Do not interpret it as `messages: []`, deletion or successful history loading. The messages endpoint instead returns the fixed `500` index-unavailable error after missing or inconsistent recovery, or when an over-64 gap could not be self-healed (see [Derived paging index and recovery](#derived-paging-index-and-recovery)). Storage/projection failures retain the redacted storage-error response. Current authorized live controls can remain usable independently of historical reconstruction. In usage accounting, a per-model cache-hit ratio with no recorded input denominator remains `null` (unknown), not an invented zero; it is not a session-detail history field.

When the lifetime accounting baseline is known, the response also includes `session_tokens_total`: the absolute session-wide consumed-token total, independent of the selected page. It is not the sum of `entries`, a context-window size or a last-turn delta. Current session-scoped WebSocket state and live turn `done` statistics publish the same optional absolute field, including current state when history is unavailable. Replay-only `done` and unscoped connection state omit it. Missing or unreadable accounting means this field is omitted, not manufactured as zero; a verified unused session can report its real zero. Session detail's legacy `session.stats.tokens_total` uses the same accounting definition but not the same validity check: after baseline loss it can be zero or partial and unproven. That legacy limitation, including Sessions badges and Usage → By session, remains deferred to [#1430](https://github.com/elicify-ai/omnipus/issues/1430). No lifetime transcript scan or later activity reconstructs the missing baseline. Matching clients must merge absolute observations for the addressed session without lowering a newer total or adding page/replay repeats; omission does not validate or erase a previously seeded legacy number. Existing `Message.tokens` and live `DoneStats.tokens` keep their per-entry and per-turn meanings; `frames_emitted` is only a replay diagnostic.

The response entries keep `history_position` and their recorded `id`. `next_before` and `next_after` exist exactly when their corresponding continuation flag is true and equal the selected first and last positions. Empty and exactly-full terminal pages have no phantom cursor. URL-encode the returned position when using it as a query value.

A saved `provider_fallback` note appears in `entries` — and in available detail's `messages` — as an ordinary entry with `type=provider_fallback`: its `content` is the saved note text verbatim, `model` names the fallback model that actually answered, and the optional `unavailable_model` / `unavailable_code` facts (`rate_limited` or `model_retired`) carry what was recorded when the note was written. Facts an older note never recorded stay omitted (unknown); they are never reconstructed from current settings, and only `model_retired` signals the existing pick-a-new-model hint. The same note replays over WebSocket as a `replay_provider_fallback` frame and was announced live by the separate `provider_fallback` event. A valid saved note is never replaced by the malformed-message placeholder; that placeholder still applies to a genuinely malformed record while its valid neighbours stay intact.

`page_info` preserves effective sizing, logical `row_count`, `source_group_count`, mode, positions, clear/context boundaries, retention generation and bounded public dependencies. Source groups and drawn rows are different: a `turn_canceled` metadata entry keeps its occurrence identity but adds no narration row; a visible clear divider is a system row. The browser normalizes payloads but preserves metadata keys. It validates metadata before committing rows or flags: an invalid individual message with a usable position gets a stable visible placeholder, while contradictory page metadata fails the read.

The browser measures actual drawn height and tops up contiguous pages toward three screens on opening and two new screens during prefetch, stopping at a clear boundary, retained end or visible failure. Range refreshes may need more than five physical pages. A shorter byte-limited page is not by itself proof that the screen-height goal was met.

The canonical [OpenAPI contract](https://github.com/elicify-ai/omnipus/blob/main/contracts/openapi.yaml) defines the complete generated shapes. Offline index preparation and restoration is not a shipped procedure: the standalone repair command was removed by founder decision on 2026-10-27 (greenfield, no upgrade path). Recovery stays inside the product: the bounded reconciliation of a known prefix and the bounded per-chat self-heal described under [Derived paging index and recovery](#derived-paging-index-and-recovery); neither is an automatic API repair loop.

### Content-free history diagnostics

One structured `message=history_page`, `event=history_page` summary records each authorized page attempt, including rejected input, failure or cancellation. Carriers are `rest_messages`, `rest_detail` and `ws_attach`. A servable journal-only attach performs no page attempt and emits no such summary. `success` means public page preparation completed, not that the socket, browser rendering or user acceptance completed. `duration_ms` stops when preparation and validation finish, before HTTP response delivery or WebSocket history/control delivery can block; it is not an end-to-end delivery timer.

| Field group | Recorded fields |
|---|---|
| Classification / timing | `carrier`, `mode`, `outcome`, `duration_ms`, `soft_byte_budget`; validated `limit` / `min_rows`, and `requested_limit` only after successful explicit parsing. |
| Actual archive work | `selected_archive_records` / `selected_archive_bytes`, `lookahead_archive_records` / `lookahead_archive_bytes`, `dependency_archive_records` / `dependency_archive_bytes`, `recovery_archive_records` / `recovery_archive_bytes`, `discarded_archive_records` / `discarded_archive_bytes`; `archive_records_read` / `archive_bytes_read` are their disjoint sums. |
| Other actual work | `disposition_records_read`, `disposition_bytes_read`, `index_bytes_read`, `dependency_count`, `recovery_items`, `recovery_anchor_records`, `recovery_overflow_records`, `retention_retries`. An overflow probe reports 65 recovery items, not a lifetime recount. |
| Successful pages only | `source_group_count`, `row_count`, `projected_bytes`, `has_earlier`, `has_later`, `byte_budget_exceeded`, `stop_reason` (including `byte_ceiling`), `retention_generation`; `budget_override` only for an exceeded budget. |
| Failure classification | `abort`, `invalid_request`, `protocol`, `storage`, `index_unavailable`, `projection_error`; failures do not invent an empty successful page. |

A real generation-cleanup I/O failure is a storage failure even when the same read was also cancelled or could not find a history position. Its page summary records `outcome=storage`, not `abort` or `invalid_request`. On the messages endpoint, an active request receives the existing sanitized session-storage `500`, never a misleading position-not-found `404`; the normal server storage-error log is also written. For a cancelled transport, that storage log and summary are still required, but response-body delivery is not guaranteed. Both causes remain available internally; neither is copied into the response or history summary. Without a cleanup failure, genuine cancellation still records `abort` with no response, and an unknown position still returns `404` with `invalid_request`. This precedence does not turn every carrier into an HTTP error: an active session-detail request still returns its metadata-only `200` with unavailable history, and an available attach transport retains the `live_only` state/control path with `storage_error`. Storage logging happens before cancellation-only delivery shortcuts.

These server summaries contain no session, agent or user IDs, bodies, parameters, results, secrets, raw query text, positions, disk addresses, paths or underlying error causes. Byte counters are actual encoded bytes read, including partial and discarded work, not decoded text size. Zero means measured zero work.

The production browser also records a rejected snapshot commit through the existing rate-limited console diagnostic sink: `event=chatHistorySnapshotRejected`, `phase=snapshot_commit`, and a fixed `kind`. Expected kinds are `schema`, `source_origin`, `protocol_metadata`, and `row_count`; an unclassified exception is `unexpected_exception`, not a fabricated protocol error. The record contains no exception message or stack, source body, ID or opaque position. The history area keeps its visible rejection and Retry; a row-count contradiction cannot replace the prior reader. Valid commits do not emit a rejection record. Ordinary development/test builds suppress this production console sink. These browser diagnostics are not server page-attempt summaries or external telemetry.

Allocation measurements are separate, isolated test evidence: `message=history_page_measurement`, `case=short_prefix|long_prefix`, positive `sample_count`, validated `limit` / `min_rows`, and nonnegative `allocated_bytes` per complete real reader-plus-carrier operation. Fixture construction and unrelated activity are outside that measurement. There is no concurrent production per-request heap-delta claim. A missing receipt is unverified, not zero allocation or a pass.

## Live event stream

While a turn is running, the agent loop emits typed events into the in-process event bus (`pkg/agent/events.go`). The event kinds in `pkg/agent/events.go::EventKind` (the names come from `eventKindNames`, which is the complete list):

| Category | Events |
|---|---|
| **Turn lifecycle** | `turn_start`, `turn_end`, `turn_timeout` |
| **LLM lifecycle** | `llm_request`, `llm_delta`, `llm_response`, `llm_retry`, `empty_response_retry`, `provider_retry`, `provider_fallback` |
| **Context management** | `context_compress`, `compaction_retry` |
| **Tool execution** | `tool_exec_start`, `tool_exec_end`, `tool_exec_skipped`, `tool_result_projection` |
| **Sub-turns (sub-agents, spawn)** | `subturn_spawn`, `subturn_end`, `subturn_result_delivered`, `subturn_orphan` |
| **Steering / interrupt** | `steering_injected`, `follow_up_queued`, `interrupt_received` |
| **System / errors** | `error`, `rate_limit`, `background_process_kill` |
| **Channel / user-facing** | `whatsapp_pairing`, `notification`, `system_line` |
| **Tasks, plans and goals** | `task_status_changed`, `plan_status_changed`, `goal_status_changed`, `loop_status_changed`, `task_run_status`, `goal_outcome`, `judge_verdict` |
| **Helpers** | `subagent_message`, `subagent_state` |

The `provider_fallback` event is emitted live when a fallback model answers, including ordinary chats and scheduled turns. Connected chat views receive it without a refresh. The saved fallback note is separate: it is written at turn end, after the assistant answer, once per reply and unavailable/answering model pair. Repeated fallback events for that pair within one reply do not add duplicate visible notes; a later reply with the same model pair but another cause saves its own note.

If an event cannot be published because its agent loop or event bus is missing, the server logs **Agent event suppressed: publisher is not initialized** at warning level. The `reason` is `nil_loop` or `nil_event_bus`; `event_kind`, `agent_id`, `turn_id` and `source` identify the attempted event. The `suppressed_total` field counts these suppressed emissions across the current server process. The warning does not include the event payload. It identifies a missing event publisher, not necessarily a failed model call.

### Who consumes the events

#### WebSocket subscribers (SPA chat view)

Every event is fanned out to connected clients. The chat UI shows the live progression: "Tool call: search_web" → "Tool call complete" → "LLM response streaming" → "Turn end". This is what gives the chat its real-time feel.

#### Subprocess hooks

External processes can subscribe to the same event feed via JSON-RPC over stdin/stdout. Every event becomes a `hook.event` notification. Authors observe (read-only), or in-process hooks can intercept and rewrite. See [hooks](../hooks/README.md). The wire format uses the canonical string name of each `EventKind` so authors don't carry private int → name tables (per issue #164).

#### Audit log

A subset of security-relevant events (tool calls, denials, sandbox state changes, cancel events, rate limits) are mirrored into `~/.omnipus/system/audit.jsonl` with HMAC chain integrity (#155 hardening, item 1). See [Security for users](../security.md).

Stop and cancel requests write these audit events:

| Event | Level | When |
|---|---|---|
| `turn.cancel.attempt` | INFO | Every Stop request, including duplicates and requests that find nothing running. `was_fired` says whether it interrupted a turn. One row per request. |
| `turn.cancelled` | INFO | A cancelled turn has fully exited; carries `cancel_method` (`graceful` or `hard`) and the descendants cancelled with it. |
| `turn.cancel.stuck` | WARN | The turn did not exit within 3 seconds of the forced stop and was detached. |
| `turn.cancel.background_killed` | INFO | The cancel killed the session's background jobs (the count may be 0). Written whether or not a turn was running. |
| `cancel.abuse_pattern` | WARN | One person and channel sent 10 or more cancel requests within 60 seconds. |

### Event payload shape

Every event carries:

```go
type Event struct {
    Kind    EventKind                  // canonical string on the wire
    Time    time.Time                  // JSON tag "Time"
    Meta    EventMeta                  // JSON tag "Meta" — see below
    Payload any                        // event-specific fields
}

type EventMeta struct {
    AgentID      string `json:"AgentID"`
    TurnID       string `json:"TurnID"`
    ParentTurnID string `json:"ParentTurnID"`
    SessionKey   string `json:"SessionKey"` // NOT "SessionID"
    Iteration    int    `json:"Iteration"`
    TracePath    string `json:"TracePath"`
    Source       string `json:"Source"`
}
```

Note: the Go struct uses the field name `SessionKey` (not `SessionID`) on the `Meta` substruct. The legacy `SessionID` field on the top-level `Event` struct is no longer present — call sites that read correlation IDs use `Meta.SessionKey`. The wire field is a JSON object (`"Meta": {...}`), not flat top-level keys.

For `tool_exec_start` the payload includes the tool name, arguments preview, and iteration. For `llm_request` the payload includes the model, message count, token budget, and tool list size. Full reference: read the call sites of `eventBus.Publish` in `pkg/agent/loop.go`.

### Buffer sizes

The observer subscription buffer is 1024 events (`pkg/agent/hooks.go::hookObserverBufferSize`, raised from 64 after a sustained-burst load test in #165). A slow consumer that falls behind drops events past the buffer rather than blocking the agent loop (a few critical event kinds get one short bounded wait first). The event bus keeps a drop count per event kind, `EventBus.Dropped(kind)` (`pkg/agent/eventbus.go`), for monitoring.

## Putting it together

A normal turn produces, in order:

1. `turn_start` event → SPA shows the spinner
2. Transcript entry: `type=message, role=user, content="..."` lands on disk
3. `llm_request` → SPA shows model + tool count
4. `llm_response` → SPA shows assistant message streaming in
5. `tool_exec_start` for each tool call → SPA renders tool-call chips
6. Transcript entry: `type=tool_call` per tool, with full params + result
7. `tool_exec_end` per tool
8. Final assistant text → second LLM round → `llm_response`
9. Transcript entry: `type=message, role=assistant, content="..."`
10. `turn_end` → spinner clears

Everything is captured. Nothing is silent. An operator can audit any turn after the fact by reading the JSONL; a developer can subscribe live via a subprocess hook to watch every event as it happens.

## Model-call cache accounting

The existing **Usage** screen shows recorded token totals and cache-hit percentages
by agent and provider. There is no caching settings page. For call-by-call details
from the agent turn loop, use the application log's `llm_usage` line.

### Enable the info line

The shipped application log level is `warn`, so this line is hidden by default.
Set the existing `gateway.log_level` to `info`, or start the gateway with the
existing environment override:

```sh
OMNIPUS_LOG_LEVEL=info omnipus gateway
```

Restart a running service with that environment variable to apply the override.
This changes the application-wide level; there is no separate cache log level.

Each successfully completed model request made through the agent turn loop emits
one info line, including requests that report no usage or zero cache tokens. This
is not a log of every provider request made by Omnipus: auxiliary calls such as
automatic recaps, fallback goal compilation and audio-model transcription run
outside this accounting path. A provider error remains an error; it is not
converted into a successful, zero-token call. Within the turn loop, if a failed request already
reported billed usage, those tokens count once against that request's provider,
even when another provider answers successfully afterward. A failed streamed
request keeps the input and cache counts already received, plus the latest reported
output count. Missing usage is not guessed. These failed attempts do not emit a
successful-call `llm_usage` line.

For Anthropic-protocol HTTP errors, the connector retains at most 8 KiB of the
response for error classification and uses at most the first 512 bytes, followed
by an ellipsis when needed, in the error preview. This is a size limit, not prompt
redaction: a provider can still echo text within that preview. Retry timing and
request identifiers from the response headers remain available to the retry path.

An example successful-call accounting message is:

```text
llm_usage provider="anthropic" model="claude-sonnet-4-5" agent="mia" session="session-example" call="call-example" uncached=1000 cache_read=8000 cache_write=2000 output=500 total=11500 billing=priced cost_usd=$0.0204
```

The amounts above are illustrative: actual prices come from the current catalog,
not a price list maintained inside Omnipus.

| Field | Meaning |
|---|---|
| `provider`, `model`, `agent`, `session`, `call` | Application-written identifiers that correlate the request with its conversation and producer |
| `uncached` | Input tokens not read from or written into the provider cache |
| `cache_read` | Input tokens reused from the provider cache |
| `cache_write` | Input tokens written into a cache on this request |
| `output`, `total` | Output tokens, and the sum of all four token portions |
| `write_5m`, `write_1h` | Separate write counts when the provider reports the lifetime split |
| `billing` | `priced`, `unpriced`, or `subscription` |
| `cost_usd` | Catalog-priced portions only; absent for subscription and fully unpriced calls |
| `unpriced_tokens` | The portion that has no price; present when positive |
| `one_hour_rule` | `cache_write_1h`, `2x catalog input`, or `unpriced`, when a one-hour write needs that rule |

The line contains only normalized numeric counters and application-written
identifiers. Unknown usage fields, strings, arrays and objects from the provider
are excluded. Fewer than 32 counters are emitted. Prompt text, tool arguments,
provider error bodies and credentials are not part of this line. The existing
credential scrubber still runs before the application log is written.

Recognized token counters must be non-negative integers within the supported
integer range. Invalid individual values are ignored. Omnipus also checks the
combined lifetime-write count and the full token total: if either sum cannot be
represented, it rejects that usage response rather than storing wrapped or
negative totals. This is input validation, not a token or spending limit.

### Read the hit percentage and billing classification

```text
cache-hit ratio = cache_read / (uncached + cache_read + cache_write)
```

A ratio of `0.8` is **80%**. When the denominator is zero there is no percentage;
that is not a measured 0% hit rate. Output tokens are not in this denominator.
The existing `GET /api/v1/stats/tokens` route exposes `cache_hit_ratio`,
`by_provider`, `unpriced_tokens`, and `subscription_tokens`. Cached totals on the
Usage screen include both reads and writes; the hit percentage uses reads only.

These figures use Omnipus's normalized usage counters. Where a provider has not
documented whether cached tokens are already included in its reported prompt
count, Omnipus preserves that prompt count rather than guessing a subtraction
rule. This currently applies to Google's optional cache counts. Treat those rows
as normalized accounting figures, not a provider-confirmed reuse percentage.

| Classification | Interpretation |
|---|---|
| `priced` | At least part of the call is priced from the catalog. Published zero prices remain real zero prices. A missing ordinary cache price uses that band's input price. |
| `unpriced` | The catalog has no usable input price, or none of the call's consumed portions can be priced. Tokens still count. No old fallback dollar rate is substituted. |
| `subscription` | A ChatGPT sign-in call counts cached and uncached tokens but records no API dollar cost, even when its model has a catalog API price. |

A call can be mixed: for example, a provider with a priced five-minute cache
write but no published one-hour write price and no documented one-hour multiplier
records the five-minute cost, stays `billing=priced`, and separately reports the
one-hour tokens as `unpriced_tokens`. It does not discard the known cost or call
the unpriced portion free. Native Anthropic's documented one-hour multiplier is
2 times catalog input when the catalog does not supply `cache_write_1h`.

### Request layout

Caching does not change who supplied a message. Current-sender, session and
runtime metadata remain in the system context—the request's instruction prefix.
Only the changing clock, tool-summary, scratchpad and goal-checklist notes follow
the conversation in one user-role text block. Skill-use guidance remains in the
stable instructions and Skills menu; no per-request skill reminder is added.
When a turn is assembled, its current user message retains its caption and
attachments immediately before that block. Tool-call follow-ups keep complete
call/result groups ahead of the notes. Removing old history from the live window
does not remove the original system instructions.

On thinking-enabled Anthropic tool turns, the original signed thinking and
redacted-thinking blocks are retained in private model history and replayed
before the tool call on the continuation request. Their signatures and redacted
data are not rewritten or included in the accounting log. A synthesized answer
assembled from several truncated replies does not inherit one reply's signature.

### Stored accounting for each call

Each successfully completed model call made through the agent turn loop has its
own assistant accounting entry in that session's transcript. A failed turn-loop
attempt also has an accounting entry when the provider reported billed usage.
These entries store the provider and model identifiers, billing classification,
token portions, and the five-minute and one-hour write counts when reported. A
call that returns no visible text can have an entry with empty content; that entry
does not create an extra chat bubble. The auxiliary calls listed above are not
included in this accounting path.

A turn can contain several accounted calls. Its summary totals are not an
additional charge, and a later engine-generated notice does not count those
tokens again. Each accounted call is priced once at its provider boundary.
Reloading a session uses the stored cost and classification; it does not reprice
earlier calls from a newer catalog.

A successful request with zero cache reads is an ordinary miss. For a live cache
proof, however, send the same conversation twice: the second request must report
more than zero cache-read tokens. HTTP success alone is not proof of caching.

## Provider and connection diagnostics

These lines are written to the server log at level `warn`. The provider's own words (`provider_says`) are masked before they are logged.

| Log message | When it is written | Fields |
|---|---|---|
| `provider attempt failed` | Once for every request that was actually sent to a model provider and failed. Nothing is written for a request that worked, or for one you stopped | `failure_class` (`network`, `api` or `unknown`), `reason`, `provider`, `model`, `attempt_seq`, `candidate` (0 for the main model, then each fallback), `retry_round`; when known also `host`, `http_status`, `request_id`, `provider_says` (the provider's own words, masked), `session_id`, `turn_id` |
| `provider incident started` / `provider incident ended` | A provider problem opens or closes a notification-centre entry (see [Notification-centre entries](../troubleshooting.md#notification-centre-entries-for-provider-and-resource-problems)) | started: `kind`, `provider`, `reason`, `episode` (`open`, or `reopen` when the same problem came back within 10 minutes); ended: `kind`, `provider`, `duration_ms`, `attempts`, `affected_chat_count` |
| `resource incident started` / `resource incident ended` | The same, for low memory, low disk space and the reduced number of agents that run at once | started: `kind`, `resource` (`memory`, `disk` or `concurrency`); ended: `kind`, `resource`, `duration_ms` |
| `client connection outage` | A browser tab reports that its connection to the server was lost and has come back (see below) | `user`, `client_outage_kind`, `started_at`, `ended_at`, `observed_duration_ms`, `max_possible_duration_ms`, `reconnect_attempts`, `page_reloaded` |
| `ws: connection closed unexpectedly` | A browser's live connection closed without a normal goodbye | `chat_id`, `user`, `connection_age_ms`, `error` |

**Network or API?** Search the log for `provider attempt failed` and read `failure_class`. `network` means no reply came back from the provider's address; `reason` says why (`dns_failure`, `connection_refused`, `network_unreachable`, `tls_failure`, `timed_out` or `connection_dropped`), and `http_status` is absent. `api` means a reply came back and the provider refused or failed the request; `reason` is `http_status` (the status code is in the `http_status` field, and the provider's message in `provider_says` when it sent one) or `invalid_response` (the reply could not be read). `unknown` means Omnipus could not tell which of the two it was.

The disk-space entry looks only at saves inside the Omnipus data folder. Saves of the notification list itself are ignored, so a full disk cannot trigger an endless loop of entries about itself.

### Reporting a lost browser connection

`POST /api/v1/client-events/connection-outage` lets the web app report, after the fact, that it lost its live connection to the server. The server writes the `client connection outage` line above and answers `204`. `observed_duration_ms` is how long the browser saw the connection down; `max_possible_duration_ms` is measured from the last moment the browser knew the connection worked, so the real outage lies between the two.

| Rule | Value |
|---|---|
| Who may call it | A signed-in user (bearer token or the web app's session) |
| Size of one report | at most 4 KiB; a larger report is refused with `400` |
| How often | 10 reports per minute per user; beyond that `429` with a `Retry-After` header |
| Outage length | an outage longer than 7 days, an end time before its start, or an end time more than 5 minutes in the future is refused with `400` |
| Repeats | A report with a `report_id` the server has already seen is answered `204` and not logged again. The server remembers the last 1,000 report ids for 24 hours, in memory only, so a repeat can be logged twice after a server restart or after 1,000 newer reports |

Reporting is best effort: a report that never arrives is simply missing from the log. Two tabs that both lost their connection send two reports. A tab keeps at most 5 reports waiting to be sent; beyond that the oldest is dropped. A waiting report is kept across a reload of the page, and is dropped after 24 hours or when the tab is closed.

## See also

[Hooks](../hooks/README.md) explains how to write a subprocess hook that consumes the event stream.

[Security for users](../security.md) covers the audit log and sensitive-value filtering.

[Memory](../memory.md) describes how transcripts become memory via auto-recap at session close.
