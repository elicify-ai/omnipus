# Proof of the first-click repair

## Setup and start

Control **N** is `4bd8657a918bcc5f5601bbb0ace135e357e209a1`, from the checksum-verified published Linux build; **F** is `0c4427e2588a51455b86d1caa0bf95c9a639be69`, the Mac repair. Its patch and scoped digest are staged in `/workspace/scratch/lv-return-20261230/hosted-01/.proof-click-switch`. They contain only build-scope source changes, not Git history or the documentation outside that scope. No release arm or Chrome switch comparison is launched.

From a checkout containing both commits, use the existing scope list to export them (`FIX` is the full repair SHA):

```bash
N=4bd8657a918bcc5f5601bbb0ace135e357e209a1
stage=/workspace/scratch/lv-return-20261230/hosted-01
kit="$stage/.proof-click-switch"
mapfile -t scope < "$stage/.proof-return/scope.txt"
git diff --binary --full-index "$N" "$FIX" -- "${scope[@]}" | gzip -n > "$kit/$FIX.patch.gz"
printf '%s %s\n' "$FIX" "$(git ls-tree -r "$FIX" -- "${scope[@]}" | sha256sum | cut -d ' ' -f1)" > "$kit/$FIX.scope.sha256"
git -C "$stage" add -- "$kit/$FIX.patch.gz" "$kit/$FIX.scope.sha256"
```

Keep the stage unchanged during each upload. The operator starts these from `/workspace/scratch/lv-return-20261230/hosted-01`, using the relative script path:

```bash
/usr/local/bin/heavy --github --timeout 1980s bash .proof-click-switch/start.sh --repair "$FIX" 1
/usr/local/bin/heavy --github --timeout 1980s bash .proof-click-switch/start.sh --repair "$FIX" 2
```

Shard 1 plays the B fixture tone; shard 2 uses silent B. Each shard alternates four N4/F10 block pairs on one hosted Linux machine, then F10, five early presses and five double clicks. One stable double-click control in each arm per shard distinguishes transport limits from the switch path. N never rebuilds. F's sources are assembled and checked against the supplied tree digest before its hosted-only SPA and Go build. Both arms use a local scripted model; no paid calls. Raw traces stay on the runner.

Each trial preloads B and gives it one confirmed preparation click with input already open. That click starts B's tone for shard 1; the silent fixture has no audio context. The fixture records this exact baseline. For switch trials, return to A, verify its picture, select B again, then deliver only the measured gesture. Report B receipts relative to the preparation baseline. No Chrome flags change.

## What the proof must see

| Case | Expected from the repair brief |
|---|---|
| Core | One real viewer click immediately following the first decoded picture of B, with no delay, gate wait or retry. B sees exactly one trusted down/up/click, in order; A stays unchanged. |
| Early | One real press immediately after selecting B, while the viewer still shows A. B receives zero events, A stays unchanged, and the panel shows the repair's exact new-tab loss notice. No artificial frame delay. |
| Double | One real double gesture immediately following that first decoded picture. B sees exactly two ordered down/up/click sequences and one trusted `dblclick`; A stays unchanged. |
| Stable double control | One native double gesture on an already-confirmed B per version per shard; report two-click counts and actual `dblclick` separately. Two singles here do not waive a missing `dblclick` in the repaired switch row. |
| Old and repaired gate coverage | In each shard, demonstrate at least one old viewer press lost at the `new-tab-not-shown` gate (visible notice, no outbound press) and at least one repaired press received from that same blocked-at-press window. Missing either comparison leaves the repair proof open. |

A case that missed the picture window, has no reliable evidence of B's sound condition, lacks a complete four-second observation or cannot prove tab identity stays unjudged. A local send or a Chrome reply is not proof of page receipt. Rows print the actual picture-to-press and gate timings, bounded notice text, and stage evidence. B source playback is attested separately from whether the viewer received that tone. The fixture counter, recorder and final rollup have no-browser checks with planted wrong-tab, duplicate, misordered and missing-notice faults. The hosted runs are still required to prove the repair; other cancellation cases belong to the Mac tests.
