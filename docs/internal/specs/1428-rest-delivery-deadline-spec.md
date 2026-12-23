# #1428 rest: delivery deadline for a first message (step 4) — spec

Status: Implemented
Revision note: draft 3 by Team C, 22 Dec 2026. Draft 1 was checked by the Chief Architect ("fits, with changes", 22 Dec 16:55Z); draft 2 carried those changes and was approved at 17:07Z; draft 3 (18:51Z) changes only section 0, B8 and T7 (a first message with an uploaded file is not covered) and was confirmed by the Chief Architect at 18:52Z as the valid version.
Base: release tip `cebd684781a35702428e7639c1fd28f765d76dca` (file:line read on `24c35e3dd8a1a61bd1b8c20ed77d349f85046fec`; `src/lib/bound-send.ts` is byte-identical on both tips).
Parallel map: `decisions/2026-12-22-ca-1428-rest-map.md` in the coordination repo. One lane, one frontend developer, no backend change.
Evidence folder: `epic-1428-resume-2026-12-22/` in the coordination repo.

## 0. Scope, said plainly

Step 4 of #1428 is **only half solved by this landing**: it covers the **first message of a new chat without an uploaded file** (the one state machine that has an `unconfirmed` state). **Follow-up messages in an existing chat get no deadline here**: they have no such state today (`UserDeliveryState` has none, `src/lib/userDeliveryState.ts:19`), and adding one is a new state, outside this lane (CA ruling 22 Dec 16:55Z, correcting the map's "one timer per sent message"). This sentence goes into the epic and the landing text. A first message **with an uploaded file** behaves like a follow-up and gets no deadline either (B8). The remaining half goes to the founder as a proposal (PM) before #1428 closes.

## 1. Problem

A first message is shown as "Sending…". If the connection stays open but no answer comes back, nothing changes: the status stays `sending` and the user is not told. `unconfirmed` ("Delivery not confirmed" + Retry) is reached only when the send call returns false (`src/store/chat/first-send.ts:204-208`, retry path `:236-239`) or when the connection drops (`markFirstSendDisconnected`, `:244-247`).

## 2. Behaviour

Every attempt already carries a number, `attemptGeneration` (`src/store/chat/types.ts:205`). The timer uses it; no map of timers, nothing to clear.

| # | When | Then |
|---|---|---|
| B1 | A first message is sent (`startOrdinaryFirstSend`, `first-send.ts:~150`) or retried (`retryFirstSend`, `:216`) and the send call returned true | A timer of `FIRST_SEND_DELIVERY_DEADLINE_MS` starts. It remembers only the `client_message_id` and the `attemptGeneration` of this attempt, **never the pending record itself**. |
| B2 | The timer ends | Read the **current** pending record from the store. Only if its `client_message_id` and `attemptGeneration` equal the remembered ones **and** its status is `sending` or `retrying`: set `unconfirmed` through `setFirstSendStatus` (`first-send.ts:100`), passing the current record. Otherwise do nothing. The connection is still up, so no extra "reconnect…" message is shown; the existing label "Delivery not confirmed" and Retry (`ConnectionStatus.tsx:27`, `UnsentNotice.tsx:137`) are all that appear. No new state, label or setting. |
| B3 | A receipt arrives before the timer ends | Status leaves `sending`/`retrying`; at B2 nothing happens. |
| B4 | A receipt arrives after the timer ended (status `unconfirmed`) | The notice clears and the message shows as received (existing path). The answer that follows appears **exactly once**; the empty answer bubble is already gone at that point (`setFirstSendStatus` removes the placeholder). |
| B5 | The user presses Retry | Same `client_message_id`, **new `attemptGeneration`** (`first-send.ts:231`); a new timer starts (B1). The old timer ends later, finds a different generation and does nothing. An ID alone would not be enough, because Retry keeps the ID. |
| B6 | Abandon, chat saved, disconnect, page leaves the chat | Nothing to clear: at B2 the pending record is gone, or its status/generation differs, so nothing happens. `markFirstSendDisconnected` already sets `unconfirmed`. |
| B7 | A different first message replaces the pending one | Same: the generation/ID differ at B2. |
| B8 | The first message has an uploaded file | Not covered: with an upload the chat is created first, then the file is uploaded, then the message goes into that existing chat (`runPipeline`: `createForKey`, upload, send), so it never uses `startOrdinaryFirstSend` and has no `unconfirmed` state. It behaves like a follow-up and gets no deadline (CA ruling 22 Dec 18:51Z). |

One constant, `FIRST_SEND_DELIVERY_DEADLINE_MS = 30_000`, in `src/store/chat/first-send.ts`, with a comment giving the reason. CA ruling: 30 s is right, because the receipt waits only for the save, not for the AI answer, and the existing heartbeat closes a dead connection after 60 s at the earliest, so 30 s warns sooner. `src/store/chat/types.ts` stays unchanged.

## 3. Non-behaviours (must not)

- No automatic retry. The user presses Retry.
- No new state, label, setting or server change. No change to what the server stores.
- No "never twice" promise in any user text or release note.
- No deadline for follow-ups in an existing chat (section 0). No change to `/clear` (ruling S3-02, `src/store/chat/types.ts:222-231`).
- No timer on a message that was never sent (send returned false: it is already `unconfirmed`).
- The timer must not keep a copy of the pending record: `setFirstSendStatus` writes back the whole record it receives, so an old copy would undo a model choice the person made in the meantime.
- Do not touch `src/lib/bound-send.ts` beyond what #1096 adds (6 lines at the top); #1428 lands after #1096.

## 4. Known limit: duplicate protection is held in memory

When the user presses Retry, the gateway recognises the same `client_message_id` and answers with the saved chat instead of starting another (`pkg/gateway/ws_client_message_dedupe.go:182` `answerRetriedFirstMessage`, called from `pkg/gateway/websocket_chat.go:319`; follow-ups `answerRetriedMessage` `:362`, called at `:335`). That memory is **not saved to disk** (`ws_client_message_dedupe.go:9-19`: "A restart loses this cache ... there is deliberately no on-disk first-send ledger"). It is also bounded per user and in total, oldest first.

So a Retry can create a **second chat** when (a) the gateway restarted between the first send and the Retry, or (b) very many other first messages were accepted in between, so the first was dropped from the memory. A failed publish is forgotten on purpose, so its retry is a normal new send (tests `pkg/gateway/websocket_first_message_retry_test.go:149, :280, :356`).

The deadline makes users press Retry sooner and more often, so the second chat becomes more likely after a restart. This is accepted (CA 22 Dec) and goes into the landing text. A server-side ledger on disk is out of scope. No text promises "never twice".

## 5. Reproduction results on the base

- #1836 (follow-up typed under an unconfirmed first send goes to the wrong chat): **gone** on the base. The protection is the alias guard `src/store/chat/slices/first-send-frames.ts:218` (removing only it turns the test red; removing only the confirmed-row guard `:231-238` does not). Regression test: the mixed `repro4` file. The issue closes only when the test lands with #1428.
- #1839 (text and attachment lost when a refused send is restored): **gone** on the base, proven by the barrier test `followups-1839-barrier.repro3.test.ts` (upload in progress, gate closes, newer typing kept, text and file come back; three identity mutants red at their own assertion). The issue closes with #1428.
- #1832 (queued message for a deleted chat holds one of five offline slots, shown nowhere): **still happens**; founder page (PM). Not behaviour of this spec.

## 6. Tests (written by a different model than the developer; failing first)

Store tests with fake timers. "Visible result" means the chat state a person sees (status, label, messages), not internals.

| Test | Proves |
|---|---|
| T1 | B1+B2: send returns true, no receipt, clock advanced by the constant: `unconfirmed`, with the same label and Retry as today; no extra connection message |
| T2 | B3: receipt before the deadline: never `unconfirmed` |
| T3 | B4: receipt after the deadline clears the notice; then the answer arrives and appears **exactly once** (no leftover empty bubble) |
| T4 | B5: Retry keeps the same `client_message_id` and gets a new generation; second deadline gives `unconfirmed` again |
| T5 | B5 race: send, disconnect, Retry; the **first** timer ending must not move the second attempt to `unconfirmed` early (the second stays `sending`/`retrying` until its own deadline) |
| T6 | B6/B7 visible result: after abandon, save, disconnect or replacement, no late `unconfirmed` appears on the visible chat |
| T7 | B8: with an uploaded file there is no `unconfirmed` during or after the upload (no deadline on this path; an early-timer variant makes no visible difference here and is not tested) |
| T8 | Frames: exactly **one** message frame per send and per Retry (count the frames; the earlier test took the first sent message with `:118` and never counted) |
| T9 | Model choice: the person picks another model while the message is `sending`; when the deadline ends the choice is still there (the timer did not write back an old record) |

Existing tests that must stay green unchanged: the landing files `followups-1836-1839-1832.repro4.test.ts` and `followups-1839-barrier.repro3.test.ts`, `idle-cancel-frame.test.tsx`, `first-send-foreign-ack.test.ts`, the first-send tests in `src/store/chat/`.

Hands-on (real models via OpenRouter, cost reported), **which proves the deadline**: stopping the gateway drops the connection and already works today, so it does not count. Instead freeze the gateway process (`kill -STOP`), send a first message, see "Delivery not confirmed" after 30 s, press Retry, then `kill -CONT` before 60 s are up. Expected: exactly one chat, one message, one answer. The #1839 browser try (text and file chip back, newer typing kept) rides on a second run.

## 7. Files (one frontend developer, no backend)

`src/store/chat/first-send.ts` (constant, timer), new tests next to the existing ones. `types.ts` unchanged. No screen change: the existing notice shows the state. User documentation: the page for chat delivery states gets one sentence on the 30 s rule (the implementing lead names the page; `docs-verifier` checks it).

## 8. Decisions already taken (CA, 22 Dec 16:55Z)

1. 30 s is the value. 2. Follow-ups stay out of this landing; the epic, spec and landing text say so; the rest goes to the founder as a proposal. 3. The known limit of section 4 goes into the landing text.
