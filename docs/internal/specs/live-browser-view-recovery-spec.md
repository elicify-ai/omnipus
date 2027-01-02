Status: In review

ADR: ADR-081 (live browser input), with the amendment of 27 December 2026 (Part D, to be put word for word directly below the ADR title, above the amendment of 13 September, in the same commit)

# #2334 Live browser view that always reacts: merged spec

Decisions applied: architect check 72230dc59, early review ac1139f8b, architect 09:01Z; ADR amendment 81403d743.

Merged 27 December 2026 from three parts. Each part keeps its own text; nothing was reworded in the merge.
- Part A, the connection: connection section v4 (sha256 a67e5e49011b…). Files: `src/lib/browserWebRTC.ts` and its test.
- Part B, the panel and input: panel section (sha256 9d1c879fb238…). Files: `src/components/browser/BrowserLiveView.tsx`, `src/lib/browserInputWebRTC.ts` and helpers, their tests, `docs/browser.md`.
- Part C, the server: Team C, after #2306 (contract, generated files and server code). Rows S11 to S17 and the changes marked 18:10Z or later were added on 27 December 2026, after the merge.
- Part D, the ADR-081 amendment written by the architect.

Decided and not up for review: the four messages (product owner 07:26Z), inputs drop after 3 s, clicks allowed while the picture is interrupted (product owner 07:22Z). The seven points of the early review and their status are in Part B, section 4a.

# Part A. The connection

## Live browser view: the connection (#2334)

Status: approved in the architecture check, 27 December 2026. Read at `ceb4f819d5`.

Scope: repair 2, and the connection side of repairs 3 and 6. Files written: `src/lib/browserWebRTC.ts` and `src/lib/browserWebRTC.test.ts`, nothing else.
Marks: **[V]** = read in the code or looked up. **[I]** = inferred, not run. Sources are at the end.

### 1. Send the offer as soon as a usable address is there

Today the offer waits until the browser has found *all* its addresses, or 12 s (`waitForIceGatheringComplete`, `DEFAULT_ICE_GATHERING_TIMEOUT_MS`) [V]. On macOS in a home network the search did not end within 40 s, although a first address was there after 0.34 to 0.54 s (measured 26 December).

**Which addresses count**, read from the `a=candidate` lines of `pc.localDescription.sdp`:

| Kind | Usable? | Why |
|---|---|---|
| Local (`host`), private or public, IPv4 or IPv6 | yes | |
| Local, hidden behind a `.local` name (mDNS) | yes | Browsers often hide local addresses this way. The server looks the name up in its own network. If that fails, it still recognises the browser when the browser's first packet arrives (`Agent.resolveAndAddMulticastCandidate`, `Agent.handleInboundRequest` in pion/ice v4.2.7) [V] |
| Public, found through STUN (`srflx`) | yes | |
| Relay (`relay`) | yes | |
| Loopback, `0.0.0.0`, `::` | no | Useless to another machine. RFC 8445 forbids loopback in the list |
| Link-local (`169.254.*`, `fe80::/10`) | only when the search is over | Rarely helps, but two devices joined by a cable may have nothing else |
| TCP with `tcptype active` | only when the search is over | The server never dials it (`usableRemoteCandidateCount`) [V], but the browser can dial the server's TCP port |

"Only when the search is over" also covers the 12 s limit: such an address never starts the 500 ms, but it is enough for an offer at the end.

One usable kind is enough. A machine with only a hidden local name sends its offer; so does one with only a relay address.

**When the offer goes out.** The first of these:

1. The search is over: at once.
2. A usable address is there, and 500 ms have passed since the first one. The 500 ms are fixed, with no setting. They let the STUN address join the offer.
3. 12 s have passed since the search began. This outer limit stays.

**If the server has sent a relay** (a `turn:` or `turns:` entry in `pc.getConfiguration().iceServers`), rule 2 also needs a relay address. People behind a strict firewall have nothing else. If the relay can't be reached, they wait up to 12 s, as today.

**Never without an address.** If the search ends, or 12 s pass, with nothing usable, no offer is sent. The connection reports `dropped` with the existing reason `ice-gathering-empty` and tries again (section 2). This is new in two places. Today an empty offer still goes out when the search *ends* empty, and the input connection sends an empty one after 12 s too [V].

**One change for both connections.** `waitForIceGatheringComplete(pc, timeoutMs)` keeps its name, its use and its `cancel()`. New: its promise *rejects* when nothing usable was found. `BrowserInputWebRTCSession.offer` already catches that and fails with "Could not negotiate the input connection. Retry input." [V], so the connection side needs no edit in that file. That text goes with Part B; the rejection itself stays. `cancel()` still resolves.

**Addresses found after the offer never reach the server.** The contract is one complete offer (`BrowserWebRTCOfferFrame.yaml`; ADR-047 "Live-browser WebRTC", D4), and the server has no `AddICECandidate` call [V]. The browser still uses late addresses for its own attempts, and the server recognises them if those packets get through [I].

| Situation | Effect of a late STUN address |
|---|---|
| Same machine or same home network | None. The local address is enough |
| Server with a declared public address | None. The browser calls the server (`SetLite` in `NewSession`) [V] |
| Page opened through a tunnel or proxy | The tunnel carries the page, not the video. The other rows decide |
| Server with a relay | None. The offer waits for the relay |
| Server behind a home router, no public address, no relay; viewer elsewhere | **Can fail.** The router may drop the browser's packets until the server has called the browser's public address, which it then doesn't know [I] |

For the last row there is a safety net without a new message: **if an attempt got an answer but never connected, the next attempt waits for all addresses, up to 12 s.** The shared function gets an optional third argument, `{ waitForAll: true }`. A successful connection or a new `start()` clears it.

**Expected result.** On macOS, with the agent's browser already running, 4.0 to 4.7 s of the first picture were not address waiting. At most 0.54 + 0.5 s come on top: under 5.8 s, target 6 s [I]. On Linux the search ends after about 0.12 s, so nothing gets slower.

### 2. What the connection tells the panel

```ts
// not-wire-format: local callback between two files of the web app
export type BrowserConnectionEvent =
  | { kind: 'unsteady' }
  | {
      kind: 'dropped'
      cause: 'server_closed' | 'no_answer' | 'network_lost' | 'other' // short code for the log
      reason: string   // the exact reason, the same strings as before
      detail?: string  // the server's own sentence, if it sent one
      retrying: boolean // false = it has given up
    }
  | { kind: 'trying-again'; attempt: number; maxAttempts: number; inMs: number }
  | { kind: 'back'; attempts: number; downMs: number }

onConnectionEvent(cb: (event: BrowserConnectionEvent) => void): void // one listener, like onStream
```

| Event | Exact moment |
|---|---|
| `unsteady` | At once, when a connection that stood reports ICE `disconnected`. Once per interruption |
| `dropped` | An attempt or a live connection has ended, its peer is closed, and the next try is already planned |
| `trying-again`, `inMs` above 0 | Directly after `dropped`: the next try is planned |
| `trying-again`, `inMs: 0` | That try starts now, just before its peer is created. Same `attempt` number |
| `back` | The peer reaches ICE `connected` or `completed`: a new one after a retry, or the same one after it healed (`attempts: 0`). The first new *picture* comes a little later. `downMs` counts from the first sign, `unsteady` or `dropped` |

| `cause` | Reasons |
|---|---|
| `server_closed` | `closed-by-server` (new), `stream-stopped`, later `offer_superseded` |
| `no_answer` | `answer-timeout` |
| `network_lost` | `ice-failed`, `ice-disconnected-timeout`, `connection-failed`, `ice-gathering-empty`, `offer-send-failed` |
| `other` | Everything else, also reasons we don't know yet |

The numbers and reasons in these reports go into the log only. The screen shows no attempt number, no countdown and no reason.

**Guaranteed**

- `unsteady` always ends with `back` (healed within the 15 s) or with `dropped`. If a connection fails without a `disconnected` before it, `dropped` comes directly. While a series of retries is running, there is no `unsteady`.
- After a `dropped` the order is always `dropped`, `trying-again` (planned), `trying-again` (started), then `back` or the next `dropped`. After `retrying: false` nothing follows.
- Never `back` without an `unsteady` or a `dropped` before it. A first connection that simply works sends nothing.
- After `stop()` nothing more is sent, also when `stop()` is called inside the callback. `start()` begins a new series.
- The existing 15 s before a new attempt stay, because ICE `disconnected` often heals by itself. The standard calls that state temporary.

**When it tries again.** After 1, 2, 4, 8 … 256 s: 9 tries, about 8.5 minutes of waiting. Today it is 15, 30 … 240 s: 5 tries, about 7.75 minutes (`DEFAULT_RETRY_DELAY_MS`, `DEFAULT_MAX_RETRIES`) [V]. Only the two numbers change. The doubling and the reset after a success stay. After the last try, only `start()` helps.

**Automatic tries name no picture source.** Today a retry repeats the capture number from `start()`. If the capture has changed since then, the server refuses every retry (`WaitConfirmedFrame`, `ErrStaleCaptureFrame`) [V]. Without the number, the server uses the current capture and names it in its answer. The contract already allows this.

**Hidden tab.** A live connection is kept. If a try comes due while `document.visibilityState` is `hidden`, it waits and is not used up. When the tab is visible again, it starts at once.

**Sleep and wake.** No special code. After waking, the browser notices the dead connection, the 15 s pass, then the 1 s [I]. If the WebSocket closed too, the panel rebuilds everything, as today (`onDisconnected`) [V].

**Back/forward cache of the person's own browser.** No code. Several browsers don't keep pages with an open WebRTC connection. If one does, the WebSocket is gone and the panel rebuilds [I]. This is not the "Back" inside the agent's browser (repair 4).

**No `restartIce()`.** It needs a server that keeps the same peer. Ours makes a new peer for every offer (`installViewerCandidate`) [V].

**What it can notice**

| When | Case | Result |
|---|---|---|
| Already today | ICE `failed` or `closed`, video track ended, no answer in time, an error state from the server | `dropped` |
| New, no server change | The server closes a *connected* peer. It also closes the video connection's own `input` channel (`stopViewerConn`) [V], and the browser reports that at once [I] | `dropped`, reason `closed-by-server`, at once |
| Only with the later server message | The server drops an offer *before* answering. Three branches in `handleWebRTCOffer` say nothing [V] | Until then: 30 s without an answer, then 1 s. About 32 s instead of 46 s |

Decided shape for that later message, a contract change that comes with the server work: the existing `browser_webrtc_state` with `available: true`, a new `reason` value `offer_superseded`, and a new field `offer_id`. `applyState` already reacts to any reason at once [V]. It will ignore a message whose `offer_id` is not the current one.

### 3. What does not change

- One complete offer and one answer. No new dependency, relay, media server or kind of connection.
- The 12 s limit, the 15 s for a short interruption, 30 s for a first answer and 5 s for later ones.
- `start`, `stop`, `applyAnswer`, `onStream`, `setICEServers`, `sendInput`. This part changes no text a person reads.
- The input connection's own rules for failing and starting again. Everything on the server.

**What goes:** `onFallback`. It stays beside `onConnectionEvent` only while both lanes are building. Once the panel uses the new callback, `onFallback` is removed. In the landing there is one callback.

**Agreement with the input and panel lane**

1. The connection retries by itself and reports. The panel decides on a *new* connection (`stop()`, then `start()`) and on every word shown. It listens to `onConnectionEvent`. `onStream` is no sign of success: it comes before the connection stands.
2. If the panel discards an answer (`onWebRTCAnswer`), it must start anew. Otherwise the connection waits out its 30 s.
3. The input connection gets section 1 without an edit. It should pass `waitForAll` after an attempt that was answered but never became ready.

**What the panel does with the reports**

| Moment | On screen |
|---|---|
| Opening, also when the first attempts fail | "Connecting to the live browser…" |
| Less than 2 s since the first `unsteady` or `dropped` | Nothing |
| 2 s since then, if there was a picture and the picture is missing | The last picture stays, dimmed. No text |
| 15 s since then, and picture or input is not back | "The live view isn't connected." with Retry |
| `back`, then a new picture | Dimming and message go. No text |

- There is one clock. It starts with the *first* `unsteady` or `dropped`. A later `dropped` or `trying-again` does not start it again. While opening, and after Retry, the clock starts with that start (Part B, section 2).
- The video connection goes on trying by itself after the 15 s, until its 9 tries are used up, as in section 2. This is not true for a new page's picture that fails: see "What goes on while P3 shows" in Part B, section 2.
- Retry starts picture and input together. For this connection that means `stop()`, then `start()`.

With the server work, the texts that say all addresses are collected first are corrected too (`BrowserWebRTCOfferFrame.yaml`, `asyncapi.yaml`, ADR-047 D4). The format of the offer does not change.

User documentation: the table of messages in `docs/browser.md` changes with the wording, in the input and panel lane.

### 4. Tests

Vitest, a made-up connection, a controlled clock, no network. All in `browserWebRTC.test.ts`. "Red" = must fail on today's code.

| # | Situation | Demands | Red today? |
|---|---|---|---|
| T1 | First address after 500 ms, search never ends | No offer at 999 ms, exactly one at 1,000 ms, none later | yes |
| T2 | Usable address after 500 ms, the rest after 12 s | One offer at 1,000 ms; the late addresses cause no second one | yes |
| T3 | Search ends before the 500 ms are over | Offer at once, exactly one | no (guard) |
| T4 | Only a late address, at 11.8 s | Offer at 12.0 s, containing it | no (guard) |
| T5 | No address, search never ends | No offer; `ice-gathering-empty` at 12 s, not before | no (guard) |
| T6 | No address, search ends after 1 s | No offer; `ice-gathering-empty` at 1 s | yes |
| T7 | Only loopback, `0.0.0.0` or `::` (one row each) | No offer; `ice-gathering-empty` at 12 s | yes |
| T8 | Only a `.local` name; only STUN; only relay (one row each) | Offer 500 ms after it | yes |
| T9 | Only TCP `active` | No offer after 500 ms; offer when the search ends | no (guard) |
| T10 | Relay sent, its address comes at 3 s | No offer before 3 s; one at 3 s, containing it | yes |
| T11 | Relay sent, its address never comes | Offer at 12 s with what is there | no (guard) |
| T12 | Real input session, no usable address | No offer; state `failed` | yes |
| T13 | Answered but never connected | The next try waits for all addresses; after a success it is 500 ms again | yes |
| T14 | Dropped, trying again, back | Exactly `dropped`, `trying-again` (1, 1,000 ms), `trying-again` (1, 0), `back` (1 attempt, right `downMs`) | yes |
| T15 | First connection simply works | No event | yes (no such callback) |
| T16 | Every try fails | Tries after 1, 2, 4 … 256 s; then `retrying: false` and silence | yes |
| T17 | `stop()` while trying again; `stop()` inside the `dropped` callback | No further event, peer or timer | yes |
| T18 | Tab hidden when a try is due | No peer while hidden; one at once when visible, still attempt 1 | yes |
| T19 | `disconnected` for 14.9 s, then healed | Exactly `unsteady`, then `back` (0 attempts, right `downMs`); no new offer | yes |
| T20 | `input` channel closes while connected; while still offering | `dropped` with `closed-by-server`; nothing | yes |
| T21 | Retry after a start with a capture number | The second offer has no `capture_id` and no `capture_generation` | yes |
| T22 | State message with an old `offer_id`; with the current one | Ignored; `dropped` at once | yes |
| T23 | Each reason in the cause table, and an unknown one | The right `cause`; the unknown one gives `other` | yes |
| T24 | Only link-local, IPv4 and IPv6 (one row each) | No offer after 500 ms; offer when the search ends, or at 12 s | no (guard) |
| T25 | Two interruptions one after the other, both healed | Two pairs of `unsteady`, `back` | yes |
| T26 | `disconnected` reported twice in a row | One `unsteady` | yes |
| T27 | `disconnected` for 15 s | `unsteady` at once, `dropped` at 15 s | yes |

**Existing tests that demand today's behaviour.** The architecture check approved exactly these changes. Lines at `ceb4f819d5`.

| File and line | Today | Change |
|---|---|---|
| `browserInputWebRTC.test.ts:50` | Sends an offer *without any address* after the limit | The made-up offer gets an address; T12 covers the empty case |
| `browserInputWebRTC.test.ts:8, 36, 135, 159`, checks at `68, 94, 192, 253, 343, 386` | Made-up offers without an address | Add one address line; what is checked stays |
| `browserWebRTC.test.ts:184` (shared fake), checks at `256, 1056, 1179, 1456` | Same | Same |
| `browserWebRTC.test.ts:1112` | Relies on the shared fake having no address | Uses a fake without one; still demands the refusal |
| `BrowserLiveView.recovery.test.tsx:30`, `BrowserLiveView.dedicatedInput.test.tsx:32` | Made-up offers without an address | Add one address line |
| `BrowserLiveView.recovery.test.tsx:67, 70, 77` | 5 retries from 15 s, 6 offers | 9 retries from 1 s, 10 offers |
| `BrowserLiveView.dedicatedInput.test.tsx:10`, `BrowserLiveView.webrtcInputRouting.test.tsx:148` | Fakes without `onConnectionEvent` | Add it when the panel uses it |
| All tests that listen to `onFallback` | Demand its reasons and how often it is called | They listen to `dropped` instead; their demands stay |

`browserWebRTC.test.ts:233, 1076, 1163` keep their demands: there the search ends, or the limit is reached, within the 500 ms.

### 5. Decisions and open points

Decided in the architecture check:

| # | Point | Decision |
|---|---|---|
| O1 | Wait after the first usable address | 500 ms, fixed, no setting. One full second could miss the 6 s target on macOS |
| O2 | After an answered attempt that never connected | The next attempt waits for all addresses. Otherwise a home server that is reachable today could stay unreachable |
| O4 | Number of callbacks | One in the landing (section 3) |
| O5 | Message for a discarded offer | As in section 2, with the server work |

Still open:

| # | Point | Next step |
|---|---|---|
| O3 | Sending later addresses too (a new message) | Not in this landing. It would mainly save the time of one failed attempt. Only the test below can show a need |
| O7 | The server also waits for *its own* address search, up to 10 s (`gatherTimeout`) [V] | Measured on macOS by the early reviewer by Tuesday 29 December, 12:00Z, before the server part starts; then decide. It may be part of the remaining 4 to 5 s [I] |

**The test that would show a need for O3.** The server is behind a router that lets only replies in, with no public address and no relay. The viewer is in another network, and the STUN answer comes 2 s after the first address. There is a need if the *second* attempt fails as well, while today's version connects. Anyone with root on one Linux machine can run it: two network namespaces with address translation, and a delay on STUN. Then once for real, from a phone hotspot to a machine at home.

### Sources

- [W3C WebRTC](https://www.w3.org/TR/webrtc/), Recommendation, 13 March 2025: a found address is added to the local description before the event; `disconnected` is temporary; a channel closes with its transport; `restartIce`.
- [RFC 8445](https://www.rfc-editor.org/rfc/rfc8445), July 2018: section 5.1.1.1 (loopback, link-local), section 7.3.1.3 (addresses learned from incoming checks).
- [mDNS candidates, draft 03](https://datatracker.ietf.org/doc/draft-ietf-mmusic-mdns-ice-candidates/), December 2021, expired: hidden names come first, STUN addresses follow.
- MDN, [`iceGatheringState`](https://developer.mozilla.org/en-US/docs/Web/API/RTCPeerConnection/iceGatheringState) and [`iceConnectionState`](https://developer.mozilla.org/en-US/docs/Web/API/RTCPeerConnection/iceConnectionState), 25 March 2024.
- web.dev, [Back/forward cache](https://web.dev/articles/bfcache), 16 October 2026.
- Chrome, [timers in hidden tabs](https://developer.chrome.com/blog/timer-throttling-in-chrome-88), 18 January 2021: checked once a second, or once a minute after 5 minutes unless WebRTC is in use.

# Part B. The panel and input

## #2334 Live browser view that always reacts: panel section

Status: decided, updated after the product owner's final texts of 27 Dec 2026, 07:26Z, the early review and the architect's decisions on its seven points (27 Dec, 07:38Z and 07:40Z). The four person-facing texts in section 2 are **final**. Scope: repairs 1 and 5 on the panel side, the texts the person reads in the live view's input and connection notices, and how the panel shows the video connection's four reports. Not in scope: connecting with the first usable address (repair 2), the connection side of repairs 3 and 6, the server side of repair 5, and repair 4.

Read on: the brief for #2334 (decided 27 Dec 2026); release code at `ceb4f819d5`; ADR file "ADR-081 — Dedicated browser input connection" (`docs/internal/architecture/ADR-081-dedicated-browser-input-connection.md`).

Files (written by this lane only): `src/components/browser/BrowserLiveView.tsx`, `src/lib/browserInputWebRTC.ts`, their helpers (`browserInputCodec.ts`, `browserLiveViewModel.ts`) and their tests. The seam to the video connection's file stays: the input connection keeps using `waitForIceGatheringComplete` from `src/lib/browserWebRTC.ts` under that name.

### 1. End state (behaviour, as the person sees it)

**Correction to ADR-081.** ADR-081 says both input channels "feed the existing authorization, current-frame and input execution guards" and that "input still pauses when the current picture is unsafe". This spec ends that: input is no longer tied to a picture number. A click carries its position together with the size of the picture it was made on; the server places it. Who may drive, and whether the input connection is open, still decide whether input can be sent.

| # | Behaviour | From the brief |
|---|---|---|
| B1 | Input always goes through while the person is driving and the input connection is open. No page change, "Back", reload, new picture, video interruption or busy browser stops the panel from sending. | Should-be 1; causes D, F |
| B2 | Mouse movement: only the newest position is sent; older waiting positions are replaced. Exception: while a button is held, every movement stays, in order with press and release. | Should-be 1 |
| B3 | Scrolling: steps not yet sent are added into one step, never thrown away. | Should-be 1 |
| B4 | Clicks and keys go in the order the person made them, and ahead of waiting movement. A scroll made before a click is sent before that click. | Should-be 1 |
| B5 | A click that was handed to the open input connection shows a mark at the clicked spot at once, before any answer from the browser. While that connection is down, the panel keeps no clicks for later and shows no mark. | Should-be 2 |
| B6 | A busy browser shows no message: whatever recovers on its own is not displayed (product owner, 27 Dec). The click ring (B5) is the only cue that a click was taken. | Should-be 3, as narrowed by the product owner |
| B7 | If the browser hangs for 3 s, the waiting inputs are dropped together. Only if one of them had not started yet, one short notice says inputs were lost (no counts). A running input that reaches its 3 s takes everything waiting with it at the same moment; the notice comes once, only if something was waiting. Nothing stays held down. The next click works with no button press and no reconnect. | Should-be 4; cause E; Q1 |
| B8 | There is no paused state. Nothing the person does can make a hang last longer, and a second hang on the same connection behaves like the first. | Repair 1; cause A |
| B9 | A mouse or key release is always sent, also while the browser is busy, while video reconnects and when the input connection fails (then the browser is told to release everything). | Trap |
| B10 | The agent's own browser tools behave exactly as before. | Trap |
| B11 | The input connection reconnects by itself, with the same retry times as the picture (after 1, 2, 4 … 256 s, 9 tries). Today it stops and waits for "Retry input". | Product owner, 27 Dec |
| B12 | While the picture reconnects, the last picture just dims; clicks are still allowed and sent. | Q4 |

### 2. Wording (final, product owner 27 Dec 2026 07:26Z)

Product owner: whatever recovers on its own is not displayed. Four messages, never two at once, one Retry. Reasons and attempt numbers go to the log only. Neutral voice, per the omnipus-voice rules. The texts live in one place in the code (`browserLiveNotice.ts`).

| # | When it shows | Text | What the person can do |
|---|---|---|---|
| T1 | A click is made and handed to the open input connection | No text: a short ring at the clicked spot (no motion when reduced motion is on) | Nothing needed |
| P1 | While opening, before the first picture on this panel | `Connecting to the live browser…` | Wait |
| P2 | Only after this panel has shown a picture. A refused input while a different tab is coming to the front counts from the panel's command or the tab change announcement until the new tab's first picture is shown, including after the command connection comes back. Other losses before input starts include waiting for a same-tab page change or resize, clicking a visible picture before its page size is known, a connection drop, and a server drop of waiting input that had not started. A click, non-modifier key press, or piece of typed or pasted text that fails to send counts as one loss and is not replayed. A modifier alone or a failed key release does not count | For tab change: `The new tab wasn't on screen yet, so your last click or key wasn't carried out. Try again.` Otherwise: `The browser didn't respond. Your last clicks and keys were not carried out.` One notice uses the reason for the latest loss. It stays while the person types and clears 10 s after the latest loss, on the next click that goes through, or on F6 | Check the picture, then click or type again |
| P3 | Picture OR input not back 15 s after the first sign of trouble, or 15 s after opening or Retry with no picture (same text for both) | `The live view isn't connected.` + `Retry`. What still happens by itself depends on the cause ("What goes on while P3 shows", below); the message goes once picture and input both work | Retry |
| P4 | An open page from before an update talks to the updated server | `The live browser was updated. Reload the page to use it again.` Sent by the server as the input-state reason; the old page shows it, and the new panel shows it too if it ever gets that reason. No Retry with it (on the new panel; an old page shows its own "Retry input" button next to any failure text, and pressing it brings the same message again, which is fine; no test for its absence) | Reload the page |
| — | Busy browser; a gap shorter than 2 s; picture or input back | No text | Nothing |

**One clock** (product owner 07:26Z; early-review point 1; architect 07:38Z and 07:40Z). The panel keeps one clock per interruption. It starts at the FIRST sign of trouble from any source and is not restarted by automatic tries. While opening, and after Retry, the clock starts with that start:

| First sign | Source |
|---|---|
| Opening the view, or Retry | The panel's own start |
| Video connection `unsteady` (or `dropped` without `unsteady` before it; then the clock is placed `downMs` back) | Video connection report (section 4) |
| The server's picture feed stopped (`browser_video_health` lost, recovering, unrecoverable) | Server (early-review point 2) |
| The shown picture is not the current page's picture (frame not proven for the current page, for example a refused new picture) | Panel frame check (early-review point 3) |
| The video track reports no data (`mute`) | Browser |
| The input connection failed | Input connection |
| The socket to the server dropped or reported an error | Socket |
| Input gets no answer (the 10 s rule below fires) | Panel; the clock is set back to the moment the oldest unanswered input was sent |

At 2 s on the clock the last picture dims, but only when the picture is missing; at 15 s P3 shows. If only input is missing: nothing until 15 s, then P3. Both go once picture and input work again ("back" plus a new picture of the current page). A gap shorter than 2 s shows nothing (a page change with 1 s without a picture shows nothing). A sign that never stopped anything (both still work) clears the clock at once.

**A size change and the clock** (architect 22:42Z). Asking the server for a new size (`browser_viewport`) never starts the clock by itself. Only a new `capture_generation` without a confirmed picture does. The panel does not wait for an answer to a size request, because not every request gets one:

| Size request | What the server sends |
|---|---|
| Size and sharpness are already the current ones, and Chrome still measures them | Nothing |
| Another viewer has control | A status message, no new `capture_generation`. The same message is not sent again within 2 s |
| A newer size request arrives while this one is still waiting its turn | Nothing for the older one; only the newest is carried out |
| Chrome does not take the requested size, also when it ends up at the same size as before | A new `capture_generation`, with the size Chrome really has |
| The page is showing its own view (for example a phone size) | A new `capture_generation`, with the size of that view, also when that size did not change. The requested size is kept for the time after the view. A view that sets no size of its own takes the requested one |
| The change fails | A status message. If the change had already begun, a new `capture_generation` without a size came before it, and the clock runs |

A change that is carried out can give two new numbers in a row: first one without a size (the old picture is out of date), then one with the measured size. The panel goes by the newest. Two numbers in a row are one interruption (architect 22:44Z): the clock runs from the first `capture_generation` without a confirmed picture, a newer one does not start it again, and it ends when the picture for the newest one is confirmed. `css_width` and `css_height` are the measured size and can differ from the requested one; the panel never waits for the two to be equal.

**What goes on while P3 shows** (architect 22:07Z, 22:09Z, 22:19Z and 22:21Z). It is not the same for every cause:

| What is missing | What happens by itself | Afterwards |
|---|---|---|
| Video connection | It goes on trying: 9 tries, about 8.5 minutes of waiting (Part A, section 2) | Retry |
| Input connection | It goes on trying, with the same times: 9 tries (B11) | Retry |
| The picture feed stopped, or a new picture was refused | The server asks again through the existing limited repeat (Part C S6, S14) | Retry |
| A new page's picture failed before it could be requested | The server tries once more by itself; after that, Retry starts it again. | Retry |
| The server could not keep up with the page changes and has stopped following them | The server marks the shown picture as not proven, so P3 comes. No timer and no loop: it follows the page again when a video connection is started (also by an automatic try), on a tab change, or on Back, reload, stop or an address from the panel | Retry: the server follows the page again |

**Opening and after Retry.** The clock starts with that start: P3 comes at 15 s and goes when the picture is there. If Chrome is still being downloaded the very first time, the message may show after 15 s; no extra text for that. Retry must not break off a running download.

**Hidden tab.** Time in a hidden tab does not count. When the tab becomes visible and something is still missing, the clock starts at 0.

**Retry** starts BOTH connections afresh (picture and input) and the clock starts again with it; the panel is then opening again (P1). One button, one message: P3 and P4 have one Retry place (P4 none); kept messages (who is driving, tabs, page errors, "browser is switched off") take that place when they show, and then no P-message shows. One exception (#2334): when another viewer is driving and the live view isn't connected, both messages show. P3 with the one Retry comes first, the message about the other viewer stands below it, and neither covers the other.

**Removed** (product owner 07:26Z): "Starting live video…", "Waiting for the first frame…", "No video received from the live browser…", every "Retry input" and "Resume input" text, "Input resumed. Some recent actions were not sent; they were not replayed.", "Browser input was not sent. Check the connection and try again.", attempt numbers, the translated video failure reasons on screen (now in the log), "Browser fell behind…", "Could not pause browser input safely…", "Waiting for the current page to appear before enabling input…", "Reconnecting video to restore browser input…", "Pointer input is unavailable until the page size is confirmed.", "Browser input is unavailable because this browser cannot confirm displayed video frames.", "Resizing browser. Input will resume when the new picture is ready.", "Browser resize did not finish." with "Retry browser" and its 15 s timer (architect 07:38Z), "The browser could not confirm the new page picture. Reload the page or retry the browser connection." (text from the server; now only in the server log, with its cause; architect 22:07Z). Unchanged: messages about who is driving, tabs, page errors, and "browser is switched off".

**Inputs the server refuses** (early-review point 4; architect 07:38Z). Every ordered input gets exactly one ending. The server's "done" report becomes "finished with up to number X" and moves on for refusals that do not count as drops, such as when somebody else is driving; their reasons go to the log. Inputs refused for too many at once or for arriving after their control round ended are reported dropped instead (M2, S11, S12). So a refused input never leaves the panel waiting, and the 10 s rule below never counts a healthy connection as broken because of refusals.

No own notice when waiting inputs get neither "finished" nor "dropped" for 10 s: the input connection then counts as broken and reconnects by itself (B11). The clock is then set back to the moment the oldest unanswered input was sent. Before those 10 s nothing dims because of a busy browser (B6). This needs M1 and is built with it.

### 3. Message shapes that change (architect check 27 Dec: Q2 and Q3 decided; field names final in the contract)

Today the server sends nothing to the panel on the input channels, so the panel cannot know an input was done. The page and the server come from one program, so old fields go at once; nothing stays "optional for one release".

| # | Message | Direction, path | Fields |
|---|---|---|---|
| M1 | Inputs finished | server → panel, on the ordered input channel; protocol becomes `omnipus.input.v2`, server-to-panel kinds added | `input_epoch`, `control_epoch`, `finished_through_seq` (highest ordered sequence that ended: carried out, cut off after starting, or refused without a drop report; early-review point 4). This number does not report success. An input already reported dropped was not carried out, even when a later number passes it |
| M2 | Inputs dropped | same path | `input_epoch`, `control_epoch`, `through_seq` (everything up to here is settled), `lost_unstarted` (true when at least one dropped input had not started, or when a command cut off a running input that verifiably did not reach the browser; no per-kind counts. A release or a mouse movement that a command dropped does not count, because the server lets go of everything held by itself. When a command cut off a running click, key, scroll step or text and the browser may have it, `lost_unstarted` stays false for that command round, and the panel gets `browser_status` with the text "Something changed on the page while you clicked or typed. Check whether it worked." So the person gets one of the two messages, never both). Everything held is released before a later input runs. Sent in these cases, and only after the running input has ended (Part C S3): when waiting inputs have waited 3 s, when a running input reaches its 3 s (`lost_unstarted` is false if nothing was waiting), when the queue is full, when a command such as "Back" discards older waiting inputs (then with the OLD `control_epoch`), when an input's command does not come within 3 s (then with the input's own `control_epoch`), when an input on the ordered channel arrives after its command round is over (also with its own, lower `control_epoch`), and when an input is refused for too many at once (then after all earlier ones have ended). The waited time goes to the server log only (18:10Z) |
| M3 | Input frame | panel → server | `capture_generation` and `capture_id` are removed from the input frame at once. `x`, `y` are always sent with `capture_width`, `capture_height` taken from the same measurement; the server places the click by that size. |
| M4 | Input state | server → panel (socket) | Reason `reliable input queue expired` is no longer sent; M2 replaces it. No pause, so no "take control again" after a drop. M4 may take a reason out, but no field of `browser_input_state` may be renamed or become required (an old page reads P4 only in the shape it knows). |
| M6 | Old protocol | server → old page | A channel opened with `omnipus.input.v1` is refused, and the server sends the input state `failed` with P4 as its reason. Never a silent failure |
| M5 | Video connection closed by the server | server → panel | Decided: existing `browser_webrtc_state`, reason `offer_superseded`, field `offer_id`. Team C writes the contract change, with the server work. It is sent with `available: true` and never names an offer that is already the live connection (Part C S13). The panel shows no text from it; cause and attempt numbers go to the log |

#### 3a. Packet layout `omnipus.input.v2` for M1, M2 and M3

The example bytes were worked out by hand from these tables, not with an encoder.

##### Common rules

| Rule | Value |
|---|---|
| Channels | M1 and M2: server to panel, only on `input-reliable`. M3: panel to server, on `input-reliable` and `input-hover` |
| Numbers | 64-bit float, little-endian, 8 bytes |
| Text | Length in bytes as a 16-bit whole number, little-endian, then UTF-8 |
| `lost_unstarted` | One byte: `00` = false, `01` = true. Any other value is refused |
| Order | Present fields follow each other in bit order, without gaps |
| Refused | Any version byte other than `02`, unknown kind, a set bit that the kind does not have, missing or extra bytes, more than 65536 bytes |

The kind byte replaces the field `type` for M1 and M2, and `kind` for M3.

##### Header (all packets, 9 bytes)

| Offset | Length | Content |
|---|---|---|
| 0 | 3 | `4f 42 49` ("OBI") |
| 3 | 1 | Version `02` |
| 4 | 1 | Kind: 1 `mouse_move`, 2 `mouse_down`, 3 `mouse_up`, 4 `wheel`, 5 `key_down`, 6 `key_up`, 7 `text`, 8 = M1 finished, 9 = M2 dropped |
| 5 | 4 | Field mask, 32 bits, little-endian |

##### M1 `browser_input_finished`: 33 bytes, kind 8, mask always `0x00118000`

| Offset | Length | Field | Bit |
|---|---|---|---|
| 9 | 8 | `input_epoch` | 15 |
| 17 | 8 | `control_epoch` | 16 |
| 25 | 8 | `finished_through_seq` | 20 |

Example: `input_epoch` 1, `control_epoch` 4, `finished_through_seq` 17

```
4f4249 02 08 00801100 000000000000f03f 0000000000001040 0000000000003140
```

##### M2 `browser_input_dropped`: 34 bytes, kind 9, mask always `0x00618000`

| Offset | Length | Field | Bit |
|---|---|---|---|
| 9 | 8 | `input_epoch` | 15 |
| 17 | 8 | `control_epoch` | 16 |
| 25 | 8 | `through_seq` | 21 |
| 33 | 1 | `lost_unstarted` | 22 |

Example: `input_epoch` 1, `control_epoch` 4, `through_seq` 23, `lost_unstarted` true. With false only the last byte changes to `00`.

```
4f4249 02 09 00806100 000000000000f03f 0000000000001040 0000000000003740 01
```

##### M3 `browser_input`: kinds 1 to 7, length depends on the fields

| Bit | Field | Type |
|---|---|---|
| 0 | `x` | number |
| 1 | `y` | number |
| 2 | `capture_width` | number |
| 3 | `capture_height` | number |
| 4 | `button` | text |
| 5 | `delta_x` | number |
| 6 | `delta_y` | number |
| 7 | `key` | text |
| 8 | `code` | text |
| 9 | `key_code` | number |
| 10 | `text` | text |
| 11 | `modifiers` | number |
| 12 | `url` | text |
| 13 | was `capture_generation` | refused when set |
| 14 | was `capture_id` | refused when set |
| 15 | `input_epoch` | number |
| 16 | `control_epoch` | number |
| 17 | `reliable_seq` | number |
| 18 | `hover_seq` | number |
| 19 | `gesture_barrier` | number |
| 20 to 31 | not in M3 | refused when set |

Bits 0 to 12 and 15 to 19 are the same as in v1.

Example: a left mouse press, 79 bytes, mask `0x000b801f`

| Offset | Length | Field | Value | Bytes |
|---|---|---|---|---|
| 9 | 8 | `x` | 412 | `0000000000c07940` |
| 17 | 8 | `y` | 96 | `0000000000005840` |
| 25 | 8 | `capture_width` | 1280 | `0000000000009440` |
| 33 | 8 | `capture_height` | 720 | `0000000000808640` |
| 41 | 6 | `button` | "left" | `0400 6c656674` |
| 47 | 8 | `input_epoch` | 1 | `000000000000f03f` |
| 55 | 8 | `control_epoch` | 4 | `0000000000001040` |
| 63 | 8 | `reliable_seq` | 18 | `0000000000003240` |
| 71 | 8 | `gesture_barrier` | 2 | `0000000000000040` |

```
4f4249 02 02 1f800b00 0000000000c07940 0000000000005840 0000000000009440 0000000000808640 04006c656674 000000000000f03f 0000000000001040 0000000000003240 0000000000000040
```

##### Shared golden file

`contracts/testdata/browser-input-v2-packets.json` holds these examples (M2 with true and with false). The server test and the panel test both read it. It is never regenerated from an encoder.

### 4. The video connection's four reports (architect: B, 07:40Z)

The panel listens to the connection's report callback instead of its old failure callback. The report's TypeScript shape is defined in the video-connection file; this lane only reads it. `unsteady` is sent once per interruption, as soon as it starts, and always ends with `back` or `dropped`; `back` may come without `dropped` before it. A connection that breaks without warning sends `dropped` directly.

| Report | What the person sees | Input |
|---|---|---|
| Unsteady | Starts the one clock (section 2). Nothing for 2 s; then the last picture dims | Keeps going |
| Dropped (retrying) | Clock started at the first sign (if no `unsteady` came, placed `downMs` back). Dimmed from 2 s; cause to the log | Keeps going (Q4: allowed) |
| Trying again | Same; attempt number to the log | Keeps going |
| Back | Undimmed at the first new picture of the current page after "back" ("back" means connected; the picture follows). No text | Keeps going; no reconnect of input |
| Dropped, gives up | P3 when the clock reaches 15 s | Keeps going while the input connection is open |

Before the first picture there is nothing to dim: P1 shows until P3 is due. "A picture was shown" means shown on this panel since it opened (or since Retry), not that a connection once stood.

**The panel's own starts name no capture, and an answer for another capture is adopted** (Q10, decided). Like the automatic retries, every new start the panel makes carries no picture number; the server answers for its current capture and names it. An answer for the current offer that names a different capture than the panel last knew (today thrown away, or held until the next picture boundary) is now adopted: the panel takes the capture the answer names. Only an answer for an offer the panel has already replaced is ignored; it starts nothing, because the answer to the newer offer is on its way. **An answer the panel still has to throw away starts a new connection** (Q9, decided): this is an answer for the current offer that the panel cannot use. The first one in a row: stop and start again at once, counted as a "dropped" with cause `other`; the second in a row: start again after 1 s. Otherwise the connection would wait out its 30 s.

**Input connection and the shared address wait.** The input connection uses the new shared wait unchanged: no offer without a usable address; "nothing usable" counts as a failed attempt and the input connection tries again by itself (B11). After an input attempt that was answered but never became ready, its next attempt passes the shared helper's optional third argument `{ waitForAll: true }` (connection section v2, section 1); a ready connection or a new start clears it. The input file passes it; the helper itself is not edited in this lane.

### 4a. Early review: the seven points and their status

Source: the early review of 27 Dec 2026 (07:45Z) in the coordination folder of this work; decisions by the architect at 07:38Z and 07:40Z.

| # | Point | Decision | Panel (this lane) | Server or other lane |
|---|---|---|---|---|
| 1 | The 15 s start at the first sign, not after the connection's own 15 s | Yes; one clock, dim at 2 s, P3 at 15 s; first sign as a separate `unsteady` report (B) | Built: one clock with a start time from any source (section 2); listener for `unsteady`, `dropped` (with `downMs`), `trying-again`, `back` | Video connection file: send `unsteady` and `downMs` (open, connection lane) |
| 2 | Connected is not "picture there" | Dimming and P3 also follow `browser_video_health` | Built: a stopped feed is a first sign and counts as picture missing | None |
| 3 | A refused new picture leaves the old page | Server asks again through the existing limited repeat for a stopped picture; until the new page's picture is there, the picture counts as not back | Built: a picture not proven for the current page counts as missing (dim at 2 s, P3 at 15 s); the old picture is never shown as live without a message past 15 s | Server: ask again (open, Team C after #2306) |
| 4 | Inputs the server refuses | "Finished with up to X", moving on for refused ones; only too many at once counts as dropped | Today no panel rule waits on answers, so a refusal cannot break a healthy connection; the 10 s rule is built with M1 and counts "finished", not "done" | Server: finished-with report (open, Team C after #2306); contract M1 (open) |
| 5 | Server's 2 s single-input limit vs 2 s hang | One limit, 3 s: what has not got through after 3 s ends, everything waiting is dropped with it at the same moment, held buttons are released; the next input the person makes starts normally; a started input is never repeated and never reported as not carried out | Nothing to build: P2 only on `lost_unstarted` | Server: 3 s limit (open, Team C after #2306) |
| 6 | A new picture cancels a running input on the server | A new picture does not cancel an input | Built: the panel no longer sends a picture number and no longer releases held input on a picture change | Server (open, Team C after #2306) |
| 7 | "Back" cannot turn red on Linux | Recorded order of events as a test, plus the 30 runs on macOS | None | Test with the recorded order (open, test author; row S4r); the 30 runs on macOS (early reviewer) |

Smaller points: the input gate keeps only "allowed to act" and "input connection ready" (built; a test demands it, test author). The resize text and its timer go (built). Clicking after hard scrolling: measure once afterwards, no rule now.

### 5. Traps and how this spec covers them

| Trap | Covered by |
|---|---|
| Mouse release always gets through | B9; held buttons are tracked in the panel and released on input failure; the server releases everything held before a later input runs (M2, Part C S15); scenario S6 |
| Position and panel size together | M3; one measurement gives x, y, width and height; scenario S7 |
| The agent's own tools unchanged | B10; no file of the agent's browser tool is in this lane; the server part (Team C) carries the regression test |
| Test row "input during pause" (`BrowserLiveView.dedicatedInput.test.tsx`, `it.each(... 'input during pause')`) demands today's pause | That row and the whole "automatically recovers pressure" set are replaced by S1 to S3, reason: the #2334 decision of 27 Dec 2026 and this spec. The new rows are written by the test author, not the developer. |
| Never send an offer without a usable address | Input connection keeps the shared wait; S9 checks no offer without a candidate |
| No media server, relay or new connection | M1 and M2 use the existing input channel |

### 6. Test set-ups without a build machine (design only)

All in jsdom with the existing fake peer connection and fake socket of the panel tests, and fake timers.

| Set-up | How it is made |
|---|---|
| A 2 s hang | The fake server side of the ordered channel holds back M1 for 2000 ms of fake time, then sends `finished_through_seq` for everything sent. Repeated five times on one panel; the peer factory must be called once. Variants: click, key, scroll, button held across the hang. |
| A long hang with drop | Same, but at 3000 ms the fake sends M2 with `lost_unstarted` true (and, as a variant, false); then a new click must be sent at once and answered. |
| Input connection lost | The fake input peer's channel closes; with fake time, new input offers must follow after 1, 2, 4 … s, up to 9, with no button press. |
| Answered, never ready | The fake input peer gets its answer but its channels never open; the next attempt must call the shared wait with `{ waitForAll: true }`; after a ready connection the following attempt calls it without. |
| "Back" | The panel sends Back on the socket; the fake then sends the picture-change messages of a new capture, or none at all (the macOS case where no picture is confirmed). A click 0 ms, 100 ms and 500 ms after Back must be sent, without a picture number. |
| Capture changes between offer and answer | The panel starts with no capture; the fake socket then sends a picture-change message for capture B, then the answer naming capture B (and, as a variant, an answer for an offer the panel already replaced). The answer for the current offer must be applied, with exactly one start and one offer; the replaced one must start nothing. |
| An address search that never ends | A fake peer whose gathering state stays "gathering" and never reports the end. The shared wait must end by its own bound; with no candidate, no offer is sent, the attempt counts as failed (no text of its own; P3 comes at 15 s), and nothing waits forever. Uses the real shared wait, not a stub. |

### 7. Acceptance scenarios

Brief "Done means" items: DM1 two-second hang ×5; DM2 30 "Back" and 100 page changes with a click right after; DM4 45 minutes without a stop. DM3 (first picture) and DM5 (processor) are hands-on only (S12, S13). On macOS, the 30 "Back", the 100 page changes, the 50 starts, the 45 minutes and the processor measurement are run by the early reviewer on the finished build, before the landing, with one day's notice.

| # | Given | When | Then | Traces to |
|---|---|---|---|---|
| S1 | Driving, input open | The browser hangs 2 s while the person clicks, scrolls, types and holds a button; five times on one connection | Each input is sent when made; no message; within 1 s of the hang ending a new click is sent and answered; no paused state; one connection | DM1, B1, B6, B8 |
| S2 | Driving after the panel has shown its first picture | The browser hangs 3 s with inputs waiting, some not started | The drop report comes; P2 shows; nothing shows as held; the next click is sent at once. Typing does not dismiss P2. A further loss (including a click, non-modifier key press, or piece of text that fails to send) updates the wording and restarts the 10 s timer. A click that goes through or F6 dismisses it | B7, Q1 |
| S2z | Driving | The drop report says nothing not-started was lost | No message | B7 |
| S2r | One input running, one waiting | The browser hangs 7 s | P2 comes at 3 s, once | B7, Part C S4 |
| S2t | Driving | Waiting inputs get neither an answer nor a drop report for 10 s | The input connection counts as broken and reconnects by itself | §2, B11 |
| S2i | Driving | The input connection closes | It reconnects by itself after 1 s, then 2 s, 4 s …, up to 9 tries; no button needed | B11 |
| S2v | A page opened before an update | It opens the input channel with the old protocol | The page shows P4; it never fails silently | M6 |
| S3 | A hang just ended | A second hang on the same connection | Same as the first | B8, cause A |
| S4 | Driving | "Back", then a click right after; 30 times | Every click is sent and none is held back for a picture | DM2, cause D |
| S4b | A picture is shown | "Back" to a page taken from memory | No dimming after 2 s, no P3, and the shown picture is confirmed as the picture of this page. A click also arrives, but proves nothing on its own. | Part C S10, DM2 |
| S4r | The recorded order of events of "Back" (early-review point 7) | It is replayed | The page change counts as finished and the picture is confirmed | Part C S10 |
| S5 | Driving | A page change, then a click within 500 ms; 100 times | Every click is sent | DM2, cause F |
| S6 | A button is held | The browser hangs, or the input connection fails | The release is sent, or the browser is told to release everything | B9 |
| S7 | The panel is resized | A click during the resize | The click carries the position and the picture size it was made on | M3 |
| S7d | A button is held | The pointer moves | Every movement is sent, in order with press and release | B2 |
| S8 | A picture was shown; video report "dropped", then "trying again", then "back" | The person clicks meanwhile | The picture dims at 2 s from the first sign, no text; it is undimmed at the first new picture after "back"; the click is sent | §4, Q4 |
| S8u | A picture was shown | `unsteady`, then `back` after 1 s, picture continues | Nothing shows: no dimming, no text | §4, early review 1 |
| S8t | A picture was shown | `unsteady`, no `back` | Dimmed at 2 s; P3 at 15 s from `unsteady`, not later; Retry starts both connections | §2, early review 1 |
| S8h | Panel connection stays up | `browser_video_health` reports the feed stopped, nothing for 15 s | Dimmed at 2 s, P3 at 15 s, both gone at the next picture | §2, early review 2 |
| S8n | A page change | The new page's picture does not come (refused once, then accepted) | Nothing for 2 s; then dimmed; gone at the new page's picture; P3 if it takes 15 s | §2, early review 3 |
| S8p | Page change with 1 s without a picture | — | Nothing shows | §2, architect 07:40Z |
| S8f | No picture yet; the first attempt is dropped | The connection tries again and comes back | P1 shows, nothing about an interruption; the first picture ends it | §4 |
| S8c | Picture shown | The capture changes between the panel's offer and the server's answer | The answer is adopted with the capture it names; exactly one start, no second offer, no 30 s wait | §4, Q10 |
| S8r | The panel has replaced its viewer | An answer for the replaced offer arrives | It is ignored; nothing starts | §4 |
| S8d | Picture shown | An answer for the current offer arrives that the panel cannot use; then a second one in a row | The first: a new connection starts at once, not after 30 s; the second: the new start comes after 1 s | §4, Q9 |
| S8o | Opening, or after Retry; no picture and no other sign | 15 s pass | P3 shows; it goes when the picture is there | §2 |
| S8dl | Chrome is being downloaded the very first time | Retry is pressed | The running download is not broken off | §2 |
| S8v | A picture was shown; the tab is hidden for 10 minutes and the connection drops meanwhile | The tab is visible again and the connection is back after 1 s | No message, no dimming | §2 |
| S8i | The picture runs | Only the input connection fails | No dimming; nothing until 15 s, then P3 | §2 |
| S9 | Address search never ends | The input connection starts | The attempt ends within its bound; no offer without a candidate; the next try follows by itself | Trap, B11 |
| S10 | The input connection is open | A click is handed to it | The mark shows in the same frame | B5 |
| S10d | The input connection is down | A click is made | No mark; the click is not kept and not sent later | B5 |
| S11 | Normal use | 45 minutes on a real macOS computer | No stop; hands-on only | DM4 |
| S12 | The finished build | 50 starts | First picture within 3 s on Linux, 6 s on macOS; hands-on only | DM3 |
| S13 | The finished build | One processor measurement | The measured value is recorded; hands-on only | DM5 |

### 8. Questions

Decided in the architecture check of 27 Dec 2026 (`CA-CHECK-2334-DRAFTS-20261227.md` in the coordination folder of this work):

| # | Question | Decision |
|---|---|---|
| Q2 | What does the drop report count? | Only whether an input that had not started was lost; no per-kind counts (M2; certain, 27 Dec after the product owner's answer) |
| Q3 | Where do M1/M2 travel? | Ordered input channel, protocol v2; old fields go at once; an old page says "reload the page" (M3, M6, P4) |
| Q5 | Does a resize still block input? | No; the server places by the size sent with the click |
| Q6 | Scroll made before a click | Scroll first (B4) |
| Q7 | Click mark | New catalog entry, small, decided before the code |
| Q8 | 10 s without answer or drop report | No own notice, no new button; the input connection counts as broken and reconnects by itself (B11) |

Answered by the product owner, 27 Dec 2026 07:22Z (relayed by the architect):

| # | Question | Answer |
|---|---|---|
| Q1 | After how long does the server drop waiting inputs? | 3 s |
| Q4 | Clicks while the picture is interrupted? | Allowed (B12) |
| Messages | How many | Fewer: whatever recovers on its own shows nothing. The four messages in section 2 were decided at 07:26Z |

Decided by the architect at 07:15Z on 27 Dec 2026:

| # | Question | Decision |
|---|---|---|
| Q9 | Loop guard for restarts after a thrown-away answer | First in a row: start again at once; second in a row: after 1 s (§4, S8d) |
| Q10 | Do the panel's own new starts still name a capture? | No. An answer with a different capture is adopted, unless the viewer was already replaced (§4, S8c, S8r) |
| "Interrupted" wording | Only once a picture was shown | Yes; superseded by the four messages (§2), which include no interruption text |

### 9. Existing rows in this lane's test files that change because of the connection rules

Lines at `ceb4f819d5`. Approved in the architecture check for exactly these rows (made-up offers get an address, their demands stay; the old retry times change); the new rows are the test author's.

| File:line | Row (today) | Rule | Change |
|---|---|---|---|
| `browserInputWebRTC.test.ts:48` (checked at 68) | "sends the offer after the ICE-gathering bound elapses even if gathering never completes", with an offer that has no address | No offer without an address | The fake offer gets an address line; the empty case becomes: no offer, state `failed` |
| `browserInputWebRTC.test.ts:8, 36, 135, 159`; checks at `94, 192, 253, 343, 386` | Fake offers `offer-sdp` without an address | Same | Add one address line; what is checked stays |
| `BrowserLiveView.recovery.test.tsx:30` | Fake offer `test-offer` without an address | Same | Add one address line |
| `BrowserLiveView.dedicatedInput.test.tsx:32, 37` | Fake offer `offer` without an address | Same | Add one address line |
| `BrowserLiveView.recovery.test.tsx:61` (lines 67, 70, 77) | "keeps server offer failures inside the exponential retry budget": 5 retries from 15 s, 6 offers | Retries after 1 s, 9 tries | 9 retries from 1 s doubling, 10 offers |
| `BrowserLiveView.dedicatedInput.test.tsx:10`, `BrowserLiveView.webrtcInputRouting.test.tsx:56, 148, 192` | Fakes of the video connection with only the old failure callback | New report callback | Add the report callback to the fakes |
| `BrowserLiveView.webrtcInputRouting.test.tsx:1039` | "cannot replace current health identity with an unknown old answer capture": an answer with an unknown capture is not applied and a new start follows | Answer with a different capture is adopted (Q10) | The answer is applied with its capture; no new start (S8c) |
| `BrowserLiveView.webrtcInputRouting.test.tsx:1050` | "waits for a committed boundary before replacing a mismatched pending viewer": an answer with another capture starts nothing until a boundary | Same | The answer is adopted at once; no wait for a boundary (S8c) |
| `BrowserLiveView.webrtcInputRouting.test.tsx:1035, 1047, 1059, 1071, 1093, 1145` | Panel starts named with `{ captureId, generation }` | The panel's own starts name no picture number (Q10, decided) | Starts carry no capture |

Not changed by the connection rules: the first-picture deadline rows (`BrowserLiveView.firstFrameTimeout.test.tsx`, `BrowserLiveView.videoHealth.test.tsx`), which build on the 30 s first-answer wait that stays. Changed by this spec's own decisions, not by the connection rules: every expected input frame with `capture_generation` (for example `webrtcInputRouting.test.tsx:227, 590, 626`, `dedicatedInput.test.tsx:78, 81, 121`) and the pause rows (§5).

**Full list of existing rows that change** (built by searching the test files for each changed rule, so it may list rows that still pass unchanged; only rows that fail are changed, and only the listed rows may be changed):

| file:line | Test name | Old expectation (matched lines) | New expectation | Rule |
|---|---|---|---|---|
| `src/components/browser/BrowserLiveView.annotationFrame.test.tsx:23` | keeps crop pixels and original CSS proof across asynchronous crop (retire=%s) | 50: `if (retire) act(() => state.callbacks?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: `<br>50: `if (retire) act(() => state.callbacks?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: ` | input frame without capture_id / capture_generation<br>held buttons/keys stay held across picture changes | M3, ADR-081 correction, B1, early review 6 |
| `src/components/browser/BrowserLiveView.browserOff.test.tsx:139` | offers Retry; clicking it clears the sentence and opens a fresh connection | 143: `expect(screen.getByTestId('browser-live-retry')).toBeInTheDocument()`<br>146: `fireEvent.click(screen.getByTestId('browser-live-retry'))` | Retry opens a new connection attempt (picture and input), never a lone video restart | product owner 07:26Z (Retry starts both) |
| `src/components/browser/BrowserLiveView.browserOff.test.tsx:158` | an attached panel shows the sentence after the refusal and close; Retry opens a fresh connection with a new attach | 169: `fireEvent.click(screen.getByTestId('browser-live-retry'))` | Retry opens a new connection attempt (picture and input), never a lone video restart | product owner 07:26Z (Retry starts both) |
| `src/components/browser/BrowserLiveView.browserOff.test.tsx:185` | Retry clicked before the server close still opens a fresh connection — never a new video offer on the old attachment | 191: `fireEvent.click(screen.getByTestId('browser-live-retry'))` | Retry opens a new connection attempt (picture and input), never a lone video restart | product owner 07:26Z (Retry starts both) |
| `src/components/browser/BrowserLiveView.controlToggle.test.tsx:157` | surfaces a browser_status error message before any video attaches, stopping the connecting spinner | 171: `expect(screen.queryByText('Waiting for the first frame…')).not.toBeInTheDocument()` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:0` | (file level / helper) | 50: `socket.receive({ type: 'browser_video_health', session_id: 's1', state: marker === undefined ? 'transitioning'`<br>50: `socket.receive({ type: 'browser_video_health', session_id: 's1', state: marker === undefined ? 'transitioning'`<br>67: `await waitFor(() => expect(document.querySelector('[data-input-state="ready"]')).not.toBeNull())` | input frame without capture_id / capture_generation<br>held buttons/keys stay held across picture changes<br>states idle/connecting/ready/switching/failed; never paused or a resize state | M3, ADR-081 correction, B1, early review 6, B8 |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:71` | requires dedicated input at %s without fallback; Retry preserves media | 78: `type: 'browser_input', kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, captur`<br>81: `type: 'browser_input', kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: capture`<br>91: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc`<br>86: `expect(screen.getByTestId('browser-input-error')).toHaveTextContent('Input connection lost')`<br>92: `expect(screen.getByTestId('browser-input-error')).toBeVisible()`<br>94: `fireEvent.click(screen.getByRole('button', { name: 'Retry input' }))`<br>97: `await waitFor(() => expect(document.querySelector('[data-input-state="ready"]')).not.toBeNull())` | input frame without capture_id / capture_generation<br>no input error strip; input reconnects by itself; P3 after 15 s<br>the text is gone; P1/P2/P3/P4 or nothing (log line)<br>states idle/connecting/ready/switching/failed; never paused or a resize state | M3, ADR-081 correction, product owner 07:26Z; B11, product owner 07:26Z texts, B8 |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:102` | waits for the control acknowledgment and its presented capture generation | 111: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc`<br>114: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:125` | queues Retry behind failed-input retirement without replacing media or its socket | 130: `fireEvent.click(screen.getByRole('button', { name: 'Retry input' }))`<br>133: `expect(screen.getByTestId('browser-input-error')).toBeVisible()`<br>134: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>no input error strip; input reconnects by itself; P3 after 15 s<br>input frame without capture_id / capture_generation | product owner 07:26Z texts, product owner 07:26Z; B11, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:141` | uses a fresh attachment when the failed-input retirement socket cannot send | 145: `expect(screen.getByTestId('browser-input-error')).toBeVisible()`<br>146: `fireEvent.click(screen.getByRole('button', { name: 'Retry input' }))` | no input error strip; input reconnects by itself; P3 after 15 s<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z; B11, product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:151` | shows the real backlog pause and enables explicit resume only after release acknowledgment | 155: `expect(screen.getByText('Browser fell behind. Input paused.')).toBeInTheDocument()`<br>156: `expect(screen.getByRole('button', { name: 'Resume input' })).toBeDisabled()`<br>171: `expect(screen.getByRole('button', { name: 'Resume input' })).toBeEnabled()`<br>177: `fireEvent.click(screen.getByRole('button', { name: 'Resume input' }))`<br>167: `document.querySelector('[data-input-mode="dedicated"]')?.getAttribute('data-input-blocked-by'),`<br>180: `document.querySelector('[data-input-mode="dedicated"]')?.getAttribute('data-input-blocked-by'),`<br>170: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc`<br>172: `expect(document.querySelector('[data-input-state="paused"]')).not.toBeNull()`<br>174: `expect(document.querySelector('[data-input-state="paused"]')).not.toBeNull()`<br>178: `expect(document.querySelector('[data-input-state="ready"]')).not.toBeNull()` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>blocked only by cannot-issue-commands or input-state<br>input frame without capture_id / capture_generation<br>states idle/connecting/ready/switching/failed; never paused or a resize state | product owner 07:26Z texts, B1, Q5, M3, ADR-081 correction, B8 |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:188` | automatically recovers pressure only with continuous safe remote focus: %s | 188: `it.each(['focused', 'blurred', 'hidden', 'new capture', 'input during pause'])('automatically recovers pressur`<br>202: `expect(document.querySelector([data-input-state="${scenario === 'focused' ? 'ready' : 'paused'}"])).not.toBe`<br>197: `expect(document.querySelector('[data-input-state="paused"]')).not.toBeNull()`<br>202: `expect(document.querySelector([data-input-state="${scenario === 'focused' ? 'ready' : 'paused'}"])).not.toBe`<br>201: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc` | no paused state; drop report -> P2, release, next input sent at once<br>states idle/connecting/ready/switching/failed; never paused or a resize state<br>input frame without capture_id / capture_generation | B7, B8, B8, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.dedicatedInput.test.tsx:209` | stops loading while picture proof is pending, releases held input, and waits for the new picture | 209: `it('stops loading while picture proof is pending, releases held input, and waits for the new picture', async (`<br>215: `expect(screen.getByText('Waiting for the current page to appear before enabling input. Use Stop loading to can`<br>222: `act(() => s.socket.receive({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: 1, control_epoc` | held buttons/keys stay held across picture changes<br>the text is gone; P1/P2/P3/P4 or nothing (log line)<br>input frame without capture_id / capture_generation | B1, early review 6, product owner 07:26Z texts, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:0` | (file level / helper) | 41: `inputStateCallback: { current: null as ((state: 'ready' / 'paused' / 'failed', reason?: string) => void) / nul`<br>48: `constructor(options: { onState(state: 'ready' / 'paused' / 'failed', reason?: string): void }) { super(); inpu`<br>50: `cancelAutomaticRecovery() {}` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:155` | releases control on Escape even after the dedicated input connection fails | 159: `act(() => inputStateCallback.current?.('failed', 'Input connection failed. Retry input.'))` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:168` | keeps IME cancellation local after the dedicated input connection fails | 174: `act(() => inputStateCallback.current?.('failed', 'Input connection failed. Retry input.'))` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:681` | sends all eight held-key presses and release before committing the latest viewport (start %ims) | 701: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>703: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>705: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'paused')`<br>708: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'failed')`<br>717: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>722: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>724: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>731: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')`<br>734: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'failed')`<br>702: `act(() => inputStateCallback.current?.('paused'))`<br>704: `act(() => inputStateCallback.current?.('paused', 'Browser fell behind. Input paused.'))`<br>705: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'paused')`<br>704: `act(() => inputStateCallback.current?.('paused', 'Browser fell behind. Input paused.'))`<br>706: `expect(screen.getByRole('alert')).toHaveTextContent('Browser fell behind')`<br>707: `act(() => inputStateCallback.current?.('failed', 'Input connection failed.'))`<br>735: `expect(screen.getByRole('alert')).toHaveTextContent('Browser resize did not finish')`<br>745: `// generation wedged every gesture behind "Browser resize did not finish."`<br>719: `callbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capt`<br>723: `act(() => callbacksRef.current?.onInputControlAck?.({ type: 'browser_input_control_ack', session_id: 's1', inp`<br>727: `callbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capt`<br>728: `callbacksRef.current?.onInputControlAck?.({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: ` | states idle/connecting/ready/switching/failed; never paused or a resize state<br>no paused state; drop report -> P2, release, next input sent at once<br>the text is gone; P1/P2/P3/P4 or nothing (log line)<br>input frame without capture_id / capture_generation | B8, B7, B8, product owner 07:26Z texts, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:746` | completes the viewport handoff when the presented picture is newer than the acked generation | 762: `callbacksRef.current?.onInputControlAck?.({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: `<br>763: `callbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capt`<br>766: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')` | input frame without capture_id / capture_generation<br>states idle/connecting/ready/switching/failed; never paused or a resize state | M3, ADR-081 correction, B8 |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:810` | never pauses on a no-op %s viewport notification during held input | 826: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')`<br>827: `expect(screen.queryByText('Resizing browser. Input will resume when the new picture is ready.')).not.toBeInThe` | states idle/connecting/ready/switching/failed; never paused or a resize state<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | B8, product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.fillContainer.test.tsx:838` | retries the latest viewport before input restart and fences completion (%s) | 850: `act(() => inputStateCallback.current?.('failed', 'Browser control failed. Retry input.'))`<br>858: `fireEvent.click(screen.getByRole('button', { name: 'Retry input' }))`<br>854: `callbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capt`<br>876: `callbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capt`<br>879: `callbacksRef.current?.onInputControlAck?.({ type: 'browser_input_control_ack', session_id: 's1', input_epoch: `<br>884: `act(() => callbacksRef.current?.onInputControlAck?.({ type: 'browser_input_control_ack', session_id: 's1', inp`<br>873: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>881: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'resizing')`<br>885: `expect(frame.closest('[data-input-mode]')).toHaveAttribute('data-input-state', 'ready')` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>input frame without capture_id / capture_generation<br>states idle/connecting/ready/switching/failed; never paused or a resize state | product owner 07:26Z texts, M3, ADR-081 correction, B8 |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:0` | (file level / helper) | 7: `// panel showed "Waiting for the first frame…" indefinitely and then fell to`<br>54: `/** Matches FIRST_FRAME_TIMEOUT_MS in BrowserLiveView.tsx.`<br>62: `const FIRST_FRAME_TIMEOUT_MS = DEFAULT_FIRST_ANSWER_TIMEOUT_MS + 15_000`<br>95: `// Bugfix (MED, external review F6, 2026-08-13): FIRST_FRAME_TIMEOUT_MS` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>P3 at 15 s after opening (clock starts with opening) | product owner 07:26Z texts, architect 09:01Z (clock with opening) |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:102` | does not fire before the WebRTC cold-start answer budget elapses (must never be shorter than DEFAULT_FIRST_ANSWER_TIMEOUT_MS) | 115: `expect(screen.getByText('Waiting for the first frame…')).toBeInTheDocument()`<br>116: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:119` | surfaces an actionable error when connected and attached but no frame ever decodes | 126: `expect(screen.getByText('Waiting for the first frame…')).toBeInTheDocument()`<br>132: `expect(screen.queryByText('Waiting for the first frame…')).not.toBeInTheDocument()`<br>133: `expect(screen.getByText(/No video received from the live browser/i)).toBeInTheDocument()`<br>129: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 100)` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>P3 at 15 s after opening (clock starts with opening) | product owner 07:26Z texts, architect 09:01Z (clock with opening) |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:140` | does not fire while still connecting — a slow connect is not a first-frame failure | 144: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS * 3)`<br>148: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:151` | never fires when a frame decodes before the deadline | 157: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS - 1_000)`<br>162: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS * 3)`<br>165: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:168` | clears the timeout error when a later frame recovers the stream | 174: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 100)`<br>176: `expect(screen.getByText(/No video received/i)).toBeInTheDocument()`<br>183: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:186` | lets a real transport error win over the generic timeout message | 193: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 100)`<br>198: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:201` | lets a browser_status error win over the generic timeout message | 212: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 100)`<br>216: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.firstFrameTimeout.test.tsx:218` | does not treat metadata as a displayed frame or cancel the first-frame deadline | 225: `act(() => vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS + 1))`<br>226: `expect(screen.getByText(/No video received from the live browser/i)).toBeInTheDocument()` | P3 at 15 s after opening (clock starts with opening)<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | architect 09:01Z (clock with opening), product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:0` | (file level / helper) | 39: `type: 'browser_video_health', session_id: 's1', state: marker === undefined ? 'transitioning' : 'recovered',`<br>40: `capture_id: captureId, capture_generation: generation, css_width: cssWidth, css_height: cssHeight, ...(marker ` | held buttons/keys stay held across picture changes<br>input frame without capture_id / capture_generation | B1, early review 6, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:50` | requires boundary and actual presented frame and sends their exact identity | 60: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>61: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:65` | locks synchronously on a same-size target transition and ignores older frames | 79: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>80: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:93` | keeps input locked until the compositor display time even after a matching callback | 109: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>110: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:114` | cancels queued CSS positions before accepting a new recovered generation | 132: `expect(sendInput.mock.calls).toEqual([[{ kind: 'mouse_move', x: 200, y: 200, modifiers: 0, capture_width: 1280` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:146` | locks input on a loss event even when the server omits optional capture identity | 159: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>160: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:164` | locks a lost feed until a recovered boundary and a new frame are presented | 168: `act(() => callbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'lost',`<br>180: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>181: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:185` | states that input is unavailable when the browser has no frame callbacks | 191: `expect(screen.getByText('Browser input is unavailable because this browser cannot confirm displayed video fram` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:194` | never substitutes a timeout for a missing compositor presentation time | 200: `expect(screen.getByText('Browser input is unavailable because this browser cannot confirm displayed video fram` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:216` | ignores both padding layers, sends CSS pixels, and releases a held pointer at its actual outside point | 230: `[{ kind: 'mouse_down', x: 300, y: 200, button: 'left', modifiers: 0, capture_width: 600, capture_height: 400, `<br>231: `[{ kind: 'mouse_up', x: -50, y: 200, button: 'left', modifiers: 0, capture_width: 600, capture_height: 400, ca` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:235` | requires confirmed CSS geometry for pointer input while allowing proven keyboard input | 239: `act(() => callbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recove`<br>245: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>246: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.frameGeneration.test.tsx:250` | surfaces an operation-only failure without altering the healthy picture or input authorization | 259: `[{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-a', c`<br>260: `[{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-a', capture_genera` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.handover.test.tsx:0` | (file level / helper) | 155: `// hang every later test's own real timers, e.g. FIRST_FRAME_TIMEOUT_MS).` | P3 at 15 s after opening (clock starts with opening) | architect 09:01Z (clock with opening) |
| `src/components/browser/BrowserLiveView.mouseMoveThrottle.test.tsx:244` | does not throttle key events — sent immediately, never coalesced | 253: `{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-test',`<br>254: `{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-test', capture_gene` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.reasonDetail.test.tsx:91` | keeps the plain-language category and the Retry affordance alongside it | 96: `expect(screen.getByTestId('browser-live-retry')).toBeInTheDocument()` | Retry opens a new connection attempt (picture and input), never a lone video restart | product owner 07:26Z (Retry starts both) |
| `src/components/browser/BrowserLiveView.reasonDetail.test.tsx:109` | renders the failure as the panel itself, with no video sink left mounted | 117: `expect(screen.queryByText(/Waiting for the first frame/i)).not.toBeInTheDocument()` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.takeTheWheel.test.tsx:266` | a plain keyboard press (no prior click/take) works during agent activity without acquiring a control lock | 276: `{ kind: 'key_down', key: 'a', code: 'KeyA', key_code: 65, text: 'a', modifiers: 0, capture_id: 'capture-test',`<br>277: `{ kind: 'key_up', key: 'a', code: 'KeyA', key_code: 65, modifiers: 0, capture_id: 'capture-test', capture_gene` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.takeTheWheel.test.tsx:1032` | releases held keys when focus leaves the remote browser | 1032: `it('releases held keys when focus leaves the remote browser', () => {`<br>1040: `{ kind: 'key_down', key: 'Shift', code: 'ShiftLeft', key_code: 16, modifiers: 8, capture_id: 'capture-test', c`<br>1041: `{ kind: 'key_up', key: 'Shift', code: 'ShiftLeft', key_code: 16, modifiers: 0, capture_id: 'capture-test', cap` | held buttons/keys stay held across picture changes<br>input frame without capture_id / capture_generation | B1, early review 6, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.takeTheWheel.test.tsx:1064` | reports failed input without trying another transport or replaying text | 1069: `expect(mockDedicatedSendInput.mock.calls.map(([input]) => input)).toEqual([{ kind: 'key_down', key: 'x', code:`<br>1070: `expect(useUiStore.getState().toasts.map(t => t.message)).toEqual(['Browser input was not sent. Check the conne` | input frame without capture_id / capture_generation<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | M3, ADR-081 correction, product owner 07:26Z texts |
| `src/components/browser/BrowserLiveView.videoHealth.test.tsx:0` | (file level / helper) | 5: `// panel used to learn only by exhausting FIRST_FRAME_TIMEOUT_MS — 45 seconds`<br>9: `// FIRST_FRAME_TIMEOUT_MS is NOT the bug and is deliberately not touched by`<br>53: `/** Mirrors FIRST_FRAME_TIMEOUT_MS in BrowserLiveView.tsx, derived from the`<br>55: `const FIRST_FRAME_TIMEOUT_MS = DEFAULT_FIRST_ANSWER_TIMEOUT_MS + 15_000` | P3 at 15 s after opening (clock starts with opening) | architect 09:01Z (clock with opening) |
| `src/components/browser/BrowserLiveView.videoHealth.test.tsx:73` | shows the loss the moment the gateway reports it, long before the first-frame deadline | 93: `// to just under FIRST_FRAME_TIMEOUT_MS and the message is unchanged, so it`<br>96: `vi.advanceTimersByTime(FIRST_FRAME_TIMEOUT_MS - 1)` | P3 at 15 s after opening (clock starts with opening) | architect 09:01Z (clock with opening) |
| `src/components/browser/BrowserLiveView.videoHealth.test.tsx:119` | reports an exhausted recovery as a terminal, named failure with a Retry | 136: `expect(screen.getByTestId('browser-live-retry')).toBeInTheDocument()` | Retry opens a new connection attempt (picture and input), never a lone video restart | product owner 07:26Z (Retry starts both) |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:214` | native composition commits Unicode once and keeps candidate keys local | 227: `expect(mockSendInput.mock.calls.map(([input]) => input)).toEqual([{ kind: 'text', text: '日本é🙂', modifiers: 0, ` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:234` | native text insertion and paste preserve combining marks and newlines without physical paste duplication | 248: `{ kind: 'text', text: '🙂e\u0301', modifiers: 0, capture_id: 'capture-test', capture_generation: 1 },`<br>249: `{ kind: 'text', text: '日本\nمرحبا🙂', modifiers: 0, capture_id: 'capture-test', capture_generation: 1 },`<br>250: `{ kind: 'text', text: '後🙂', modifiers: 0, capture_id: 'capture-test', capture_generation: 1 },` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:254` | dead-key native text and idle insertion after pointer capture loss stay usable | 268: `{ kind: 'text', text: '🙂', modifiers: 0, capture_id: 'capture-test', capture_generation: 1 },`<br>269: `{ kind: 'text', text: 'é', modifiers: 0, capture_id: 'capture-test', capture_generation: 1 },` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:316` | native commit cannot survive %s | 325: `else wsCallbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'transitio`<br>325: `else wsCallbacksRef.current?.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'transitio` | input frame without capture_id / capture_generation<br>held buttons/keys stay held across picture changes | M3, ADR-081 correction, B1, early review 6 |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:331` | composition cancellation on true blur cannot commit late text or release driving on IME Escape | 358: `const identity = { capture_id: 'capture-test', capture_generation: 1 }` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:371` | allows Back while the current video frame is unavailable | 391: `const identity = { capture_id: 'capture-test', capture_generation: 1 }` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:402` | releases held keys and buttons over the surviving input peer when video fails | 402: `it('releases held keys and buttons over the surviving input peer when video fails', () => {`<br>412: `const identity = { capture_id: 'capture-test', capture_generation: 1 }` | held buttons/keys stay held across picture changes<br>input frame without capture_id / capture_generation | B1, early review 6, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:574` | mouse_down sends confirmed CSS pixels without server rescaling | 590: `{ kind: 'mouse_down', x: 10, y: 10, button: 'left', modifiers: 0, capture_width: 1280, capture_height: 720, ca` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:607` | video mode: wheel frames send confirmed CSS pixels | 626: `{ kind: 'wheel', x: 10, y: 10, delta_x: 0, delta_y: 120, modifiers: 0, capture_width: 1280, capture_height: 72` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:638` | video mode: a wheel burst coalesces into one frame with summed deltas | 683: `{ kind: 'wheel', x: 10, y: 10, modifiers: 0, delta_x: 0, delta_y: 100, capture_width: 1280, capture_height: 72`<br>684: `{ kind: 'wheel', ...secondPoint, delta_x: 0, delta_y: 1, capture_width: 1280, capture_height: 720, capture_id:` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:711` | video mode: a coalesced mouse_move preserves CSS coordinates computed before the video sink resized | 744: `{ kind: 'mouse_move', x: 10, y: 10, modifiers: 0, capture_width: 1280, capture_height: 720, capture_id: 'captu` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:982` | stops the stale session before restarting, and clears the "No video received" message | 982: `it('stops the stale session before restarting, and clears the "No video received" message', () => {`<br>995: `expect(screen.getByText(/No video received/i)).toBeInTheDocument()`<br>1006: `expect(screen.queryByText(/No video received/i)).not.toBeInTheDocument()`<br>1007: `expect(screen.getByText('Waiting for the first frame…')).toBeInTheDocument()`<br>1017: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'reco` | the text is gone; P1/P2/P3/P4 or nothing (log line)<br>input frame without capture_id / capture_generation | product owner 07:26Z texts, M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1029` | restarts for a replacement capture even before the old peer publishes a stream | 1034: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'reco` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1039` | cannot replace current health identity with an unknown old answer capture | 1045: `act(() => wsCallbacksRef.current!.onWebRTCAnswer({ type: 'browser_webrtc_answer', sdp: 'old-answer', offer_id:` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1050` | waits for a committed boundary before replacing a mismatched pending viewer | 1053: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'tran`<br>1055: `act(() => wsCallbacksRef.current!.onWebRTCAnswer({ type: 'browser_webrtc_answer', sdp: 'old-answer', offer_id:`<br>1053: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'tran` | input frame without capture_id / capture_generation<br>held buttons/keys stay held across picture changes | M3, ADR-081 correction, B1, early review 6 |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1062` | negotiates a fresh peer for the committed generation before allowing timestamp-free input | 1077: `expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a', mod` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1081` | requires a new fresh peer when a recovery changes the marker within the same generation | 1097: `expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a', mod` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1109` | keeps the satisfied fresh viewer for a later boundary its own RTP timestamps prove | 1120: `expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a', mod`<br>1128: `expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a', mod` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/BrowserLiveView.webrtcInputRouting.test.tsx:1133` | cannot authorize an old fallback peer when another generation commits during negotiation | 1139: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'tran`<br>1149: `expect(mockSendInput.mock.calls).toEqual([[{ kind: 'key_down', key: 'a', code: '', key_code: 0, text: 'a', mod`<br>1139: `act(() => wsCallbacksRef.current!.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'tran` | input frame without capture_id / capture_generation<br>held buttons/keys stay held across picture changes | M3, ADR-081 correction, B1, early review 6 |
| `src/components/browser/BrowserLiveView.webrtcSink.test.tsx:170` | shows the "waiting for first frame" overlay until the video decodes real dimensions, then clears it | 175: `expect(screen.getByText('Waiting for the first frame…')).toBeInTheDocument()` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/components/browser/browserFrameTestUtils.ts:0` | (file level / helper) | 46: `callbacks.onVideoHealth({ type: 'browser_video_health', session_id: 's1', state: 'recovered', capture_id: 'cap` | input frame without capture_id / capture_generation | M3, ADR-081 correction |
| `src/components/browser/dedicatedInputTestUtils.ts:0` | (file level / helper) | 15: `cancelAutomaticRecovery() {}` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:0` | (file level / helper) | 5: `function setup(onFailure?: () => boolean, automatic: { automaticRecoveryIdentity?: () => string / null; onAuto`<br>23: `const input = { kind: 'mouse_move' as const, x: 12, y: 24, modifiers: 0, capture_id: 'a'.repeat(64), capture_g` | no paused state; drop report -> P2, release, next input sent at once<br>input frame without capture_id / capture_generation | B7, B8, M3, ADR-081 correction |
| `src/lib/browserInputWebRTC.test.ts:232` | fails reliable backpressure without replay and retires the peer | 232: `it('fails reliable backpressure without replay and retires the peer', async () => {` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:287` | keeps hover pressure lossy while preserving reliable wheel and Unicode text exactly | 287: `it('keeps hover pressure lossy while preserving reliable wheel and Unicode text exactly', async () => {` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:312` | surfaces fatal state for the same peer even when a newer control overtook its notification | 316: `expect(s.machine.state).toBe('paused')` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:448` | sends versioned binary bytes on the actual reliable transport | 462: `describe('recoverable queue pressure', () => {` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:463` | preserves the healthy peer, drains control, and requires an explicit fresh resume | 468: `expect(s.machine.state).toBe('paused')`<br>469: `expect(s.changed).toHaveBeenLastCalledWith('paused', 'Browser fell behind. Input paused.')`<br>473: `s.machine.resume() // Resume is unavailable while release has not been acknowledged.`<br>475: `expect(s.machine.state).toBe('paused')`<br>478: `expect(s.machine.state).toBe('paused')`<br>479: `s.machine.resume()`<br>469: `expect(s.changed).toHaveBeenLastCalledWith('paused', 'Browser fell behind. Input paused.')` | no paused state; drop report -> P2, release, next input sent at once<br>the text is gone; P1/P2/P3/P4 or nothing (log line) | B7, B8, product owner 07:26Z texts |
| `src/lib/browserInputWebRTC.test.ts:488` | retains the backend cause at control %i after local closure without treating it as a control refusal | 492: `const server = { type: 'browser_input_state' as const, session_id: 'session', input_epoch: 1, offer_id: 1, con`<br>494: `expect(s.changed).toHaveBeenLastCalledWith('failed', 'Input connection closed. Retry input.')` | the text is gone; P1/P2/P3/P4 or nothing (log line) | product owner 07:26Z texts |
| `src/lib/browserInputWebRTC.test.ts:507` | uses full Retry when queue expiry arrives after the native channel has already closed | 517: `const pressureFailure = { type: 'browser_input_state' as const, session_id: 'session', input_epoch: 1, offer_i`<br>518: `const pressureAck = { type: 'browser_input_control_ack' as const, session_id: 'session', input_epoch: 1, contr` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:520` | automatically admits only fresh input after the exact safe pressure-release acknowledgment | 520: `it('automatically admits only fresh input after the exact safe pressure-release acknowledgment', async () => {`<br>522: `const s = setup(() => { s.machine.beginControl(); return true }, { automaticRecoveryIdentity: () => 'focused-c`<br>525: `s.machine.applyState(pressureFailure)`<br>526: `expect(s.machine.state).toBe('paused')`<br>528: `s.machine.applyControlAck({ ...pressureAck, control_epoch: 0 })`<br>529: `expect(s.machine.state).toBe('paused')`<br>530: `s.machine.applyControlAck(pressureAck)` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:541` | keeps pressure recovery manual when %s | 541: `it.each(['key held', 'button held', 'identity changed', 'eligibility lost', 'intervening input', 'additional c`<br>544: `const s = setup(() => { s.machine.beginControl(); return true }, { automaticRecoveryIdentity: () => identity, `<br>548: `s.machine.applyState(pressureFailure)`<br>553: `s.machine.applyControlAck({ ...pressureAck, control_epoch: scenario === 'additional control' ? 2 : 1 })`<br>554: `expect(s.machine.state).toBe('paused')` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |
| `src/lib/browserInputWebRTC.test.ts:559` | permits only one automatic pressure recovery per peer even when both pauses are eligible | 559: `it('permits only one automatic pressure recovery per peer even when both pauses are eligible', async () => {`<br>561: `const s = setup(() => { s.machine.beginControl(); return true }, { automaticRecoveryIdentity: () => 'focused-c`<br>563: `s.machine.applyState(pressureFailure); s.machine.applyControlAck(pressureAck)`<br>565: `s.machine.applyState({ ...pressureFailure, control_epoch: 1 })`<br>566: `s.machine.applyControlAck({ ...pressureAck, control_epoch: 2 })`<br>567: `expect(s.machine.state).toBe('paused')` | no paused state; drop report -> P2, release, next input sent at once | B7, B8 |


# Part C. The server (#2334, Team C, after #2306)

Owner: Team C, for the contract, the generated files and the server code. Starts after #2306 has landed and after the final review of this spec. Sources: the architect's decisions of 27 December 2026 (07:14Z check, 07:38Z on the seven review points, 07:40Z on the four reports, 08:01Z on the contract, 09:01Z on the review of the merged spec, 18:10Z on contract and server plan, 18:14Z on the old Go tests, 19:29Z and 20:06Z on the order of the reports) and the message table in Part B, section 3.

| # | Server change | Decided | Observable result |
|---|---|---|---|
| S1 | Input channel protocol `omnipus.input.v2`; the input frame carries no picture number | Q3, 07:14Z | Input never waits for or is refused because of a picture number |
| S2 | "Finished with up to X" (message M1): moves on for every ended input, also a refused one (reason to the log). When a running input is cut off with other inputs waiting, M1 goes up to that input first; M2 for the waiting inputs follows. With none waiting, use S4 | Early-review point 4, 07:38Z; 18:10Z | A refused input never makes the panel count a healthy connection as broken |
| S3 | "Inputs dropped" (message M2), sent in the cases listed in Part B, section 3. A full queue drops the waiting ones, and the input that no longer fitted counts as dropped too; the queue goes on and no longer fails the connection. If a waiting input reaches 3 s while the running one is younger, the waiting ones are dropped, the running one may finish, and then everything held is released. Waiting inputs are dropped at once, but the report is sent only after the running input has ended: first M1 for the running one, then M2 for the rest, at most 3 s later. An input that arrives in between waits normally. An input refused for too many at once is reported as dropped only after all earlier ones have ended, and before any M1 with a higher number; several refused in the meantime, with no accepted input between them, give one M2 with the highest number. (A refusal counts as a drop for too many at once or for an input that arrives after its round is over, per S11 and S12. The 3 s rule also drops waiting inputs.) The message says whether anything not yet started was lost; every held button and key is released | Q2, early-review point 4; architect check point 1; 18:10Z; 19:29Z; 20:06Z | Message P2 only when something not started was really lost |
| S4 | One limit of 3 s for a single input on the two input channels ("Back", reload and opening an address keep their own limits): what has not got through after 3 s ends. When a running input reaches its 3 s, everything waiting is dropped with it, at the same moment. M2 is sent once: with `lost_unstarted: true` if something was waiting (message P2), with `false` if only the running input was cut off (no message). Held buttons and keys are released. The next input the person makes starts normally. A started input is never repeated and never reported as not carried out | Early-review point 5, 07:38Z; 09:01Z; 18:10Z. The one 3 s rule replaces the exceptions for a matching release and for scroll steps that only served the old 1 s limit (18:14Z) | A hang of 2 s gets through; nothing waits longer than 3 s |
| S5 | A new picture does not cancel a running input. `capture_input_frame.go` has no user left and is removed in the same change | Early-review point 6; 18:10Z | A click during a page change is carried out |
| S6 | A refused new picture: the server asks again through the existing limited repeat for a stopped picture (`browser_video_health`), no second mechanism. While the capture is reconnecting, the server does not ask itself: the new connection asks for the picture that is due. After any other refusal the repeat starts at once. If a newer picture has taken the refused one's place, nothing is asked again. If the new page's picture fails before it can be requested (the page is not painted within 15 s, Chrome does not answer the check, or a new tab does not have its size yet), the server tries once more by itself, exactly once per page change; after that, Retry starts it again. It uses the existing means: no new loop and no new timer. P3 stays until then. Only the current try can fail the page change: a late failure of the first try does not count while the second is running. A real page change in between ends both tries. If more page events are waiting than the server can hold, it stops following the page and opens a page change that stays open; it does not start again by itself. When a video connection is started, the server prepares the picture for it and follows the page anew if it had given up. So a picture feed built after giving up, or built for the first time, never runs without the server following the page. This does not apply to two used-up tries. Events that say nothing about the main page (failed loads that are not documents, finished page changes of frames inside the page) are not queued. Retry attaches again; the server then follows the page anew if it had given up or if both tries were used up, also while a second viewer is attached. A second viewer does not disturb a healthy picture. The server writes the cause of every failure to its log and sends the page no text about it | Early-review point 3, 07:38Z; 18:10Z; 22:07Z; 22:09Z; 22:13Z; 22:19Z; 22:21Z | The old page's picture is never shown as live past 15 s; the panel shows P3 if the new picture does not come |
| S7 | A video offer the server throws away is reported with the existing `browser_webrtc_state`, reason `offer_superseded`, field `offer_id` (message M5) | 07:14Z | The panel starts again at once instead of waiting 30 s |
| S8 | An old page (protocol v1) gets the input state `failed` with the reason text P4 "The live browser was updated. Reload the page to use it again." (message M6) | Product owner 07:26Z | Never a silent failure after an update |
| S9 | Remove the reason `reliable input queue expired` from the input state (message M4). The server log keeps its line for an expired queue | 07:14Z; 18:14Z | No pause and no "take control again" after a drop |
| S10 | Repair for "Back" (`live_document_frame.go`). Proven cause: when Chrome takes a page back out of its memory (`BackForwardCacheRestore`), it reports the start with a new number but the end with the number from the first load, so the end looked like a late one of an older page change and was ignored. Such an end counts as a finished page change when its address is the one the history step went to; the picture is confirmed like after a followed link | Review of the merged spec, point 1; 09:01Z; 18:10Z | No dimming after 2 s, no P3, and the shown picture is confirmed as the picture of this page. A click also arrives, but proves nothing on its own. The server proves the cause (K16a), the panel proves the message (S4b) |
| S11 | Input around "Back", reload, opening an address, tab change and resize. The command and the inputs travel on different connections, so an input can arrive before its command. An input with any higher `control_epoch` of the same connection waits, under the 3 s rule, and runs after its own command; there is no separate limit, because the 3 s and the full queue already limit it. If its command does not come within 3 s, the input is dropped and reported (M2) with its own `control_epoch`; the connection stays open. Inputs run in the order they arrived on the ordered channel. If a command discards older waiting inputs, M2 is sent with the OLD `control_epoch`. An input that is dropped while the queue is held still counts in the numbering, so it never leaves a gap. A gap inside one `control_epoch` still fails the connection; an input on the ordered channel with a lower `control_epoch` is not carried out and is reported as dropped (M2) with its own `control_epoch`. Mere mouse movement on the other channel stays silent | 18:10Z, 18:14Z, 18:24Z, 18:25Z; lower `control_epoch` decided after the review of the test comparison | A click made right after "Back" is carried out (B/S4), and the connection stays up |
| S12 | An input on the ordered channel (click, key, text, scroll step, movement with a held button) refused by the limit on inputs per second counts as "too many at once": it is reported as dropped (M2), not as finished, after all earlier ones have ended and before any M1 with a higher number (S3) | 18:14Z; 20:06Z | The person is told that it was not carried out |
| S13 | M5 never names an offer that is already the live connection | 18:10Z | A working picture is never closed by a late report |
| S14 | A new picture that is always refused stays inside the existing limit for repeats and does not loop | 18:10Z | The repeats end; P3 shows |
| S15 | After a drop or a cut-off, everything held is released before a later input runs. If the release fails, no later input runs until it has worked. If it keeps failing, the connection fails as today | 18:10Z | Nothing stays held down and nothing is pressed again |
| S16 | An input that runs out of its 3 s on the current connection is reported (M1, M2). A late answer for a replaced connection or an earlier command is still not sent; M2 for an input that arrives too late (S11) is not such an answer | 18:14Z | No report is missing on a healthy connection, and none reaches the wrong one |
| S17 | Damaged counters or a gap in the numbering fail the connection, as today. A pointer input without position or picture size is refused alone, and "finished" moves on | 18:10Z, 18:14Z | One bad click never costs the connection |
| S18 | The answer to a command (`browser_input_control_ack`) says whether input works, not whether a picture came. After a tab command the server first gives the new tab the size of the panel and then measures it for its picture. A tab that already has this size keeps its window and waits for nothing. If that picture fails, the cause goes to the log and the server asks once more; the answer stays `ok`. A size command that the next command has overtaken is no failure either; the next tab gets its size. A tab command that did not work is still answered as failed. An address, "Back", reload and stop are carried out in the same way while the picture is still that of the tab that was left. That picture never decides where a click goes: each input names its tab, and one for a tab that is not in front is refused | 29 December 2026 | A click right after opening a tab arrives, also when the panel changed its size just before |
| S19 | Several chats in the shared tabs: each stays in the tab that it last opened, chose or used. An action that names no tab goes there, also when another tab is in front, and the person's view stays as it is. When that tab is gone, whoever closed it, the action is refused ("That tab is no longer open. List the tabs again."). When a person has put another tab in front, the agent is told once, and then goes on there. A chat that closes its own tab goes back to the one it was in before, if that is its own or a person's. A chat without a tab works in the tab in front if that is the person's. Otherwise `browser_navigate` opens one for it and says so, and every other action is refused with the list of open tabs ("You have no tab yet (open now: …). Nothing was done. Choose one with browser_switch_tab or open your own with browser_open_tab."). A page that opens a new tab takes only the chat that acted there with it. When several chats have acted there, it takes none, and the answer names the new tab | 29 December 2026 | Two chats that type at the same time each write into their own tab |

Server acceptance (added 27 December 2026; the numbers K1 to K16 are only for this table):

| # | Given | When | Then | Row |
|---|---|---|---|---|
| K1 | A click was sent, then a new picture starts | The click is carried out | It reaches the page once, with one ending | S1, S5 |
| K2 | Inputs 1 to 3 were sent; 2 is refused by the page | All three have ended | M1 reaches 3; the connection stays up | S2 |
| K3 | An input runs; two wait | The running one reaches 3 s | M1 up to the running one, then one M2 with `through_seq` 3 and `lost_unstarted: true` | S3, S4 |
| K4 | An input runs; nothing waits | It reaches 3 s | One M2 with `lost_unstarted: false` | S4 |
| K5 | A waiting input reaches 3 s; the running one is younger | The running one ends | The waiting one is not carried out; the running one is; then the release. The reports come in this order: M1 for the running one, then M2 for the waiting one | S3 |
| K6 | The queue is full | One more input arrives | After the running input has ended: M1 for it, then M2 with `through_seq` = that input; the next input runs; same connection | S3 |
| K7 | A button and a key are held; an input is dropped | The next input runs | Both are released before it; nothing was pressed again | S15 |
| K8 | As K7, but the release fails | The next input arrives | It does not run before a release has worked | S15 |
| K9a | "Back" was applied | A click of the new round arrives after it | The click runs; the connection stays up | S11 |
| K9b | "Back" has not arrived yet | The click of the new round arrives first, "Back" within 3 s | The click runs after "Back"; the next click runs too; the connection stays up | S11 |
| K9c | The command never comes | A click with a higher `control_epoch` waits 3 s | It is not carried out; M2 names its own `control_epoch`; the connection stays open and the next valid input runs | S11 |
| K9d | "Back" was pressed twice quickly | A click arrives before both commands, two rounds ahead | It runs once, after the second "Back" | S11 |
| K9e | A click is sent just before "Back" | "Back" arrives first, the click after it | The click is not carried out; M2 names the click's own, lower `control_epoch`; the connection stays up and the next click runs. A mere mouse movement in the same place is not reported | S11 |
| K10 | Two older inputs wait | "Back" discards them | M2 with the old `control_epoch` | S11 |
| K11 | More than 100 clicks or keys within one second | The limit refuses one | It is reported as dropped, never as finished: after all earlier ones have ended and before any M1 with a higher number. Several refused with no accepted input between them give one M2 with the highest number. Example: 5 refused, 6 and 7 accepted, 8 refused gives M2 for 5, then 6 and 7 run, then M2 for 8 | S3, S12 |
| K12 | An offer has become the live connection | The server throws away another offer | M5 names only the other one | S7, S13 |
| K13 | Every new picture is refused | Time passes | The number of repeats stays inside the existing limit | S6, S14 |
| K14 | A mouse press without a picture size, then a complete one | Both arrive | Only the first is refused; M1 reaches the second | S17 |
| K15 | Two entries in a row in the history have the same address; "Back" was pressed | The second "Back" comes before the first one's end | No picture is ever confirmed for a page other than the one shown; in the end the page change counts as finished and the picture of the page shown is confirmed | S10 |
| K16a | Real browser; a link was followed | "Back" to a page taken from memory | The page change counts as finished; a new picture is requested and shows; no message P3. A click also reaches the page shown | S10 |
| K16b | Real browser, after K16a | "Forward" to a page taken from memory | As K16a | S10 |
| K16c | Real browser; a link was followed | The page itself calls `history.back()` | As K16a | S10 |
| K16d | Real browser; a page answered with status 404, then a link was followed | "Back"; the page is really loaded again | As K16a | S10 |

Contract first: Team C writes the contract changes for M1 to M6 in `contracts/asyncapi.yaml` before the server code and regenerates the generated types. The contract was approved at 18:10Z. In M3 the picture number leaves the input frame; in M4 the reason `reliable input queue expired` goes. The `browser_input_state` message keeps the shape old pages know: no field is renamed or becomes required. The contract and the panel's change for it land together, because the removed fields break the panel's type check.

Timing goal on Linux: the 3 s first-picture goal needs S7 (an offer the server throws away costs about 32 s today; connection part, section 2, "What it can notice").


# Part D. ADR-081 amendment (word for word)

## Amendment, 27 December 2026 (#2334)

Decided by the product owner on 27 December 2026. Where it differs from older text in this record, this section applies.

**Input no longer depends on a picture number.**
Before: both input channels fed a "current-frame" guard, and input paused when the current picture was unsafe. A page change, "Back", a resize or a dropped picture could stop input for good.
Now: a click carries its position together with the size of the picture it was made on, and the server places it by that size. Two things decide whether input is accepted: who is driving, and whether the input connection is open. A click may be made on the last picture while the video reconnects.

**A busy browser doesn't pause input.**
Inputs that haven't started wait in order for at most 3 s; then they are dropped together, and every held button and key is released. A single input that has started is cut off after 3 s as well, and everything waiting at that moment is dropped with it. If something was waiting, the person is told once that the last clicks and keys were not carried out. A new picture does not cancel a running input. The next input works without a new connection. An input the browser had already started is never reported as lost, because it may still take effect. Dropped or uncertain clicks and text are never sent again.

**The input connection reconnects by itself,** with the same retry times as the picture. This replaces "must remain visibly unavailable with explicit recovery". If picture or input is not back 15 s after the first sign of trouble (the network reports a break, the picture feed stops, or input gets no answer), the person sees one message with one Retry button for both connections. While the view opens, and after Retry, the 15 s count from that start. Time in a hidden tab does not count. Anything that recovers sooner shows no message.

**The server answers on the ordered input channel** (protocol `omnipus.input.v2`): up to which input it is finished, also for refused ones, and whether waiting ones were dropped. An open page with the old protocol is told to reload.

**Unchanged:** two connections per viewer, one ordered channel and one for hover positions; no input through the WebSocket or the media connection; no fallback and no double sending; drag movement stays ordered with the buttons; scroll steps may be added up, never thrown away except by the 3 s rule, the limit on inputs per second, a full queue or a command such as "Back"; the input connection gives no additional rights.

**Catch:** while the picture is interrupted, the page may already look different from what the person sees. A click can then hit something else. This was accepted so that the view always reacts; the picture is dimmed once it has been missing for 2 s.
