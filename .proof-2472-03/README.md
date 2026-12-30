# #2472 — second chat open with a retained browser HTTP cache

```bash
cd /workspace/wt-2334-s6-tests-20261228
NEW=315385c2ad6334eb094c2b81b4abfd51cf2682f4
heavy --github --list bash .proof-2472-03/start.sh cache "$NEW"
heavy --github bash .proof-2472-03/start.sh cache "$NEW"
```

Use the released upload branch for the public origin. Check the preview: upload only the new kit and the runner's workflow bookkeeping; exclude earlier kits and any private files or `docs/internal`. The script independently fetches the actual benchmark object by full SHA and excludes internal documents when exporting it. Uses the corrected `2310s` hosted timeout. The kit starts no paid models.

This mode measures **20 adjacent cold/return pairs, 40 openings**: short and longest chat, restored app and fresh link, five pairs per cell, normal CPU on the verified 80 ms added / 20 Mbit/s link. A fresh browser context starts each pair. A cold link uses its real link; a cold restored app discovers the actual workspace URL then clears HTTP cache and reloads as in v2. Both return visits leave for a blank page and navigate to the same entry URL in the **same tab and context** without clearing or disabling cache. They create a fresh document; they are neither sidebar navigation nor hard reload. Auth remains valid and service workers are disabled as in v2. Returning browser storage may also differ from first visit; don't attribute all of the elapsed-time difference to the HTTP cache. The build-runner-only `cache-smoke` uses one pair per cell, eight openings; not a full result.

`NETWORK2472` calibrates actual HTTP/active socket RTT and bidirectional transfer. `CACHE_CONTROL2472` proves the instrument distinguishes a real HTTP 200, HTTP 304 revalidation, and a response from HTTP cache; `HTTP2472` records these and whitelisted cache headers for the document and static assets only, without auth headers or bodies. Chrome's logical status after a 304 can be 200. `CACHE_PAIR2472` (checker output) counts matching **completed** scripts by actual status and cache, with byte totals; it reports product hits or misses, it does not demand hits. Assets with unfinished loads are separate from that total. The browser first proves newest text is visible, then accepts a trusted click into the message box.

Validate the saved hosted log with:

```bash
python3 -I /workspace/wt-2334-s6-tests-20261228/.proof-2472-03/check.py /absolute/path/to/saved.log cache "$NEW"
```
