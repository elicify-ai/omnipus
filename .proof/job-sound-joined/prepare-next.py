"""Assemble test-only Playwright fixtures; no production edit."""
from pathlib import Path
import sys

job, run, source = map(Path, sys.argv[1:])


def change(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f'expected exactly one anchor: {old}')
    return text.replace(old, new)


def read(name):
    return (job / name).read_text()


config = change(read('base-config.mjs'), '**/browser-live-video.spec.ts', '**/browser-next-proof.spec.ts')
config = change(config, "trace: 'retain-on-failure'", "trace: 'off'")
setup = "import { startFixtureProxy } from './fixture-proxy.mjs';\n" + read('base-setup.mjs')
setup = change(setup, 'const model = await provider();', '''const model = await provider();
  const proxy = await startFixtureProxy(Number(env.LV_INTERNAL_PORT), Number(baseURL.port), path.join(env.LV_RUN, 'source.jsonl'));''')
setup = change(setup, 'port: Number(baseURL.port)', 'port: Number(env.LV_INTERNAL_PORT)')
setup = change(setup, "OMNIPUS_BEARER_TOKEN: ''", "OMNIPUS_BEARER_TOKEN: '', OMNIPUS_LOG_LEVEL: 'debug', ...(env.LV_DIAG_FILE ? {LV_DIAG_FILE:env.LV_DIAG_FILE} : {})")
setup = change(setup, 'await model.close();', 'try { await proxy(); } finally { await model.close(); }')
setup = change(setup, 'complete !== 4', 'complete !== 1')
setup = change(setup, '${complete}/4', '${complete}/1')
for name, text in [('round6-e2e.config.mjs', config), ('round6-e2e-setup.mjs', setup), ('fixture-proxy.mjs', read('fixture-proxy.mjs'))]:
    with (run / name).open('x') as out:
        out.write(text)

sound = read('sound-base.ts').split("test('LV silent-tab diagnostic campaign'", 1)[1]
sound = "test('LV next candidate short sound comparison'" + sound
sound = change(sound, 'const tone=479+11*(++hzSerial); // Nonoverlapping ±3 Hz windows across three full batches.',
               'const tone=800+37*(++hzSerial); // Distinct fixture tones; the 0.5% band exceeds the old ±3 Hz band.')
sound = change(sound, "let end=Date.now(),firstPicture:number|null=null,firstSource:number|null=null,oldEnd:number|null=null,firstClean:number|null=null;",
               "let end=Date.now(),firstPicture:number|null=null,targetPixels:number|null=null,firstSource:number|null=null,oldEnd:number|null=null,firstClean:number|null=null,corrected:number|null=null;")
sound = change(sound, 'const grace=Math.max(t,firstSource??t,firstPicture??t);', '''targetPixels=rows.find(r=>r.epochMs>=t&&r.station==='picture'&&r.picture===targetPicture)?.epochMs??null;
      corrected=firstSource===null||targetPixels===null?null:correctedTone(windows,newHz,Math.max(t,firstSource,oldEnd??t),700,
        [...usedTones].filter(hz=>hz!==newHz));
      const grace=Math.max(t,firstSource??t,firstPicture??t);''')
sound = change(sound, 'sourceSoundMs:rel(firstSource),newCleanMs:rel(firstClean),newFirstMatchingMs:',
               'sourceSoundMs:rel(firstSource),targetPixelsMs:rel(targetPixels),newCleanMs:rel(firstClean),correctedCleanMs:rel(corrected),newFirstMatchingMs:')
sound = change(sound, '    saveLV(row);\n    return row;', '''    saveLV(row);
    // Directly replayable windows in private scratch; no waveform or credentials.
    saveLV({station:'sound-windows',id:n,epochMs:t,windows});
    return row;''')
with (source / 'tests/e2e/browser-next-proof.spec.ts').open('x') as out:
    for component in (read('driver-base.ts'),read('warmup-helpers.ts'),read('next-click.ts'),read('sound-oracle.ts'),sound):
        out.write(component+'\n')
