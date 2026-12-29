from pathlib import Path
import sys

job, run, source = map(Path, sys.argv[1:])


def change(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f'expected exactly one anchor: {old}')
    return text.replace(old, new)


config = (job / 'base-config.mjs').read_text()
config = change(config, '**/browser-live-video.spec.ts', '**/browser-silent-tab-diagnostic.spec.ts')
config = change(config, "trace: 'retain-on-failure'", "trace: 'off'")
(run / 'round6-e2e.config.mjs').write_text(config)
setup = (job / 'base-setup.mjs').read_text()
setup = "import { startFixtureProxy } from './fixture-proxy.mjs';\n" + setup
setup = change(setup, 'const model = await provider();', '''const model = await provider();
  const proxy = await startFixtureProxy(Number(env.LV_INTERNAL_PORT), Number(baseURL.port), path.join(env.LV_RUN, 'source.jsonl'));''')
setup = change(setup, 'port: Number(baseURL.port)', 'port: Number(env.LV_INTERNAL_PORT)')
setup = change(setup, "OMNIPUS_BEARER_TOKEN: ''", "OMNIPUS_BEARER_TOKEN: '', ...Object.fromEntries(Object.entries(env).filter(([name]) => name === 'LV_DIAG_FILE' || name === 'LV_DIAG_HOLD_FILE'))" )
setup = change(setup, 'await model.close();', 'try { await proxy(); } finally { await model.close(); }')
setup = change(setup, 'complete !== 4', 'complete !== 1')
setup = change(setup, '${complete}/4', '${complete}/1')
(run / 'round6-e2e-setup.mjs').write_text(setup)
(run / 'fixture-proxy.mjs').write_text((job / 'fixture-proxy.mjs').read_text())
spec = source / 'tests/e2e/browser-silent-tab-diagnostic.spec.ts'
with spec.open('x') as out:
    out.write((job / 'driver-base.ts').read_text())
    out.write((job / 'warmup-helpers.ts').read_text())
    out.write((job / 'proof-controls.ts').read_text())
    out.write((job / 'campaign-tail.ts').read_text())
