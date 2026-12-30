# #2472 — same-machine chat opening and slow link

Run from the authorized upload branch in `/workspace/wt-2334-s6-tests-20261228`, with origin `https://github.com/elicify-ai/omnipus.git`. Before each launch, add `--list` after `--github` and verify the upload contains only `.proof-2472-02`, not `.proof-2472-01`, internal docs, or any private material. The worktree owner controls authorization and upload selection. The kit changes neither. An upload SHA is logged separately; each full benchmark pin is independently fetched from the official repository, compared with `FETCH_HEAD`, and exported without `docs/internal` into a fresh build directory.

```bash
cd /workspace/wt-2334-s6-tests-20261228
OLD=0f08c1b993f142c83073a7b780cd2bd06260c8eb
NEW=315385c2ad6334eb094c2b81b4abfd51cf2682f4

# Matched source comparisons: 60 openings each. Run one job per CPU setting.
heavy --github bash .proof-2472-02/start.sh pair 1 "$OLD" "$NEW"
heavy --github bash .proof-2472-02/start.sh pair 4 "$OLD" "$NEW"

# 80 ms added round trip, 20 Mbit/s each direction, normal CPU: 30 openings.
heavy --github bash .proof-2472-02/start.sh slow "$NEW"

# Full before matrix: 75 openings each; these two jobs are not the paired proof.
heavy --github bash .proof-2472-02/start.sh matrix 1 "$OLD"
heavy --github bash .proof-2472-02/start.sh matrix 4 "$OLD"
```

A hosted script cuts off within 39 minutes (38m30s plus 20s termination grace). A timed-out or incomplete job is not a full measurement. Each pair uses one machine and one browser, separate source builds and fixture homes, and exactly the same invented chat shapes; each matched case is adjacent, before→after on odd repetitions and after→before on even ones. Use the paired rows for any claimed source improvement. Do not compare two different job hosts as a controlled CPU or network effect. The build-runner-only `smoke OLD NEW` has no extra clock limit and runs 24 paired normal-CPU rows and six slow-link rows. Do not use smoke rows for the final matrix.

Effective network settings are checked, not assumed. With the actual headed Chrome, the kit compares a direct loopback control with Chromium's throttle using both HTTP and already-open WebSocket echo round trips, plus 1 MiB transfers in each direction. If the browser does not deliver both dimensions, a scratch-only TCP link adds 40 ms propagation per direction and shares a 2.5 MB/s byte clock in each direction across sockets. This forwards the real product HTTP and WebSocket traffic, without changing the product or stacking the browser throttle. `NETWORK2472` includes raw samples; `NETWORK2472_SELECTED` names the method. Slow rows also require bidirectional product WebSocket traffic. The model endpoint is synthetic and loopback-only.

Check a saved log with `python3 -I /workspace/wt-2334-s6-tests-20261228/.proof-2472-02/check.py LOG MODE [CPU] PIN [PIN]`, substituting the log path and the same arguments passed to `start.sh`. Use `legacy 1 PIN` or `legacy 4 PIN` for an earlier hosted log. The checker requires a raw `exit=0` or `EXIT 0`, exact compile and opening pins, full case count and order, conserving wall-clock splits, all chunks and (for slow mode) measured link proof. It prints per-chat, per-route medians; join `HTTP2472` and `WS2472` to `OPEN2472` by `key`. Traces include paths, times, sizes and frame types, never headers with credentials, auth cookies or message bodies.

- **Restored app:** fresh document at the real chat URL and cleared browser HTTP cache; **link:** fresh browser context with auth cookie only; neither implies cold server files. **Sidebar:** real pointer-down in a warm document after both chats have opened. Only the three extra `matrix` chats use sidebar search; search setup is not timed.
- **Readable:** the expected last text is hit-testable in the viewport over two frames. **Usable:** a subsequent trusted click focuses the real textbox. This includes test dispatch time and is an upper bound on when the input first could have worked.
- **Attribution:** splits partition wall time, not dependency or CPU time. Server fields end at handler first write, not receipt in Chrome. `notAttributed` is retained; the browser can paint from the socket. `DIAG2472` holds the first active workspace list or first later chat-list page once per level, outside the measurements, subject to time budget. A single completed hold pair is directional only; a missing intercept is OPEN.
