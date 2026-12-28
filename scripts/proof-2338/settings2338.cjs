// Read only the visible status card in a fresh authenticated browser context.
const { chromium } = require(process.env.PROOF_PLAYWRIGHT);

async function check(port, lane) {
  const active = 'The kernel sandbox is on.';
  const fallback = 'Kernel-level sandboxing is unavailable on this platform.';
  const origin = `http://127.0.0.1:${port}`;
  const browser = await chromium.launch({ timeout: 10000, ...(lane === 'C' ? {} : { channel: 'chrome' }) });
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(7500);
    await page.goto(`${origin}/#/login`);
    await page.locator('#login-username').pressSequentially(process.env.PROOF_USER);
    await page.locator('#login-password').pressSequentially(process.env.PROOF_PASSWORD);
    await page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await page.waitForURL(url => !url.hash.startsWith('#/login'));
    await page.goto(`${origin}/#/settings?tab=sandbox`);
    await page.getByRole('heading', { name: 'Sandbox & network', exact: true }).waitFor();
    const mode = page.getByRole('radio', { name: 'Sandbox mode: Enforce', exact: true });
    await mode.waitFor();
    if (!await mode.isChecked()) return false;

    const on = page.locator('p').filter({ hasText: /^The kernel sandbox is on\./ });
    const off = page.locator('p').filter({ hasText: /^Kernel-level sandboxing is unavailable on this platform\./ });
    const [expected, opposite, sentence] = lane === 'B' ? [off, on, fallback] : [on, off, active];
    await expected.waitFor({ state: 'visible' });
    if (await opposite.isVisible()) return false;
    const observed = (await expected.innerText()).trim().split('. ', 1)[0] + '.';
    if (observed !== sentence) return false;
    process.stdout.write(observed + '\n');
    return true;
  } finally {
    await browser.close();
  }
}

check(process.argv[2], process.argv[3]).then(ok => { process.exitCode = ok ? 0 : 1; },
  () => { process.exitCode = 1; });
