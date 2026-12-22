# #1428 rest: delivery deadline for a first message (step 4) — spec

Status: DRAFT 1 by Team C, 22 Dec 2026, for the Chief Architect's check (checkpoint 1, before any code).
Base: release tip `cebd684781a35702428e7639c1fd28f765d76dca` (all file:line below were read on `24c35e3dd8a1a61bd1b8c20ed77d349f85046fec`; `src/lib/bound-send.ts` is byte-identical on both tips).
Parallel map: `decisions/2026-12-22-ca-1428-rest-map.md` in the coordination repo. One lane, one frontend developer, no backend change.
Evidence folder: `epic-1428-resume-2026-12-22/` in the coordination repo.

## 1. Problem

A first message (the message that creates a new chat) is shown as "Sending…". If the connection stays open but no answer comes back, nothing ever changes: the status stays `sending` and the user is not told. The existing status `unconfirmed` ("Delivery not confirmed", with a Retry button) is only reached when the send call itself returns false (`src/store/chat/first-send.ts:204-208`, retry path `:236-239`) or when the connection drops (`markFirstSendDisconnected`, `:244-247`).

## 2. Behaviour

| # | When | Then |
|---|---|---|
| B1 | A first message is sent (`startOrdinaryFirstSend`, `first-send.ts:~150`) or retried (`retryFirstSend`, `:216`) and the send call returned true | One timer starts for that message (its `client_message_id`), length `FIRST_SEND_DELIVERY_DEADLINE_MS`. |
| B2 | The timer ends and the message still has no receipt (no `received` status, no `session_started` for its id) and its status is still `sending` or `retrying` | The status becomes `unconfirmed` through the existing `setFirstSendStatus` (`first-send.ts:100`). The existing label "Delivery not confirmed" and the Retry button show (`ConnectionStatus.tsx:27`, `UnsentNotice.tsx:137`). No new state, label or setting. |
| B3 | A receipt arrives before the timer ends | The timer is cleared. Nothing else changes. |
| B4 | A receipt arrives after the timer ended (status is `unconfirmed`) | The notice clears and the message shows as received, as it does today for a late receipt. The existing path handles it; the test must prove it. |
| B5 | The user presses Retry | The same `client_message_id` is sent again (existing behaviour, `first-send.ts:231-239`); a new timer starts (B1). The old timer is already gone. |
| B6 | The user abandons the pending first message, the chat is saved, the connection drops, or the page leaves the chat | The timer for that message is cleared (no timer outlives its message). `markFirstSendDisconnected` already sets `unconfirmed`; the timer must not fire a second time. |
| B7 | A different first message replaces the pending one (`first-send.ts:~190`) | The old message's timer is cleared. |
| B8 | An attachment is still uploading | The upload does not count against the deadline: the timer starts only when the send call returns true. |

One constant, `FIRST_SEND_DELIVERY_DEADLINE_MS`, in `src/store/chat/first-send.ts`, with a comment giving the reason. Proposed value: 30 000 ms. 🔶 Reason (inferred, medium confidence): a healthy gateway answers a first send with `session_started` and `received` within a second; 30 s allows a slow mobile link and a gateway that is still waking, and "Delivery not confirmed" is a calm, non-final wording that does not claim failure. **Question for the CA: is 30 s acceptable, or do you want another value?** No other value is assumed.

## 3. Non-behaviours (must not)

- No automatic retry. The user presses Retry. (An automatic resend would double the exposure described in section 4.)
- No new state, label, setting or server change. No change to what the server stores.
- No "never twice" promise in any text the user sees or in any release note.
- No deadline for follow-up messages in an existing chat (they are not in the `unconfirmed` state machine; `UserDeliveryState` has no such state, `src/lib/userDeliveryState.ts:19`). 🔶 Scope reading from the CA map ("reuse existing unconfirmed state"), medium confidence. **Question for the CA: confirm follow-ups are out of step 4.**
- No change to `/clear` (ruling S3-02: a held clear has no deadline, `src/store/chat/types.ts:222-231`).
- No timer on a message that was never sent (send returned false: it is already `unconfirmed`).
- Do not touch `src/lib/bound-send.ts` beyond what #1096 adds (6 lines at the top); #1428 lands after #1096.

## 4. Known limit: duplicate protection is held in memory

When the user presses Retry, the gateway recognises the same `client_message_id` and answers with the saved chat instead of starting another (`pkg/gateway/ws_client_message_dedupe.go:182` `answerRetriedFirstMessage`, called from `pkg/gateway/websocket_chat.go:319`; follow-ups `answerRetriedMessage` `:362`, called at `:335`). That memory is **not saved to disk** (`ws_client_message_dedupe.go:9-19`, "A restart loses this cache ... there is deliberately no on-disk first-send ledger"). It is also bounded per user and in total, oldest first.

So a Retry can create a **second chat** when (a) the gateway restarted between the first send and the Retry, or (b) very many other first messages were accepted in between, so the first one was dropped from the memory. A failed publish is forgotten on purpose, so a retry of that one is a normal new send (tests `pkg/gateway/websocket_first_message_retry_test.go:149, :280, :356`).

Consequence for step 4: the deadline makes users press Retry sooner and more often, so the second chat becomes more likely after a restart. This is accepted by the CA map; it is stated here and in the landing text. No wording promises "never twice". A server-side ledger on disk is out of scope (no backend change in this lane).

## 5. Reproduction results on the base (folded in from the reproduction lane)

- #1836 (a follow-up typed under an unconfirmed first send is sent to the wrong chat): **gone** on the base. The protection is the alias guard `src/store/chat/first-send-frames.ts:218` (removing only it turns the test red; removing only the confirmed-row guard `:231-238` does not). Regression test: mixed `repro4` file. Issue closes only when the test lands with #1428.
- #1839 (text and attachment lost when a refused send is restored): **gone** on the base, proven by the barrier test (`…barrier.repro3.test.ts`: upload in progress, gate closes, newer typing kept, text and uploaded file come back; three identity mutants red at their own assertion). Issue closes with #1428.
- #1832 (a queued message for a deleted chat holds one of five offline slots and shows nowhere): **still happens**, goes to the founder's page (PM), not part of this spec's behaviour until he answers.

## 6. Tests (written by a different model than the developer; failing first)

| Test | Proves | Level |
|---|---|---|
| T1 | B1+B2: send returns true, no receipt, fake clock advanced by the constant: status `unconfirmed`, the same label and Retry as today | store, fake timers |
| T2 | B3: receipt before the deadline: no `unconfirmed` ever | store |
| T3 | B4: receipt after the deadline: notice clears, message received | store |
| T4 | B5: Retry keeps the same `client_message_id`, starts a new timer; second deadline gives `unconfirmed` again | store |
| T5 | B6/B7: abandon, chat saved, disconnect, replacement: timer cleared, no late `unconfirmed`, no double fire (timer count asserted) | store |
| T6 | B8: upload pending longer than the constant: no `unconfirmed` while uploading | store |
| T7 | Count of sent messages: exactly **one** message frame per send and per Retry (the earlier test took the first sent message with `:118` and did not count; any step 4 test that touches sending counts the frames) | store |
| T8 | The constant is the only place with the number; the comment names the reason | static/unit |
| T9 | No-promise: no user-visible text contains "never twice" or similar | unit |

Existing tests that must stay green unchanged: the `repro4`/`repro3` landing files, `idle-cancel-frame.test.tsx`, `first-send-foreign-ack.test.ts`, and the first-send tests in `src/store/chat/`.

Hands-on (real models via OpenRouter, cost reported): send a first message with the gateway stopped (Delivery not confirmed, Retry works, one chat after start); the #1839 browser try (text + file chip back, newer typing kept) rides on this run.

## 7. Files (one frontend developer, no backend)

`src/store/chat/first-send.ts` (timer, constant), `src/store/chat/types.ts` only if the pending record needs a timer handle (prefer a module-level map keyed by `client_message_id`), new tests next to the existing ones. No screen change: the existing notice shows the state.

## 8. Open points for the CA

1. Value of the constant (30 s proposed).
2. Follow-ups in an existing chat stay out of step 4.
3. Landing text names the known limit of section 4.
