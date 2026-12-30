"""Add observation only to the exact Mac test helper, not the spec or either application."""
from pathlib import Path
import shutil
import sys

kit, tree = map(Path, sys.argv[1:])
fixtures = tree / 'tests/e2e/fixtures'
path = fixtures / 'live-sound-transition.ts'
spec = fixtures.parent / 'browser-live-video.spec.ts'
for marker in ('S8 return', 'S9 switch', 'new row return'):
    if spec.read_text().count(f"await observe('{marker}')") != 1:
        raise SystemExit(f'cannot identify exact Mac return checkpoint: {marker}')
source = path.read_text()


def insert(old, new):
    global source
    if source.count(old) != 1:
        raise SystemExit(f'cannot verify Mac helper anchor: {old!r}')
    source = source.replace(old, new)


insert("import { sampleMachineLoad, soundDiagnostics } from './live-sound-stats';",
       "import { sampleMachineLoad, soundDiagnostics } from './live-sound-stats';\nimport { summarizeReturn } from './return-diagnostic.mjs';")
insert('  sourceOnset(): number | undefined; complete(seconds: number): boolean; finish(): Observation };',
       '''  sourceOnset(): number | undefined; complete(seconds: number): boolean; finish(): Observation;
  diagnosticSnapshot(): Partial<Observation> & {oldAfterClickAt?:number; oldFramesAfterClick:number} };''')
insert('    const present = () => {\n      if (clickAt !== undefined && (pictureAt === undefined || (open && sourceAt === undefined)) && samplePicture() === newHz) {',
       '''    let oldAfterClickAt: number | undefined, oldFramesAfterClick = 0;
    const present = () => {
      const picture = clickAt !== undefined && (pictureAt === undefined || (open && sourceAt === undefined)) ? samplePicture() : undefined;
      if (pictureAt === undefined && picture === oldHz) { oldAfterClickAt = context.currentTime; oldFramesAfterClick++; }
      if (picture === newHz) {''')
insert('      finish: () => {',
       '''      diagnosticSnapshot: () => ({ clickAt, pictureAt, clickEpochMs, pictureEpochMs, oldAfterClickAt, oldFramesAfterClick,
        sampleRate: context.sampleRate, windows }),
      finish: () => {''')
insert('    await waitFor(seconds);\n    const extendedSilence =',
       '''    const reportReturn = !control && !open && ['S8 return','S9 switch','new row return'].includes(label);
    const emitReturn = (trace: Parameters<typeof summarizeReturn>[0]) => {
      console.log(`RETURN_DIAG ${JSON.stringify(summarizeReturn(trace, oldHz, newHz, measureToneWindow))}`);
    };
    try { await waitFor(seconds); }
    catch (error) {
      if (reportReturn) {
        try {
          const trace = await video.evaluate(el => {
            const snap = (el as AudioProbeElement).liveSoundObserver?.diagnosticSnapshot();
            return snap ? { ...snap, windows: snap.windows?.map(w => ({ ...w, samples: Array.from(w.samples) })) } : null;
          }, undefined, {timeout: 2000});
          if (trace) emitReturn(trace);
        } catch { console.log('RETURN_DIAG {"class":"unjudged","switched":null,"reason":"receiver snapshot unavailable after the original timeout"}'); }
      }
      throw error;
    }
    const extendedSilence =''')
insert('    const ms = (seconds: number) => 1_000 * seconds;',
       '''    if (reportReturn) emitReturn(data);
    const ms = (seconds: number) => 1_000 * seconds;''')
path.write_text(source)
shutil.copyfile(kit / 'diagnostic.mjs', fixtures / 'return-diagnostic.mjs')
print('RETURN_TEST_OVERLAY N Playwright assertions and worklet unchanged; receiver snapshot only')
