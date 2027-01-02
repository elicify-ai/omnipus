# pkg/session — session store, lifecycle records, retention

UnifiedStore (transcripts + meta), LifecycleStore, MessageInboxStore,
day-partitioned transcript files, and the retention sweep. Interfaces in
`session_store.go`; the ADR-057 unified surface is `unified_api.go`.

## Running tests here

`CGO_ENABLED=0 go test -tags goolm,stdjson -count=1 -p 1 -run
'^TestStripedSessionLock_ShardIsolation$' ./pkg/session/`

## Session locks: independent shard pools, a chat gate, and a history owner

Two pool CLASSES with separate state, each 64 shards of FNV-32a keyed
mutexes: the session pool (`unified_lock.go::u4SessionStripedLock`, held by
`unified.go::UnifiedStore`) and the lifecycle pool
(`lifecycle_lock.go::lifecycleStripedLock`, instantiated by BOTH
`lifecycle.go::NewLifecycleStore` and
`message_inbox.go::NewMessageInboxStore`). The session pool's shape was
copied VERBATIM from the lifecycle pool — do not reinvent the hashing
scheme.

Lock order (FR-050, stated in `unified_lock.go`'s package doc):
**sessionLock(id) → cacheMu, one-directional** — never the reverse, and
`cacheMu` is never held across an `os.*`/`fileutil.*` call (FR-049). The
wider order (ADR-086) is goalLock(goalID) → sessionLock(sessionID) →
cacheMu. `unified.go::GetMeta`'s fast path takes `cacheMu` and the shard
sequentially, not nested — that does not invert the rule.

### Per-session history owner — not another shard pool

`chatHistoryOwner` is obtained through `historyOwner` for one
canonical session. `reconcileChatHistoryIndex` holds `owner.mu` across bounded
reconciliation I/O. It briefly takes the session shard and archive append mutex
to capture source ends, releases them for content I/O, and takes the shard again
for root publication. The chat gate is a separate, per-chat lock for staging
canonical writes and window changes. Do not describe this owner as an I/O-free mutex.

| Boundary | Required discipline |
|---|---|
| Blocking reconciliation | `owner.mu` precedes the session shard; capture can then take the archive append mutex. The existing shard-to-`cacheMu` order still applies. |
| Canonical append | Stage under this chat's shard and gate. Admit a numbered cut before releasing them, then wait without either lock. The save worker confirms canonical bytes before publishing their derived page work. |
| Reverse nesting | Never acquire `owner.mu` while holding a session shard. Never hold a shard, chat gate or archive append mutex across the save worker's disk confirmation. |
| Lifecycle shards | These remain a different pool. History reconciliation does not acquire them; no history-owner/lifecycle-shard nesting order is established. Do not introduce such nesting merely because both use session identifiers. |
| Generation pins | The owner's separate `refsMu` guards pin/retirement bookkeeping. A selected generation stays pinned through tree/content use; close the handle before releasing its pin, including on errors or panic. The release callback returns cleanup errors; surface them rather than hiding them in reselect. Failed retirement stays pending and normal reconciliation retries it, including zero-mutation reads. Reader body I/O holds neither shard nor archive append mutex. |

Sources: `chat_history_index.go::reconcileChatHistoryIndexWith`,
`chat_save_admission.go::beginChatWriteMode` and `chat_save_admission.go::chatWrite.finish`.

## One session shard at a time

- `retention_sweep.go::RetentionSweep` checks each chat separately. Waiting for a
  save never holds the session shard, chat gate, or history owner. Stage expiry
  images under the locks and admit them in order, then release the locks for
  confirmation. Recheck the same directory and drain again before any further
  removal. History reconciliation, expiry notices and goal retention run
  outside the sweep's per-chat shard holds.
- `unified_api.go::CreateSessionWithID` reads parent metadata under the parent's
  shard, releases it completely, then takes the child's shard. The locks are
  sequential, never nested (`TestCreateSessionWithID_NeverHoldsTwoSessionShards`).

## Durability — Save is a no-op; the addressed archive is append-only

`archive_backend.go::archiveBackend.Save` and `unified_write.go::UnifiedStore.Save`
return nil unconditionally. `Save` is not a confirmation boundary. Ordinary writes
wait for their own confirmation; explicitly opted-in turn writes wait at the turn's
save boundary. A refused confirmation is not retried. The confirmed prefix stays
readable; a refused tail can still leave bytes on the drive.

- `archive_day_store.go::ArchiveDayStore` stores newline-framed records by UTC
  day. `ordinal_index.go::appendIndexed` stages a canonical line and its
  ordinal row; `chat_saver.go::confirm` confirms the required files and names.
  The offsets table is derived and rebuilt from the rows when it disagrees.
- `archive_backend.go::stageMetaImageLocked` stages the exact `backend_meta.json`
  image for the same cut. The worker confirms the temporary file before replacing
  the published name, then confirms the directory where supported.
- `archive_recovery.go::repairChatOnOpen` can cut a proven torn tail and repair
  the corresponding ordinal suffix. A missing old partition is not evidence to
  cut an ordinal, and corruption inside the archive is not a torn tail.
- Rollback never shrinks the archive: `archiveBackend.RollbackWindow` records an
  aborted span as retained but excluded. A kept window is dropped at the real
  end of a turn, not on `Save`.

## Paged chat history and derived publication

`ReadChatHistoryPage` is the bounded display reader, not a wrapper around a
lifetime `ReadTranscript`/`ReadTranscriptView` scan. Whole source groups are
selected at an immutable cut; selected content and dependencies are read after
capture locks are released. The gateway must supply the real carrier weigher;
there is no guessed default weight in the session package.

| Invariant | Rule |
|---|---|
| One content authority | Canonical append-only archive bytes hold content. The `.chat-history` index is derived, content-free occurrence/correction metadata, not another transcript. |
| Publication order | Fsync canonical acceptance first, then derived copy-on-write node frames and transaction footer, then publish the checkpoint/root. An index failure must not relabel an accepted canonical save as unsaved. |
| New identity | Publish the verified empty baseline before making a new session identity readable. Never infer an empty conversation from missing or inconsistent derived state. |
| Live publication | The save worker applies at most 64 confirmed archive/disposition/deletion facts per step and checks for pending canonical saves before the next step. A busy owner does not lose the queued work. |
| Live reads | Read one fixed cut on a private tree in chunks of at most 64 facts, with one cumulative 8 MiB held-node cap and no writes. Queued work alone does not force the reader to wait or certify staged bytes. Only the cap, a needed retention root or a known cold gap uses publication fallback without holding a lock or preparation slot. A refusal reuses the same pin and trims the original cut. Without confirmed live work queued before refusal, keep the 64-fact recovery limit. If the trimmed cut exceeds the applicable limit, serve the last published page with the refusal. |
| Cold recovery | Reconcile at most 64 combined archive/disposition/deletion facts from a valid checkpoint; the 65th refuses (`catchup_limit`). Do not retry-walk a larger cold gap in batches. Ordinary appends can confirm while the cold owner reads a fixed suffix; rollover waits for the open source paths, and derived confirmation is exclusive for that chat. Derived-index damage (published root/tail) is checked before collection and refuses as `index_inconsistent` whatever the lag. |
| Demand self-heal (#1470) | Only demand paths (`CheckChatHistoryReadiness`, `readChatHistoryPage` via `reconcileChatHistoryIndexOnDemand`) may rebuild ONE session's index, and only on a pure `catchup_limit`; boot and the retention sweep use the non-healing `reconcileChatHistoryIndex`. `chat_history_heal.go::healChatHistoryOwned` holds `owner.mu`, takes the process-wide `chatHistoryHealSlot`, refuses a source over 32 MiB, builds with the demand options (strict existing-index proof; `source_changed` only on proven source movement) under a detached 30 s context, retires through the runtime owner in the store's path spelling, and proves readiness with one bounded reconcile. Its source scans permit rollover and treat proven movement as transient. The fresh generation and its checkpoint confirm in separate write phases; neither can overlap a same-chat canonical confirmation. Never build a baseline for a missing index or heal any `index_inconsistent` cause. |
| Retention | Preserve only opaque token/rank tombstones for expired occurrences. Rich generation retirement waits for old reader pins; genuine Windows sharing-busy is not proof that a partition disappeared. |
| Offline repair | The explicit `PrepareChatHistoryIndex` builder reconstructs the derived index from retained canonical bytes with the same reducer as the online path; the demand self-heal reuses it in-process (with its strict demand options). The standalone repair command that once shipped beside it was removed by founder decision 2026-10-27 (greenfield, no upgrade path). The builder is not an application-startup or ordinary-send fallback and must not invoke the gateway/projector/model to reconstruct the index. |

Sources: `chat_history_select.go::readChatHistoryPage`
and `chat_history_storage.go::historyPublish`.

## Two id namespaces, compile-enforced

`ids.go::SessionID` vs `ids.go::RoutingSessionID`: the routing id equals
the ROOT's SessionID and must never resolve store-backed state for anyone
but the root (this confusion was bugs #576/#577). `CreateSessionWithID`
refuses a colliding caller-supplied id loudly (FR-096). Scheduled-session
ids are ULIDs (`NewScheduledSession`).

A MAIN session's id is COMPUTED, never minted or stored:
`main_session.go::MainSessionID` joins the pair as
`main-session-<workspace>+<agent>` — the `+` cannot occur in either validated
component, so two distinct pairs can never collide on one id. Each component
keeps its own 128-byte bound; the computed id is capped at 255 UTF-8 bytes
(the directory-name limit) and above it the store REFUSES with a visible
error, storing nothing — no hash, truncation or replacement id.
`unified.go::getOrCreateMainSession` (behind `GetOrCreateMainSession` and
`GetOrCreateMainSessionOwned`) is the only creator, and it treats a
read error on that id as the BDD-01.4 refusal, NOT as a cache miss: only a
genuinely absent record creates. A stored record whose owner, workspace or
type does not match the pair is refused untouched, never adopted or repaired.

Main owner (a person's username, attribution only — never access control):
`unified_main_owner.go::GetOrCreateMainSessionOwned` stamps it only in the
creating write and returns an existing main unchanged (the plain
`GetOrCreateMainSession` creates ownerless). `AdoptMainSessionOwner` gives an
ownerless main its first owner as one compare-and-set under the session shard
plus the meta.json sidecar flock, re-reading meta.json inside that hold, and
changes ONLY `owner` — meta.json's own `updated_at` and stats.json are kept,
so adoption is not activity and never re-orders session lists.

## A meta.json that fails to parse stays invisible

`unified.go::UnifiedStore`'s cacheLoadFailures: a session whose meta fails
to load once is excluded from metaCache — and therefore from
ListSessions — for the entire process lifetime; it does not self-correct
without a restart. Observable only via CacheLoadFailureCount.
