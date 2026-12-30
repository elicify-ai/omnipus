"""Instrument only the private S9 Playwright copy; retain every original assertion."""
from pathlib import Path
import sys


def replace_once(source, old, new):
    if source.count(old) != 1:
        raise ValueError(f'not an exact source anchor: {old!r}')
    return source.replace(old, new, 1)


S9 = 'test("S9: measure old-sound tail and new-sound lead when opening and switching tabs"'
FIRST = '    await expect.poll(async () => (await trace.summary()).oldControl, { message: "S9 open: old A tone control" }).toBeGreaterThanOrEqual(3);'


def patch_spec(text):
    head, sep, rest = text.partition(S9)
    if not sep or text.count(S9) != 1:
        raise ValueError('missing or duplicate original S9')
    s9, sep, tail = rest.partition('\nasync function observeQuietReceiver')
    if not sep:
        raise ValueError('missing original S9 end boundary')
    s9 = replace_once(s9, '  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count());', '''  const owned: string[] = [];
  let openingB = false;
  try {
  await driveAgentToProbe(page, input, relDir, await assistantMessages(page).count());''')
    s9 = replace_once(s9, '  const { button: tabA } = await activeTab(panel);', '''  const { key: keyA, button: tabA } = await activeTab(panel);
  owned.push(keyA);''')
    s9 = replace_once(s9, '    await openAnotherTab(panel, tabA);', '''    openingB = true;
    const {key: keyB} = await openAnotherTab(panel, tabA);
    owned.push(keyB);''')
    s9 = replace_once(s9, FIRST, '''    try {
  ''' + FIRST + '''
    } catch (originalError) {
      // A timeout by itself is not evidence of silence. Reuse the already-running
      // meter; require decoded A, advancing receiver audio clock and a live track.
      try {
        const sample = await trace.summary();
        if (sample.oldPicture && sample.limitPicture && sample.limitWindows >= 30 &&
            sample.limitSpanMs >= 1000 && sample.limitTrackWindows === sample.limitWindows &&
            sample.limitQuietWindows === sample.limitWindows && sample.limitPeakRms < 0.00001 &&
            sample.oldControl === 0) {
          console.log(`LIMIT_EARLY ${JSON.stringify({epoch_ms: Date.now(), windows: sample.limitWindows,
            observed_ms: sample.limitSpanMs, peak_rms: sample.limitPeakRms})}`);
        }
      } catch { console.log('LIMIT_EARLY_UNAVAILABLE'); }
      throw originalError;
    }''')
    s9 = replace_once(s9, '    await tabA.click();', '''    console.log(`LIMIT_BEFORE_CLICK ${Date.now()}`);
    await tabA.click();''')
    s9 = replace_once(s9, '    expectSustainedSwitchTone(course);\n  });\n});', '''    expectSustainedSwitchTone(course);
  });
  } finally {
    if (process.env.RETURN_VERSION === 'C') {
      let closed = 0, failed = 0;
      for (const key of [...new Set(owned)].reverse()) {
        try {
          if (!key.startsWith('browser-tab-') || key.startsWith('browser-tab-close-')) throw Error('unrecognized tab handle');
          const close = panel.getByTestId(`browser-tab-close-${key.slice('browser-tab-'.length)}`);
          await close.click({timeout: 3000});
          await expect(panel.getByTestId(key)).toHaveCount(0, {timeout: 3000});
          closed++;
        } catch { failed++; }
      }
      // Keep the original assertion outcome. Report cleanup independently and
      // invalidate C evidence if an expected close was not verified.
      const expected = openingB ? 2 : 1;
      console.log(`LIMIT_CLEANUP ${JSON.stringify({owned: new Set(owned).size, expected, closed, failed})}`);
    }
  }
});''')
    text = head + S9 + s9 + sep + tail
    text = replace_once(text, '  quietWindows: number;', '''  quietWindows: number;
  limitPicture: boolean;
  limitWindows: number;
  limitTrackWindows: number;
  limitQuietWindows: number;
  limitPeakRms: number;
  limitSpanMs: number;''')
    return text


def patch_trace(text):
    text = replace_once(text, 'rms, hasTrack: Boolean(track) });', 'rms, hasTrack: Boolean(track), limitTrackLive: track?.readyState === "live" });')
    return replace_once(text, '    return {\n      newOnOld, newOnBlank,', '''    // Separate passive diagnostic fields: the original marked windows and
    // all existing assertion inputs are untouched.
    const limit = windows.filter(w => w.end > ac.currentTime - 1.5);
    return {
      limitPicture: frames.some(f => f.at > ac.currentTime - 1.5 && f.picture === oldHz),
      limitWindows: limit.length,
      limitTrackWindows: limit.filter(w => w.limitTrackLive).length,
      limitQuietWindows: limit.filter(w => !tone(w.old) && !tone(w.next)).length,
      limitPeakRms: peakRms(limit),
      limitSpanMs: spanMs(limit),
      newOnOld, newOnBlank,''')


def patch_transition(text):
    return replace_once(text, 'console.log(`RETURN_DIAG ${JSON.stringify(summarizeReturn(trace, oldHz, newHz, measureToneWindow))}`);',
                        'console.log(`RETURN_DIAG ${JSON.stringify({...summarizeReturn(trace, oldHz, newHz, measureToneWindow), epoch_ms: trace.clickEpochMs || null})}`);')


def main(tree):
    e2e = Path(tree) / 'tests/e2e'
    for path, transform in ((e2e / 'browser-live-video.spec.ts', patch_spec),
                            (e2e / 'fixtures/live-sound-trace.js', patch_trace),
                            (e2e / 'fixtures/live-sound-transition.ts', patch_transition)):
        path.write_text(transform(path.read_text()))
    print('RETURN_LIMIT_TEST_OVERLAY S9 receiver evidence and C-only tab-strip cleanup; original assertions retained')


if __name__ == '__main__':
    main(sys.argv[1])
