// Diagnostic only. The unchanged Playwright command supplies the gate verdict.
const fs = require('node:fs');
const path = require('node:path');
const [evidence, source, status] = process.argv.slice(2);
const log = fs.readFileSync(path.join(evidence, 'screenshot.log'), 'utf8')
  .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '');
const summary = log.split(/\r?\n/).filter((line) =>
  /Running \d+ tests? using|^\s*\d+ (?:passed|failed|skipped|did not run|interrupted)\b/.test(line));
for (const line of summary) console.log(line.trim());
if (status === '0' && !summary.some((line) => /^\s*[1-9]\d* passed\b/.test(line))) process.exitCode = 1;

const artifactRoot = path.join(evidence, 'test-results', 'design-system-browser-artifacts');
const diffFiles = fs.existsSync(artifactRoot)
  ? fs.readdirSync(artifactRoot, { recursive: true }).filter((name) => name.endsWith('-diff.png')).sort()
  : [];
if (diffFiles.length) {
  const { PNG } = require(require.resolve('pngjs', { paths: [source] }));
  for (const relative of diffFiles) {
    const file = path.join(artifactRoot, relative);
    // Playwright's PNG comparator marks counted differences pure red;
    // antialias-only points are yellow and the unchanged background is gray.
    const { data } = PNG.sync.read(fs.readFileSync(file));
    let changed = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i] === 255 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 255) changed++;
    }
    console.log(`DIFF ${relative}: ${changed} pixels; ${path.relative(evidence, file)}`);
  }
} else {
  console.log('No CI screenshot-diff PNG emitted (not a pixel-by-pixel claim for passes within tolerance).');
  if (/pixels \(ratio [^\n]+are different|Expected an image \d+px by \d+px, received/.test(log)) process.exitCode = 1;
}
