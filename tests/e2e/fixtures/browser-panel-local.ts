import { once } from 'node:events';
import { createServer } from 'node:http';
import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { type Cookie, type Page } from '@playwright/test';
import { test as base } from './console-errors';
import { loginAs } from './login';
import { restoreAdminSession as restoreSharedAdminSession } from './admin-api';
import { DEFAULT_OMNIPUS_BINARY, getFreePort, onboardAdmin, startGateway, type GatewayHandle } from '../setup';

// #1142, CA ruling 2026-12-06 07:44Z (message 1579040221566341192):
// exact 127.0.0.1 only in a throwaway gateway; assert its recorded fixture port.
// This is an HTTP content boundary, not a mock of the product browser or video.
export interface BrowserPanelSite {
  origin: string;
  port: number;
  addressPattern(path: string): RegExp;
  stop(): Promise<void>;
}

const style = `body{margin:0;background:#f8f8f8;color:#161616;font:20px/1.5 sans-serif}
main{max-width:640px;margin:40px auto;padding:24px}a{display:inline-block;padding:12px}
label{display:block;margin-top:24px}input{display:block;box-sizing:border-box;width:280px;
height:44px;background:white;color:black;border:2px solid #444;font:24px sans-serif}
button,select{font:20px sans-serif;margin-top:20px;padding:8px}`;

function documentPage(title: string, body: string): string {
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title>
<style>${style}</style></head><body>${body}</body></html>`;
}

/** Original paths/selectors from UAT plan §3.4; no animation can fake scrolling. */
async function startSite(): Promise<BrowserPanelSite> {
  const bands = Array.from({ length: 60 }, (_, i) =>
    `<section style="height:347px;box-sizing:border-box;padding:32px;background:${['#fff', '#a8c8ed', '#e3b77b'][i % 3]}">
<h2>Scroll section ${i + 1}</h2><p>Local browser-panel fixture — section ${i + 1} of 60.</p></section>`,
  ).join('');
  const pages: Record<string, string> = {
    '/': documentPage('Browser panel examples', '<main><h1>Browser panel examples</h1><p>Test-owned pages; no external requests.</p><a href="/dropdown">Dropdown</a><br><a href="/login">Form Authentication</a><br><a href="/large">Large page</a></main>'),
    '/large': documentPage('Large page', bands),
    '/dropdown': documentPage('Dropdown', '<main><h1>Dropdown</h1><label for="dropdown">Choose an option</label><select id="dropdown"><option value="" disabled selected>Please select an option</option><option value="1">Option 1</option><option value="2">Option 2</option></select></main>'),
    '/login': documentPage('Login Page', '<main><h1>Login Page</h1><p>Public dummy credentials: username <strong>tomsmith</strong>, password <strong>SuperSecretPassword!</strong>. This form holds no data and affects only this test page.</p><form action="/login" method="get"><label for="username">Username</label><input id="username" name="username" type="text" autocomplete="off"><label for="password">Password</label><input id="password" name="password" type="password" autocomplete="off"><button type="submit">Login</button></form></main>'),
  };
  const server = createServer((req, res) => {
    const pathname = new URL(req.url ?? '/', 'http://127.0.0.1').pathname;
    res.setHeader('Cache-Control', 'no-store');
    res.setHeader('Content-Type', 'text/html; charset=utf-8');
    res.writeHead(pages[pathname] ? 200 : 404);
    res.end(pages[pathname] ?? 'Fixture path not found');
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('BLOCKED: #1142 fixture has no assigned TCP port');
  const origin = `http://127.0.0.1:${address.port}`;
  console.log(`[UAT1142] fixture listening origin=${origin} port=${address.port}`);
  return {
    origin,
    port: address.port,
    addressPattern: (pathname) => {
      // Both anchors matter: a suffix-only match accepts a different host/port.
      const escaped = origin.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      return new RegExp(`^${escaped}${pathname === '/' ? '/?' : pathname === '/large' ? '/large/?' : pathname}$`);
    },
    stop: async () => {
      if (!server.listening) return;
      await new Promise<void>((resolve, reject) => {
        server.close((err) => err ? reject(err) : resolve());
        server.closeAllConnections();
      });
      console.log(`[UAT1142] fixture stopped origin=${origin} listening=${server.listening}`);
    },
  };
}

function provisionedChrome(binary: string): string {
  const explicit = process.env.OMNIPUS_TOOLS_BROWSER_EXEC_PATH;
  if (explicit && existsSync(explicit)) return explicit;
  if (!process.env.OMNIPUS_HOME) throw new Error('BLOCKED: #1142 requires a test OMNIPUS_HOME for browser provisioning');
  const output = execFileSync(binary, ['browser', 'provision'], { encoding: 'utf8' });
  const chrome = /^exec_path=(.+)$/m.exec(output)?.[1]?.trim();
  if (!chrome || !existsSync(chrome)) throw new Error('BLOCKED: #1142 managed browser was not provisioned');
  return chrome;
}

const privateCookies = new WeakMap<Page, Cookie[]>();

/** Never copy a host-scoped shared-gateway cookie into a private gateway. */
export async function restoreBrowserPanelSession(page: Page): Promise<string> {
  const cookies = privateCookies.get(page);
  if (!cookies) return restoreSharedAdminSession(page); // Unchanged UAT-C0/UAT-16.
  const session = cookies.find((cookie) => cookie.name === 'omnipus-session');
  if (!session) throw new Error('BLOCKED: #1142 private gateway has no real session cookie');
  await page.context().addCookies(cookies);
  return session.value;
}

export const localBrowserTest = base.extend<object, {
  localSite: BrowserPanelSite;
  localGateway: GatewayHandle;
}>({
  localSite: [async ({ browserName }, use) => {
    console.log(`[UAT1142] viewer browser=${browserName}`);
    const site = await startSite();
    try { await use(site); } finally { await site.stop(); }
  }, { scope: 'worker' }],
  localGateway: [async ({ localSite }, use) => {
    const binary = process.env.OMNIPUS_BINARY ?? DEFAULT_OMNIPUS_BINARY;
    const gateway = await startGateway({
      port: await getFreePort(), binary, skipOnboarding: true,
      fixtureConfig: {
        gateway: { host: '127.0.0.1' },
        sandbox: { audit_log: true, ssrf: { enabled: true, allow_internal: ['127.0.0.1'] } },
        tools: { browser: { enabled: true, headless: true, exec_path: provisionedChrome(binary) } },
      },
    });
    console.log(`[UAT1142] private gateway ready baseURL=${gateway.baseURL} home=${gateway.homeDir} fixturePort=${localSite.port}`);
    try {
      await onboardAdmin(gateway.baseURL, gateway.adminUsername, gateway.adminPassword);
      // Negative-control ONLY: stop the HTTP server, never the gateway, and
      // execute the very same cases/assertions. No synthesized successful page.
      if (process.env.UAT1142_STOP_FIXTURE === '1') {
        await localSite.stop();
        let refused = false;
        try {
          await fetch(localSite.origin);
        } catch (error) {
          if ((error as Error & { cause?: { code?: string } }).cause?.code !== 'ECONNREFUSED') throw error;
          refused = true;
        }
        if (!refused) throw new Error('BLOCKED: stopped #1142 fixture still accepts HTTP connections');
        console.log(`[UAT1142] stopped fixture probe=ECONNREFUSED port=${localSite.port}`);
        const health = await fetch(`${gateway.baseURL}/health`);
        if (!health.ok()) throw new Error(`BLOCKED: negative-control gateway health ${health.status}`);
        console.log(`[UAT1142] negative control: fixture stopped; gateway health=${health.status}`);
      }
      await use(gateway);
      // Assert health before finally: shutdown must not mask a test/setup failure
      // with its own exception (run-1 no-unsafe-finally); keep cleanup unconditional.
      const health = await fetch(`${gateway.baseURL}/health`);
      console.log(`[UAT1142] gateway health before owned shutdown=${health.status}; preserved home=${gateway.homeDir}`);
      if (!health.ok()) throw new Error(`BLOCKED: private gateway stopped before fixture control finished (${health.status})`);
    } finally {
      if (gateway.process.exitCode === null) {
        const exited = once(gateway.process, 'exit');
        gateway.process.kill('SIGTERM');
        await exited;
      }
      // Deliberately NOT stopGateway(): it deletes the home, forbidden here.
    }
  }, { scope: 'worker', timeout: 120_000 }],
  baseURL: async ({ localGateway }, use) => { await use(localGateway.baseURL); },
  storageState: { cookies: [], origins: [] },
  page: async ({ page, localGateway }, use, testInfo) => {
    await loginAs(page, localGateway.adminUsername, localGateway.adminPassword);
    const cookies = await page.context().cookies();
    if (!cookies.some((cookie) => cookie.name === 'omnipus-session')) throw new Error('BLOCKED: #1142 private login issued no session');
    privateCookies.set(page, cookies);
    await testInfo.attach('private-gateway', {
      body: `baseURL=${localGateway.baseURL}\nhome=${localGateway.homeDir}\n`, contentType: 'text/plain',
    });
    await use(page);
  },
});
