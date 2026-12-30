# #2313 Part 1 — PR text and issue disposition

Base: `dbec1bfaf00899cda2df5d41e3399e7003d2d88f` (`release/v0.1.1`). Activity and focus changes through `9dee2ca9010b040aab78614c599f0dc89a1a8d63`. No live-view changes or unverified restart repair are included.

## Proposed PR title and description

**Reopen recent chat activity and restore keyboard focus when it closes**

When neither the Agents nor Commands pill is visible, a chat with eligible work still in **Recently finished** offers an **Open Activity** button below the message box. It opens the existing Activity panel. The five-minute window still applies to the Commands pill; the **Open Activity** button has no timer of its own.

If focus has not already moved elsewhere when the panel closes, it goes back to the original button when that button can take focus. If it cannot, focus can return to the same chat’s message box when it is available and enabled. Switching chats or losing access closes Activity without returning focus to the old chat. Stop, Stop All, approval behavior, and what work belongs to each chat are unchanged.

## Issue disposition

| Issue or behavior | Part 1 disposition | Check and limit |
|---|---|---|
| Idle entry and same-chat close focus | Implemented; final browser verification pending | Activity and cancellation suites passed 90/90 after the opener fix, including the resolving and failed-entry regressions. Earlier browser run `52645397977` passed all four focus cases on `1932cde7`; rerun on the release candidate. |
| #2313 | Partial; do not close | Delivers only the Activity entry and focus slice. |
| #1083 | Partial at most; do not close | Makes eligible retained work easier to reach. Helper row design, hierarchy and recovery work transferred to #2492. |
| #991 and #1460 | Not included | Steps and tool descriptions remain in #2313 Part 2. |
| #2093 | Not included | Plan Activity attribution transferred to #2492. |
| Restart verdict repair | Not included; defer to #2313 Part 2 | Run `52647913640` reproduced the stale verdict. The repair has no parent-readable patch or passing verification. |

The independent test and issue audit confirmed these classifications for `9d46154b61700b30780549339ea2298ce6b5e6ca`. The subsequent independent source recheck found the surviving-opener defect fixed in `9dee2ca9`; the actual model used for that recheck is unverified. No numbered issue is claimed fully closed. Four socket-dependent fixture cases could not start locally; the authorized runner is intended to exercise them. Browser coverage still does not directly establish that Escape leaves a running turn untouched, cross-chat or access-loss focus, or rapid reopen. Full CI and Chief Architect approval remain pending.
