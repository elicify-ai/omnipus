# Sound fault proof

The unchanged tests must catch real 440 Hz after departure and real 880 Hz before departure. The order fixes 100/150 ms, 20 ms packet cadence, a strict over-70 ms browser result, 3 clean repetitions and 3 repetitions per plant/duration in both scenarios. Opus RTP uses a 48 kHz clock, so a 20 ms frame advances by 960 ticks.

Use continuous, independently generated Opus fixture tones. The scratch relay writes to the original viewer's shared audio track, even after the ingest token retires. Arm only departures from fixture A after the viewer is attached. For old sound, time successful synthetic writes against the first successful whole picture of the new target. For early sound, hold the new target's first video packet outside the writer lock until the audio has lasted N ms. Stop/fail closed on incomplete packet or picture evidence. Never treat a relay clock as Chrome's picture or speaker clock.

| Case | Expected independent observation |
|---|---|
| Old 100 / 150 | Real RTP payload, sequence +1, timestamp +960, successful paced tail to N after the new relay picture; browser red only on old-tone time over 70 ms. |
| Early 100 / 150 | Same RTP invariants, first audio leads the first released picture by N, backed by consecutive writes spanning N with frame coverage. Switch fails on new-tone time over 70 ms. New-tab fails on B over A, not on normal B audio over B's white frame. |
| No picture, no writer, broken sequence/short receipt | No proof verdict, even if the browser reports a failure. |
| Clean | Both browser subtests pass with controls. Early sound ahead of blue can be nonzero in new-tab; B over A must remain zero. |

Before Chrome, run a small Go test using the real shared audio track and connected Pion receiver, with the original feed retired and controlled picture completion. Observe RTP headers/payloads at the receiving edge independently of the plant summary. The synthetic codec fixture must decode as the two intended tones. Chrome remains the only independent check of actual picture/audio presentation. No paid calls, authentication or product change.
