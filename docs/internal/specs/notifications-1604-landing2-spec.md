Status: Approved

# #1604 second half — scope, steps, re-grounding and traceability

**Stage:** Spec, checkpoint 1 draft. Written 23 Dec 2026 by Team B (owner of all of #1604 from landing 2 on, founder Q110 A, 3 Dec 2026).
**Normative design:** `docs/internal/specs/notifications-spec.md` (the "main spec"), including the landing-2 rulings ported into it on 23 Dec 2026 from `backup/notifications-1604-mac-l2` (commits `a97d2d388`, `b825222d1`, `e1de566a3`, `3511ae622`). Where this file and the main spec disagree, the main spec wins, except on scope, steps and the dated rulings in §3 and §5 here, which this file freezes.
**Not "Part 2".** In the main spec, "Part 2" is external delivery through channels (§1.2, §29). It is out of scope here. This file is the second half of Part 1.

**Authority**

| What | Source |
|---|---|
| Second half = the 8 kinds, calm chat lines, Detail level, pop-up clean-up, outage report | Founder, 4 Dec 2026 04:57Z, #delivery (message 1578274013547864255): "ok that is ok keep the 2 landings as planned"; recorded on issue #1604 |
| Build everything as designed on 4 Dec | Founder, 22 Dec 2026, Q10 (`omnipus-coordination/founder-answers/2026-12-22-all-open-22-questions.md`); relayed 22:20Z (`decisions/2026-12-16-ca-rulings.md`, entry 22:23Z 22 Dec) |
| Two steps, content unchanged; missed runs via `schedule_failed` (every missed run, with or without a source chat; Chief Architect on spec `653777c7b9`); step-2 areas one-sided with two frontend developers; no 392-entry wording manifest; voice guard and T-47 inventory stay; unknown no-shape keys stay "later"; five Stop classes match release; D48 sentence allowed; U13 browser offline on Fly, U23 on a real laptop; no founder question | Chief Architect, 23 Dec 2026 03:00Z (`decisions/2026-12-16-ca-rulings.md`, entry 03:00Z 23 Dec; comment on issue #1604) |
| Earlier landing-2 rulings (wire `SystemLine` trim, Stop sentences, save-failure rule, record-line producer, §14 fits, D73/D74 WARN fields, `bad_model` copy, 13.6/13.7 lines, detail-level readers, L6 readings) | `decisions/2026-12-02-ca-1604-landing2-spec-check.md` (with its addenda of 3 and 4 Dec) |

**Source material, not a base.** The 3–4 Dec branches may be read and ported file by file onto a fresh branch from the release. They are never merged as they are: `backup/notifications-1604-l2-be` 3511ae622 (server, includes the Mac's 24847c2df), `backup/notifications-1604-l2-fe-s` 0928e5e677 (system lines, connection text, outage client), `backup/notifications-1604-l2-fe-d` bb3416d4d (Detail level, L6 tool lines, docs), `backup/notifications-1604-l2-ta` b2b18438a (tests). Chief Architect, 22 Dec 2026 12:39Z.

---

## 1. Bottom line

When both steps have landed, Part 1 is complete:
- all 19 kinds have real producers;
- every system message in a chat is one calm line, saved and replayed the same way;
- each person picks Normal, Verbose or Debug;
- connection problems are logged and reported, including outages the browser saw;
- pop-ups appear only for centre events, and own-action results show on the page.

Step 1 delivers the chat and server half. Step 2 delivers the pop-up clean-up, by screen area, on the trains that follow. **Out of scope:** Part 2, raw capture of successful provider traffic (#1546), and unknown keys with no recognisable shape in the log (§3.4).

## 2. What landing 1 already delivered (regression only)

Landing 1 is PR #2117 (merge `de0347e69f25`, 18 Dec 2026). It delivered:
- the centre with 11 kinds (`pkg/notifications/catalogue.go::landingOneCatalogue`);
- preferences and the pop-up host (`src/components/ui/toast-container.tsx`);
- masking of notification titles and bodies (`pkg/logger/mask.go::MaskSecretTextOrFailure`);
- the `bad_model` copy;
- auto-approve OFF surviving a restart (`docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md`).

The #1857 turn-failure kinds (§13.8) are on release too (`pkg/agent/failure_kinds_1857_test.go`). Both steps keep all of these green.

## 3. Scope per step (frozen at each step's build start)

### 3.1 Step 1 — chat lines, the 8 kinds, Detail level, outage report

| | In step 1 |
|---|---|
| Work packages | WP-0 rest (§7.4, §7.5); WP-2; WP-3; WP-6 for step-1 sentences (catalogue rows, Stop and record lines, connection lines, centre titles of the 8 kinds); WP-7 for step-1 behaviour |
| Spec sections | §6 (the 8 kinds join; `stop_notice` leaves the centre); §7.4; §7.5; §11 (all of it, except the §11.2 `system_overload` row, which goes with §10.2 in step 2); §12; §13.1–13.4, 13.6, 13.7; §14.1–14.4; §15.1 masking at the point where the provider's answer comes in, and of the whole response before the message is picked out (D81); §16 row "Superseded Verbose chat"; §16A for system lines and the Detail level control; §3.3 here (missed runs) |
| FRs | FR-002 (all 19), FR-011, FR-012, FR-013, FR-022 (the `stop_notice` exception ends), FR-030…FR-036, FR-040…FR-042, FR-050…FR-053, FR-054 as narrowed in §3.5, FR-055, FR-056, FR-060…FR-065, FR-068, FR-070 (ingress and whole response), FR-073, FR-083 (step-1 surfaces), FR-091 (step-1 pages), FR-L2-1…FR-L2-8 (§5) |
| Success criteria | SC-001 (19 kinds), SC-005, SC-006 (all six surfaces), SC-007, SC-008, SC-010 (step-1 rows), SC-012 (DS-OUT-CLIENT rows), SC-013 (step-1 pages) |
| Tests | T-10, T-11, T-12, T-13, T-14, T-15, T-16, T-17, T-18, T-19, T-22/T-42 (19-kind rows), T-24 (19), T-26, T-27, T-28, T-29, T-34, T-35, T-38, T-45, T-46, T-47 as narrowed in §3.5, T-48, T-51, T-57, T-58, the S-117 and S-52/S-130 rows of the landing-2 test plan, and the §3.3 rows |

### 3.2 Step 2 — pop-up clean-up, page indicators, the 7 new homes, modal deletion

Delivered by screen area, one area per train after step 1 (the PM confirms the order). The content is unchanged from the main spec.

| | In step 2 |
|---|---|
| Work packages | WP-4 rest (§10.2 page indicators); WP-5; WP-6 for the sentences of the surviving or new page results; WP-7 for step-2 behaviour |
| Spec sections | §10.2 (all 10 rows, including w4-087 `system_overload` and its §11.2 row); §16 (own-action pop-ups, event-raised modals, top-right badges, the D78 homes and the four journeys); §16A for page indicators and result areas |
| FRs | FR-023, FR-024, FR-080, FR-081, FR-082, FR-083 (step-2 surfaces), FR-091 (step-2 pages) |
| Success criteria | SC-003, SC-004, SC-010 (step-2 rows), SC-013 (step-2 pages) |
| Tests | T-36, T-49 (step-2 surfaces), T-50, the SC-003 grep test, a per-area audit check (every `addToast` call of the area handled per its recommendation) |

**Areas.** Each area is one landing on a train, in this order unless the PM sets another. **Every step-2 area is one-sided (screens only).** It changes only `src/**` and `docs/**` and needs no server or contract change, so it has no backend developer (Chief Architect, 23 Dec 2026).

Each area has two frontend developers, split by directory so that no file has two writers:
- Each §10.2 row or D78 home belongs to the developer who owns the file holding its pop-up call.
- A new component for a page result goes in a new file that this developer writes.
- If a home must change an existing file of the other developer, that is a change request to that developer, never a second writer.

| Area | Frontend developer 1 (files) | Frontend developer 2 (files) | D78 homes and §10.2 rows inside | Other |
|---|---|---|---|---|
| S2-a | `src/components/chat`, `src/components/layout`, `src/components/notifications`, `src/components/search`, `src/components/agents/ToolApprovalModal.tsx` (delete), `src/lib/featureSwitches.ts` | `src/store/**`, `src/hooks/**`, `src/lib/**` (except `featureSwitches.ts`), `src/routes/**` | dev 1: w3-010 preview-link helper text (`IframePreview`), w3-018. dev 2: w4-088 Verbose status line, w4-047, w4-048, w4-062, w4-068, w4-085, w4-086, w4-087 | dev 1 deletes `ToolApprovalModal` and `INLINE_TOOL_APPROVALS_ENABLED` (FR-023) |
| S2-b | `src/components/workspaces/**` (18 files, 62 calls on release) | `src/components/calendar`, `src/components/screens`, `src/components/panel-shell`, `src/components/rooms` (8 files, 25 calls) | dev 1: w2-048 team-page Undo area, w2-041 assignee warning. dev 2: w2-055 Calendar Undo area, w4-001/002/003 panel Switch banner | — |
| S2-c | `src/components/agents/**`, `src/components/settings/**` (24 files, 81 calls) | `src/components/skills`, `src/components/library`, `src/components/browser`, `src/components/connectors` (15 files, 76 calls), then `src/store/ui.ts` and `src/components/ui/toast-container.tsx` for the final `addToast` deletion (§10.1 "Host") | dev 1: w3-058 tool-limit field error. dev 2: w4-035 live-browser notice | starts after Team A's #2132 / #1963 settings and skills work lands |

The call counts are from `git grep "addToast("` on release `cebd684781`. Each area's re-audit fixes the final list.

**Input needed before step 2 starts:** the 2026-10-22 audit records `toast-audit/result-w1..w4.jsonl`. They exist only on the founder's Mac (`/Users/danielpiatkowski/AI-Agent-Workspace/omnipus/notification-review-20261022/toast-audit/`) and must be copied into the coordination repo (`notifications-1604/toast-audit/`). Each area first re-audits its files against them, because release has 315 production `addToast(` calls in 112 files and the audit counted 328.

### 3.3 Built in step 1: every missed routine run gets a centre entry (#2197 A7)

#2197 (#2181 item A7) tells a routine's owner about a missed run with a line in an external chat that created the routine (for example Telegram), sent through the outbound bus. A routine from the web chat, or one created on the Calendar, gets no line. Today such a run is only logged at WARN, with the reason "waits for the #1604 notification centre" (`pkg/agent/task_trigger.go::tellOwnerMissedFires`, on the #2197 branch).

#1604 gives **every** missed routine run a centre entry of the **existing kind `schedule_failed`**, with or without a source chat. This matches a failed Calendar run today, which always raises `schedule_failed` (`pkg/agent/task_notify.go::publishTaskOutcome` and `AgentLoop.NotifyCalendarDispatchFailure`). The external-chat line of #2197 stays as it is. There is no 20th kind and no contract change (Chief Architect, 23 Dec 2026, 03:00Z and on spec `653777c7b9`). See FR-L2-8, S-L2-06 to S-L2-08 and U36.

### 3.4 Out of scope

| Item | Source |
|---|---|
| A provider key Omnipus does not know, with no recognisable key shape, written to the log (`pkg/agent/loop_run_turn_response.go`, the "LLM call failed" ERROR line) | Founder, 22 Dec 2026, Q11: "Later, security hardening". The §15.1 masking that step 1 builds still covers registered keys and the M1–M6 shapes on every surface |
| Raw request and response of successful provider calls at Debug | D66, issue #1546 |
| Part 2, external delivery | §1.2, §29 |
| A 20th kind for missed runs | Chief Architect 23 Dec 03:00Z |
| A provider echo of a key that is already partly starred (a known key prefix, stars, then the last characters) keeps its unstarred last characters after masking: rule M5 replaces the whole token only while it still sees the prefix. Accepted as a known limit; a whole key never appears | Main spec §15.1 M4/M5 |

### 3.5 Wording: no 392-entry manifest (narrowing, Chief Architect 23 Dec 03:00Z)

The wording manifest of the main spec §13.5 (`notifications-wording-manifest.json`, 392 ids with dispositions and self-check receipts) is **not built**. What stays:
- the voice guard script `scripts/check-system-message-voice.sh` (§13.4, FR-052, T-16, SC-005);
- the better sentences: every new or changed message is written with the `omnipus-voice` skill and checked by the guard;
- T-47's **independent inventory**: T-47 builds the inventory of every message-emitting call site (§13.5 "Independent inventory"). Every string it finds is passed to the voice guard, and a planted bad string in a source the guard does not list makes the test fail.

What goes:
- the manifest file;
- its disposition counts;
- the "every id has a disposition / final text / self-check receipt" assertions of T-47;
- FR-054's manifest clause;
- SC-011.

FR-054 now reads: "Every new or surviving system message MUST be written with the `omnipus-voice` skill, and every message-emitting call site found by the independent inventory MUST pass the voice guard."

---

### 3.6 Additions from the Chief Architect, 24 Dec 2026

**Detail level: two more rows next to the main spec §12.2 table** (Chief Architect 24 Dec, 04:17Z). They do not change the 33 cells of §12.2; they say where two existing outputs sit.

| # | What | Normal | Verbose | Debug | Source |
|---|---|---|---|---|---|
| L2.verdict | The judge's verdict card in the chat | Not shown (the goal outcome line covers Normal) | Shown | Shown | SD-C10 |
| L9.notice | The context-window notice | Shown while its turn runs; gone after the turn ends and after a reload | Shown, stays | Shown, stays | main spec §11.2; same rule as the backup-model note (L8); no new contract field |

**Stored notifications of a removed kind** (Chief Architect 24 Dec, 07:10Z). Sentence for the main spec §8.5: "Stored entries of a kind the contract no longer has are not shown or counted, and are removed at the next write." `stop_notice` leaves the kinds in the same landing as this filter and its replacement, the Warning line in the chat where Stop was pressed (main spec §11.2, S-117).

**Masking a value split by an escaped line break** (Chief Architect 24 Dec, 07:49Z):
- Main spec §13.3, DS-EXTRACT row 15, new expected text: "`[redacted]`: rule M2 also matches a value split by an escaped line break, on the whole response before anything is selected".
- Main spec §15.1, rule M2: besides whitespace, a gap may be one of the written escapes `\n`, `\r` and `\t` (also with several backslashes, for text nested in JSON) and `\u000a`, `\u000d`, `\u0009`. The expectation stays as strict as SC-006: no piece of 4 or more characters of the split value on any surface.

**Provider incidents** (Chief Architect 24 Dec, 07:49Z): one tracker per gateway (main spec §14.3), owned by the notifier. The agent hands over one finished observation per provider attempt, successes included, with masked text only. The call never blocks the turn (a bounded queue that drops and counts when full). The incident kind (§14.1) is decided in one place. Without a notifier the turn runs normally.

## 4. Re-grounding against today's release

Release `cebd684781`, 23 Dec 2026. Each item is checked before the failing tests of its area.

| # | Fact on release | Consequence |
|---|---|---|
| G1 | `pkg/notifications/catalogue.go::landingOneCatalogue` holds 11 kinds; `stopNoticeKind` keeps `stop_notice` | step 1 replaces both; the contract enum already lists all 19 plus `stop_notice` (`contracts/components/schemas/NotificationKind.yaml`), and `stop_notice` leaves the enum |
| G2 | The five Stop outcome classes (partial, settled, latch, failed, approved) still match the producers after #2181 | the frozen §13.2 Stop sentences stand (Chief Architect 23 Dec 03:00Z) |
| G3 | The `failed` Stop sentence ends "please report it to the Omnipus.ai team" | allowed: it is the D48 exception (Chief Architect 23 Dec 03:00Z) |
| G4 | `contracts/components/schemas/LLMError.yaml` still has the boolean `provider_message`; `ProviderRetryFrame.yaml` has no `text` | WP-0 rest renames it to `message_assembled` (no alias) and adds the §7.4 fields |
| G5 | `src/store/chatPreferences.ts` stores `verboseChatEnabled`; 28 production files read it | FR-L2-6: the value is derived from the level; the readers do not change |
| G6 | `src/components/chat/ConnectionStatus.tsx` still says "Your agents keep working." | removed (D84, FR-034) |
| G7 | `src/lib/toolVisibility.ts` still hides successful ToolSearch and Skill calls | L6 at Normal per §12.2 and the Chief Architect addenda of 4 Dec |
| G8 | Masking runs only on the notification path (`pkg/gateway/notifications_producers.go::notificationMasker`); `pkg/agent` masks nothing where the provider's answer comes in | step 1 adds it, using `MaskSecretTextOrFailure` so masking failures can be diagnosed (Mac handover item 1) |
| G9 | `src/components/agents/ToolApprovalModal.tsx` exists; `INLINE_TOOL_APPROVALS_ENABLED` is read in `ChatScreen.tsx` and `AppShell.tsx` | step 2, area S2-a |
| G10 | 315 production `addToast(` calls in 112 files | step 2 re-audit per area |
| G11 | `docs/settings.md` and `docs/security.md` are changed by PR #2241 (#1096 lane C) | #2241 lands first; step 1 adds its lines on top and keeps "Signing in on several browsers" whole |

## 5. Functional requirements

The main spec §21 FRs named in §3 apply word for word (FR-054 as narrowed in §3.5). The landing-2 rulings below are normative:

| FR | Requirement | Source |
|---|---|---|
| FR-L2-1 | The wire `SystemLine` MUST carry exactly `line_id`, `line_type`, `text`, `min_level` and `created_at`. A further field is added only together with its first producer. | Chief Architect 2 Dec §1 and 17:55Z; main spec §7.5 dated line |
| FR-L2-2 | A `SystemLineFrame` line that cannot be saved MUST still be sent live. The server MUST log one ERROR naming the session, the `line_id` and the outcome class (the line type for the record line), and MUST NOT retry or store it elsewhere. | Chief Architect 2 Dec §3b; T-57 |
| FR-L2-3 | The Stop outcome line MUST use exactly one of the five §13.2 Stop sentences. It MUST reach only the chat session where Stop was pressed, and MUST create no centre entry and no pop-up. | §13.2 dated table; Chief Architect 2 Dec 18:42Z; D68 |
| FR-L2-4 | The record line MUST be written at `pkg/agent/provider_status.go::noteProviderRecovered`, with that turn's own retry count and waiting time. The incident tracker MUST NOT write chat lines. | Chief Architect 2 Dec §4; §11.3 dated line |
| FR-L2-5 | The disk observer MUST never delay `fileutil.WriteFileAtomic`. A full queue drops the event and counts the drop. | Chief Architect 2 Dec §5; T-58 |
| FR-L2-6 | `verboseChatEnabled` MUST be derived from the detail level only: no stored field, no setter. A browser holding an old stored `verboseChatEnabled: true` MUST read as Normal, and no code reads, moves or deletes the old key. The storage name `omnipus-chat-preferences` stays; the old field is never read into the state, there is no migration, and the field disappears at the next save (there is no "not overwritten" expectation). | Chief Architect ca87a27 and 7d8aca2 (4 Dec); §12.1; Chief Architect 24 Dec (K3) |
| FR-L2-7 | A resource incident MUST log WARN "resource incident started" (`kind`, `resource`) and "resource incident ended" (`kind`, `resource`, `duration`). `causes[].provider` MUST be the display name. | Chief Architect 2 Dec 21:40Z; §7.1 and §14.3 dated lines |
| FR-L2-8 | When the boot sweep newly records missed run times for a Calendar routine, the system MUST raise exactly **one** `schedule_failed` centre entry per routine per boot, **with or without a source chat**. It goes through the router to the recipients of the Calendar `schedule_failed` row of §8.1, with: target `task` without `run_id` (as the "Calendar dispatch failure" row); coalesce key `schedule:<task_id>`; the §13.6 title; the frozen §13.6 missed-run body. It is resolved by the next successful run of the same routine (§6, existing trigger). A later boot MUST NOT raise it again for run times already recorded. A routine from an external chat keeps #2197's line in that chat **and** gets the centre entry; a routine from the web chat, or one with no source chat, gets the centre entry and no chat line. The pop-up follows the person's `schedule_failed` switches. The "waits for the #1604 notification centre" WARN is removed. No new kind, no contract change. | Chief Architect 23 Dec 2026 03:00Z and on spec `653777c7b9`; #2197 `tellOwnerMissedFires`; same rule as `pkg/agent/task_notify.go::publishTaskOutcome` |

**FR-L2-8 body text, frozen in the main spec §13.6** (2026-12-23 dated line; checked with the `omnipus-voice` skill, self-check items 1–10):
`It did not run on {value} because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed.`
`{value}` is the missed local days in the routine's time zone, formatted as described in §13.6. The draft text `Missed runs on {days}: …` is replaced: `{days}` is not in the closed slot vocabulary, and the draft gave no way forward (voice rules 2 and 7).

## 6. User stories (main spec §4) and acceptance per step

| Story | Step | Acceptance (summary; full criteria in the main spec §4) |
|---|---|---|
| US-1 / US-4, rows for the 8 kinds | 1 | the 8 kinds appear in the centre and in Profile → Notifications, System-wide only (global, no workspace override), with the §6 defaults; every missed routine run shows as one `schedule_failed` entry per routine per boot |
| US-6 One consistent line for system messages | 1 | one renderer, five types, in-progress state, at most one action; saved lines replay identically and show once |
| US-7 Pick how much detail the chat shows | 1 | Normal / Verbose / Debug per device, default Normal; §12.2 cell by cell; switching keeps details already received |
| US-8 Messages that say what happened, why, and what to do | 1 | server-built sentences; the provider's own words quoted and masked; never an empty slot; never "the internet is down" |
| US-9 Connection problems are diagnosable afterwards | 1 | one WARN per failed attempt; incident start and end lines; outage report with observed and longest possible duration |
| US-10 Secrets never leak through a message | 1 | DS-SEC rows on all six surfaces, including the split-key row 15 |
| US-12 Keyboard and narrow screen | 1 and 2 | §16A for system lines and the Detail level control (step 1), page indicators and result areas (step 2) |
| US-5 Pop-ups that interrupt only when worth it | 2 | no pop-up for own actions; the 10 browser-only conditions as page or app indicators; no event opens a modal |
| US-11 Fewer, honest pop-ups for my own actions | 2 | every removed pop-up has its page result first; the seven D78 sites have their homes; Undo works out of view |

## 7. BDD scenarios

Step 1 uses the main spec §18 features "system lines", "detail levels", "wording", "connection logging" and "security", and the 8-kind scenarios of "notification centre and routing" and "preferences". Step 2 uses "pop-ups" (§10.2 rows), "removals" and "accessibility and narrow screens". New or changed scenarios:

```gherkin
Scenario: S-L2-01 A Stop that could not reach all work leaves one warning line in that chat only
  Given chat A is open in tab 1, chat B is open in tab 2, and a reply in chat A is running
  When the person presses Stop in chat A and some of the reply's work cannot be reached
  Then chat A shows exactly one warning line "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again."
  And chat B shows no new line, the centre has no new entry and no pop-up appears
  And after a reload chat A shows the same line once
  # oracle: §11.2 Stop row; §13.2 Stop-line sentences; FR-L2-3; D68

Scenario: S-L2-02 A Stop line that cannot be saved is still shown
  Given saving the chat transcript fails
  When a Stop outcome line is produced
  Then the live line is shown
  And one ERROR names the session, the line_id and the outcome class
  And after a reload the line is absent
  # oracle: FR-L2-2; §7.5 dated line; T-57

Scenario: S-L2-03 The 8 kinds can be switched, globally only
  Given step 1 is installed
  When the person opens Profile → Notifications
  Then 19 kinds are listed, the 8 new ones under System-wide with their §6 defaults
  And a workspace override for any of the 8 is refused with 400 system_wide_kind_global_only
  And a PATCH naming any of the 8 globally answers 200
  # oracle: §6; §9.1; §1.6 "all 19 at landing 2"

Scenario: S-L2-04 An old Verbose setting is not carried over
  Given the browser holds omnipus-chat-preferences with verboseChatEnabled: true from before step 1
  When a chat opens
  Then the detail level is Normal and the rows that §12.2 shows only at Verbose are hidden
  # oracle: §12.1 greenfield sentence; FR-L2-6

Scenario: S-L2-05 No pop-up remains for an own action in a finished area
  Given step-2 area S2-x has landed and its re-audit lists every addToast call of the area on the cut commit
  Then each call is removed, moved to a page result, a page indicator, a system line or a D78 home, per its recommendation
  And the area contains no addToast call except the two dev-only ones
  # oracle: §16; FR-080; SC-004

Scenario: S-L2-06 A missed run of a routine from the web chat gives one centre entry and no chat line
  Given a routine named "Nightly sync", created from a web chat, is due every minute
  And the server is stopped for 3 minutes and started again
  When the boot sweep records the missed run times
  Then the owner's centre has exactly one schedule_failed entry for that routine, under Tasks & plans
  And its title is 'Scheduled task "Nightly sync" failed'
  And its body is the §13.6 missed-run body with today's local day, for example "It did not run on Wednesday 23 December because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed."
  And the web chat that created the routine shows no new line
  And activating the entry opens the task
  And after a second restart with no new missed run there is still exactly one such entry
  And the routine's next successful run marks the entry Handled
  # oracle: FR-L2-8; §13.6 missed-run body (2026-12-23); §6 schedule_failed row; §8.1 Calendar dispatch-failure row

Scenario: S-L2-07 A missed run of a routine from an external chat gives its line there and one centre entry
  Given a routine created from an external chat (for example Telegram)
  When a run is missed while the server was down and the boot sweep records it
  Then that external chat shows #2197's missed-run line, unchanged
  And the owner's centre has exactly one schedule_failed entry for that routine with the §13.6 missed-run body
  # oracle: FR-L2-8; #2197 A7

Scenario: S-L2-08 A missed run of a routine created on the Calendar gives one centre entry
  Given a routine created on the Calendar (no source chat)
  When a run is missed while the server was down and the boot sweep records it
  Then the owner's centre has exactly one schedule_failed entry for that routine with the §13.6 missed-run body
  And no chat shows a line
  # oracle: FR-L2-8
```

## 8. Hands-on rows

Every step runs on Fly (`uat-b-1604`) with the real model OpenRouter `deepseek/deepseek-v4.1-flash`, and the cost goes in the evidence file. Tester and validator are on different models. Each report has the section "Does it make sense to a person?".

| Row | Step | Source |
|---|---|---|
| U5, U6, U7 | 1 | main spec §24. **25 Dec 2026, U5:** press **Switch model** in the open chat; its model list is really open (screenshot). The step from a chat that is not open is removed: not reachable by hand, because **Switch model** appears only inside the open chat |
| U12 | 1 | main spec §24 |
| U13 | 1 | main spec §24, run on Fly with the browser set offline for 15 s (Chief Architect 23 Dec 03:00Z) |
| U17, U18 | 1 | main spec §24 |
| U21 (chat line and Detail level parts) | 1 | main spec §24 |
| U23 | 1 | main spec §24, run once on a real laptop by the Mac squad (Chief Architect 23 Dec 03:00Z) |
| U24 | 1 | main spec §24 |
| U27, U28, U29 | 1 | regression for #1857 |
| U30 | 1 | **new**: S-L2-01 in two tabs; centre unchanged; reload shows the line once |
| U31 | 1 | **new**: the 8 kinds in Profile → Notifications; turn off Notify for "provider unreachable", repeat U5: no entry, the chat line still shows |
| U36 | 1 | **new**: S-L2-06 with a routine created from the web chat, on the Fly app (stop the machine for 3 minutes, start it, then restart once more). Screenshots of the centre and of the web chat after each start (exactly one entry with the §13.6 missed-run body, no chat line); log excerpt of the boot sweep |
| U37 | 1 | **new** (25 Dec 2026, **corrected 28 Dec 2026**): group chat on Fly with three members: a member working, a member waiting for the person, a member interrupted. Each is one line drawn like the normal chat (main spec §11.1 LK-1, LK-3, LK-4, LK-9): muted clock sign while working ("<name> is working..." in the shared line), warning sign and secondary text while waiting, its existing link action right after the text; a member waiting for the person outside this group (question and approval), for as long as it is still working on the request from this group; once it has answered here, the line goes away and the open question stays visible in its main chat: warning sign, secondary text, "<name> is waiting for you in its main chat." with **Open <name>'s main chat**, which opens that chat (no link when its main chat is not known), and "<name> is working..." with the muted clock sign when the card is in this group; participants panel labels unchanged; a member who failed or was interrupted: error sign and secondary text, the interrupted line with **Ask again**, which only fills the message box; same after a reload; question tool, permission cards and ticks unchanged |
| U38 | 1 | **new** (25 Dec 2026): own limits on Fly (main spec §11.1 LK-7): a tool-call limit shows one warning line with its countdown and dismiss button (×), its sign turns muted after the countdown, and it stays until dismissed; the hourly model-request limit shows exactly one error line (the failed reply), with no separate browser line |
| U39 | 1 | **new** (25 Dec 2026, **corrected 28 Dec 2026**): ordinary system banners on Fly (main spec §11.2): show a long help text with `/help` and clear the chat with `/clear`; each is one line with a muted sign and muted text, no grey pill, no action; the help text is complete with its line breaks. After a reload "Conversation context cleared" looks the same; the help text is shown live only and is never saved, so it is not expected back. "Started a new chat." is no longer part of the row, because `/new` was withdrawn. Goal results and the question tool unchanged |
| U14, U15, U19, U21 (centre and pop-up parts), U25, U26 | 2 | main spec §24, in the area that holds the screen |
| U32 | 2 | **new**: page indicators that can be triggered on Fly (new version available, data the page could not read, re-attach keeps failing): a persistent indicator with its action, no pop-up |
| U33 | 2 | **new**: an approval request shows only the inline card and the needs-you pop-up, never a modal |
| U34 | 2 | **new**: preview link: helper text under Copy link before and after copying; the button reads "Copied" for 2 s |
| U35 | 2 | **new**: task assignee warning on the card and in the task detail until the assignment changes |

## 9. User-facing documentation TODOs

**Step 1:**

| Page | TODO |
|---|---|
| DOC-02 | system lines; Detail level replacing every "Verbose chat" mention |
| DOC-03 | Detail level; Notifications rows for the 8 kinds |
| DOC-04 | no workspace override for the 8 |
| DOC-05 | every missed routine run appears in the centre as "Scheduled task … failed" with the missed days; a routine from an external chat also keeps its line there |
| DOC-08 to DOC-12, DOC-13, DOC-14, DOC-15 | as in main spec §25 |
| any other page | remove every "Verbose chat" mention: at least `docs/settings.md`, `docs/agents.md`, `docs/library.md` and `docs/goals.md`; the writer greps for the rest |

**Step 2**, per area:

| Page | TODO |
|---|---|
| DOC-02 | own-action results on the page |
| DOC-05 | Calendar Undo area |
| DOC-06 | assignee warning |
| DOC-16 | preview link helper text |
| pages of the area's screens | every pop-up mention replaced by the page result |

`docs-verifier` audits every page (SC-013).

## 10. Traceability (requirement → FR → scenario → test → doc → hands-on)

| Area | Step | FR | Scenarios | Tests | Docs | Hands-on |
|---|---|---|---|---|---|---|
| The 8 kinds | 1 | FR-002, 011, 012, 013, 065 | S-L2-03, main spec connection-logging scenarios | T-24 (19), T-22/T-42 rows, T-03 system-wide row, T-26, T-46 | DOC-03, 04, 08, 09 | U5, U6, U7, U24, U31 |
| Missed routine runs | 1 | FR-L2-8 | S-L2-06, S-L2-07, S-L2-08 | new row in T-24's `schedule_failed` subtests plus a no-repeat-after-restart row (test author names the file) | DOC-05 | U36 |
| Failure class, attempt WARN, incidents log | 1 | FR-060, 061, 063, 064, FR-L2-7 | S-80…S-87 | T-10, T-11, T-29, T-38 | DOC-10 | U5, U13 |
| Outage report | 1 | FR-062, 073 | S-81…S-83, S-112 | T-27, DS-OUT-CLIENT rows | DOC-10, 14 | U12, U13, U23 |
| Shapes and sentences | 1 | FR-050…056, 068 | S-50…S-57, S-70…S-78, S-107, S-131, S-132 | T-14, T-15, T-16, T-45, T-47 (inventory), T-48 | DOC-08, 14 | U7, U18 |
| System lines and Stop line | 1 | FR-030…036, FR-L2-1…4 | S-52, S-55, S-103, S-106, S-117, S-130, S-L2-01, S-L2-02 | T-18, T-19, T-28, T-34, T-57, S-117 and S-52/S-130 rows | DOC-02, 14 | U5, U6, U12, U30 |
| Detail level | 1 | FR-040…042, FR-L2-6 | main spec detail-level scenarios, S-L2-04 | T-17, T-35 | DOC-02, 03, 11, 13 | U17 |
| Masking | 1 | FR-070 | S-90…S-94 | T-12, T-13, T-51, DS-SEC 1–15 | DOC-12 | U7 |
| Disk observer | 1 | FR-065, FR-L2-5 | DS-INC disk rows | T-46, T-58 | DOC-09 | none (cannot be triggered on Fly) |
| Pop-ups, indicators, modal, homes | 2 | FR-022 (audited sites), 023, 024, 080…083 | main spec removals scenarios, S-L2-05 | T-36, T-49, T-50, SC-003 grep test, per-area audit check | DOC-02, 05, 06, 16 | U14, U15, U19, U25, U26, U32–U35 |

## 11. Founder questions

None. The Chief Architect settled every open point on 23 Dec 2026 03:00Z ("No founder question").
