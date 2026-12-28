// Read only the visible status card in a fresh authenticated browser context.
async function check(port, lane) {
  const active = 'The kernel sandbox is on.';
  const fallback = 'Kernel-level sandboxing is unavailable on this platform.';
  const origin = `http://127.0.0.1:${port}`;
  let step = 'sign-in';
  try {
    const { chromium } = require(process.env.PROOF_PLAYWRIGHT);
    const browser = await chromium.launch({ timeout: 10000, ...(lane === 'C' ? {} : { channel: 'chrome' }) });
    try {
      const page = await browser.newPage();
      page.setDefaultTimeout(20000);
      await page.goto(`${origin}/#/login`);
      await page.locator('#login-username').pressSequentially(process.env.PROOF_USER);
      await page.locator('#login-password').pressSequentially(process.env.PROOF_PASSWORD);
      await page.getByRole('button', { name: 'Sign in', exact: true }).click();
      await page.waitForURL(url => !url.hash.startsWith('#/login'));
      // The address changes before the app has left the sign-in page; going on
      // too early is undone by the app's own step to the start page.
      await page.locator('#login-password').waitFor({ state: 'detached' });
      await page.waitForLoadState('networkidle', { timeout: 5000 }).catch(() => {});
      step = 'page';
      await page.goto(`${origin}/#/settings?tab=sandbox`);
      await page.getByRole('heading', { name: 'Sandbox & network', exact: true }).waitFor();
      step = 'mode';
      const mode = page.getByRole('radio', { name: 'Sandbox mode: Enforce', exact: true });
      await mode.waitFor();
      if (!await mode.isChecked()) return { step };

      const on = page.locator('p').filter({ hasText: /^The kernel sandbox is on\./ });
      const off = page.locator('p').filter({ hasText: /^Kernel-level sandboxing is unavailable on this platform\./ });
      const [expected, opposite, sentence] = lane === 'B' ? [off, on, fallback] : [on, off, active];
      step = 'sentence';
      await expected.waitFor({ state: 'visible' });
      step = 'opposite';
      if (await opposite.isVisible()) return { step };
      step = 'sentence';
      const observed = (await expected.innerText()).trim().split('. ', 1)[0] + '.';
      return observed === sentence ? { sentence } : { step };
    } finally {
      await browser.close();
    }
  } catch {
    return { step };
  }
}

check(process.argv[2], process.argv[3]).then(({ step, sentence }) => {
  process.stdout.write(`${step ? `step=${step}` : sentence}\n`);
  process.exitCode = step ? 1 : 0;
});
