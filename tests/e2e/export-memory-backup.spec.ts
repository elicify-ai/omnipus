// #1094 row 11 (FR-8, FR-10, FR-14): real browser download and upload on
// different Omnipus installations, with exact restored private/shared notes.
// The only external stub is the provider's onboarding edge. No model turn,
// package route, browser request or restore response is intercepted.
import { mkdir, readdir, readFile, stat, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { expect, test, type BrowserContext, type Page, type Response } from '@playwright/test';
import { Agent, PackageExportPlanRequest, PackageImportResult, Workspace } from '../../src/lib/api/generated/schemas';
import type { AgentCreateRequestMain, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
import { startExportMemoryGateway } from './fixtures/export-memory-gateway';
import { startScriptedReplyProvider } from './fixtures/scripted-reply-provider';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';

type Gateway = Awaited<ReturnType<typeof startExportMemoryGateway>>;
const WRITER = 'Cedarwatch Writer';
const WORKSPACE = 'Cedarwatch Observatory';
const PLAN = '/api/v1/packages/export/plan';
const IMPORT = '/api/v1/packages/import';
const PRIVATE = [
  { id: '01ARZ3NDEKTSV4RRFFQ69G5FAV', body: 'The Cedarwatch spare prism is inside the blue cabinet.\n' },
  { id: '01ARZ3NDEKTSV4RRFFQ69G5FAW', body: 'The Cedarwatch roof latch opens toward the river.\n' },
];
const SHARED = [
  { id: '01ARZ3NDEKTSV4RRFFQ69G5FAX', body: 'The Cedarwatch shift handover is at the east stair.\n' },
];

// FR-14 and memrooms FR-7.2: preserve and compare the note bodies, not
// metadata whose owner or authorship may legitimately be remapped.
function room(gateway: Gateway, owner: 'agents' | 'workspaces', id: string) {
  expect(id, 'room owner must be one installation-local path segment').toMatch(/^[a-zA-Z0-9_-]+$/);
  return path.join(gateway.home, owner, id, '.omnipus', 'memories');
}

async function seedRoom(directory: string, notes: typeof PRIVATE, author: string) {
  await mkdir(directory, { recursive: true });
  for (const note of notes) {
    const frontmatter = [
      '---', `id: ${note.id}`, 'title: Cedarwatch fixture fact', 'type: fact', 'tags: []',
      'confidence: 0', 'status: active', 'supersedes: ""', `author: ${author}`, 'born_in: ""', '---', '', '',
    ].join('\n');
    await writeFile(path.join(directory, `${note.id}.md`), frontmatter + note.body, { flag: 'wx', mode: 0o600 });
  }
}

async function noteBodies(directory: string) {
  const files = await readdir(directory, { withFileTypes: true });
  const bodies = await Promise.all(files.filter((file) => file.isFile() && file.name.endsWith('.md')).map(async (file) => {
    const text = await readFile(path.join(directory, file.name), 'utf8');
    const frontmatter = /^---\r?\n[\s\S]*?\r?\n---\r?\n/.exec(text);
    if (!frontmatter) throw new Error(`Memory file ${file.name} does not have a Markdown frontmatter boundary`);
    // FR-7.2's optional single blank separator is not part of the note body.
    return text.slice(frontmatter[0].length).replace(/^\r?\n/, '');
  }));
  return bodies.sort();
}

async function seedOwner(context: BrowserContext, source: Gateway) {
  const headers = { 'X-CSRF-Token': source.csrf };
  const created = await context.request.post(`${source.baseURL}/api/v1/agents`, {
    headers, data: { type: 'Main', name: WRITER, soul: 'Record observations and protect the telescope.',
      ...e2eAgentModelFields('mock') } satisfies AgentCreateRequestMain,
  });
  expect(created.status(), 'fixture writer creation').toBe(201);
  const writer = Agent.parse(await created.json());
  const workspaceResponse = await context.request.post(`${source.baseURL}/api/v1/workspaces`, {
    headers, data: { name: WORKSPACE, core_team: [writer.id] } satisfies WorkspaceCreateRequest,
  });
  expect(workspaceResponse.ok(), 'fixture workspace creation').toBe(true);
  const workspace = Workspace.parse(await workspaceResponse.json());
  const agentRoom = room(source, 'agents', writer.id);
  const sharedRoom = room(source, 'workspaces', workspace.id);
  await seedRoom(agentRoom, PRIVATE, writer.id);
  await seedRoom(sharedRoom, SHARED, writer.id);
  expect(await noteBodies(agentRoom), 'source private-room control').toEqual(PRIVATE.map(({ body }) => body).sort());
  expect(await noteBodies(sharedRoom), 'source shared-room control').toEqual(SHARED.map(({ body }) => body).sort());
  return writer;
}

function isPost(response: Response, server: Gateway, route: string | RegExp) {
  const url = new URL(response.url());
  return response.request().method() === 'POST' && url.origin === server.baseURL &&
    (typeof route === 'string' ? url.pathname === route : route.test(url.pathname));
}

async function exportInBrowser(page: Page, source: Gateway, absoluteDownloadPath: string) {
  await page.goto(`${source.baseURL}/#/export-import`);
  await page.getByRole('button', { name: 'Start export' }).click();
  await page.getByRole('button', { name: 'Add to export' }).click();
  const chooser = page.getByRole('dialog', { name: 'Add to export' });
  await chooser.getByLabel('Search', { exact: true }).fill(WRITER);
  await chooser.getByText(WRITER, { exact: true }).click();
  await chooser.getByRole('button', { name: 'Add 1 item' }).click();
  await expect(page.getByRole('button', { name: `Remove ${WRITER} from export` })).toBeVisible();
  const closed = page.getByRole('button', { name: `Show what comes with ${WRITER}` });
  const remove = page.getByRole('button', { name: `Remove Agent memory of ${WRITER} from export` });
  await expect(closed.or(remove), 'the real catalog lets the chosen writer expose its own memory').toBeVisible();
  if (await closed.isVisible()) await closed.click();
  await expect(remove, 'real private memory appears as an included part of this writer').toBeVisible();
  await remove.click();
  await expect(page.getByText(`Left out: Agent memory of ${WRITER}`, { exact: true })).toBeVisible();
  await page.getByRole('button', { name: `Add back Agent memory of ${WRITER}` }).click();
  await expect(remove).toBeVisible();

  await page.getByRole('button', { name: 'Back up everything instead' }).click();
  await expect(page.getByText(/Everything of your own/)).toBeVisible();
  await expect(page.getByRole('list', { name: 'Parts of the backup' }).getByText('Agent and shared memory')).toBeVisible();
  const [planned] = await Promise.all([
    page.waitForResponse((response) => isPost(response, source, PLAN)),
    page.getByRole('button', { name: /^Export(?: \d+ items?)?$/i }).click(),
  ]);
  const selection = PackageExportPlanRequest.parse(planned.request().postDataJSON());
  expect(selection.scope, 'the browser asks the source for a real full backup').toBe('everything');
  expect(selection.agent_ids).toEqual([]);
  expect(selection.roots).toBeUndefined();
  expect(selection.types ?? ['memory', 'knowledge', 'files']).toContain('memory');
  expect(planned.status()).toBe(201);
  const link = page.getByRole('link', { name: 'Download file', exact: true });
  await expect(link).toBeVisible();
  const [download] = await Promise.all([page.waitForEvent('download'), link.click()]);
  expect(new URL(download.url()).origin).toBe(source.baseURL);
  expect(download.suggestedFilename()).toMatch(/\.omnpkg$/);
  await download.saveAs(absoluteDownloadPath);
  expect(await download.failure()).toBeNull();
  expect((await stat(absoluteDownloadPath)).size, 'the browser downloaded an actual file').toBeGreaterThan(0);
}

async function importInBrowser(page: Page, destination: Gateway, downloadedPath: string) {
  await page.goto(`${destination.baseURL}/#/export-import`);
  await page.getByRole('button', { name: 'Start import' }).click();
  const [uploaded] = await Promise.all([
    page.waitForResponse((response) => isPost(response, destination, IMPORT)),
    page.locator('input[type="file"]').setInputFiles(downloadedPath),
  ]);
  expect(uploaded.status(), 'the destination accepted the browser’s saved archive').toBe(201);
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByText('Added as new. Existing agents are never changed.')).toBeVisible();
  const [applied] = await Promise.all([
    page.waitForResponse((response) => isPost(response, destination, /^\/api\/v1\/packages\/import\/[^/]+\/apply$/)),
    page.getByRole('button', { name: 'Import', exact: true }).click(),
  ]);
  expect(applied.status()).toBe(200);
  const result = PackageImportResult.parse(await applied.json());
  expect(result.mode).toBe('new');
  await expect(page.getByRole('heading', { name: 'Result', exact: true })).toBeVisible();
  const writerItem = page.getByRole('listitem').filter({ hasText: WRITER });
  await expect(writerItem.getByText('Added: 2 saved notes.', { exact: true })).toBeVisible();
  const workspaceItem = page.getByRole('listitem').filter({ hasText: WORKSPACE });
  await expect(workspaceItem.getByText('Added: 1 saved note.', { exact: true })).toBeVisible();
  const added = page.getByText(`${WRITER} was added to ${WORKSPACE}.`, { exact: true });
  await expect(added).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Import finished', exact: true })).toBeVisible();
  await expect(added).toBeVisible();
  return result;
}

async function assertDestinationStartsClean(context: BrowserContext, dest: Gateway) {
  const [agents, workspaces] = await Promise.all([
    context.request.get(`${dest.baseURL}/api/v1/agents`),
    context.request.get(`${dest.baseURL}/api/v1/workspaces`),
  ]);
  expect(agents.status()).toBe(200);
  expect(workspaces.status()).toBe(200);
  expect(Agent.array().parse(await agents.json()).map(({ name }) => name)).not.toContain(WRITER);
  expect(Workspace.array().parse(await workspaces.json()).map(({ name }) => name)).not.toContain(WORKSPACE);
}

test('row 11: browser backup restores the same private and shared notes on a second real gateway', async ({ browser }, info) => {
  test.setTimeout(240_000); // Two private boots, then real browser download/import.
  const provider = await startScriptedReplyProvider(() => { throw new Error('Export/import must not start a model turn'); });
  const close: Array<() => Promise<void>> = [() => provider.close()];
  let originalFailure: { error: unknown } | undefined;
  try {
    const artifactDirectory = info.outputPath('export-memory-row-11');
    await mkdir(artifactDirectory, { recursive: true });
    const isolated = { storageState: { cookies: [], origins: [] }, acceptDownloads: true };
    const from = await browser.newContext(isolated);
    close.push(() => from.close());
    const into = await browser.newContext(isolated);
    close.push(() => into.close());
    const source = await startExportMemoryGateway('source', provider.url, from, new Set());
    close.push(source.stop);
    const destination = await startExportMemoryGateway('destination', provider.url, into, new Set([source.port]));
    close.push(destination.stop);
    expect(destination.baseURL).not.toBe(source.baseURL);
    expect(destination.home).not.toBe(source.home);
    const writer = await seedOwner(from, source);
    await assertDestinationStartsClean(into, destination);

    const file = path.join(artifactDirectory, 'downloaded-backup.omnpkg');
    await test.step('pick the source memory, then download an Everything backup by clicking the real controls', async () => {
      await exportInBrowser(await from.newPage(), source, file);
    });
    const imported = await test.step('upload and import the same browser download as new on the other installation', async () =>
      importInBrowser(await into.newPage(), destination, file));
    const writers = imported.created.filter((entry) => entry.type === 'agent' && entry.source_id === writer.id);
    expect(writers, 'the import created exactly one copy of this source agent').toHaveLength(1);
    const [restored] = writers;
    expect(restored.name).toBe(WRITER);
    expect(restored.new_id).not.toBe(writer.id);
    const restoredWorkspace = await into.request.get(`${destination.baseURL}/api/v1/workspaces/${encodeURIComponent(restored.workspace_id)}`);
    expect(restoredWorkspace.status()).toBe(200);
    expect(Workspace.parse(await restoredWorkspace.json()).name).toBe(WORKSPACE);
    expect(await noteBodies(room(destination, 'agents', restored.new_id)), 'new agent’s own room gets both exact private facts')
      .toEqual(PRIVATE.map(({ body }) => body).sort());
    expect(await noteBodies(room(destination, 'workspaces', restored.workspace_id)), 'new workspace’s own room gets the exact shared fact')
      .toEqual(SHARED.map(({ body }) => body).sort());
    expect(provider.state().calls, 'no turn reaches the onboarding-only scripted provider').toBe(0);
    expect(provider.failures()).toEqual([]);
  } catch (error) {
    originalFailure = { error };
  }
  const teardownFailures: unknown[] = [];
  for (const finish of close.reverse()) {
    try { await finish(); }
    catch (error) { teardownFailures.push(error); }
  }
  if (teardownFailures.length) {
    const failures = originalFailure ? [originalFailure.error, ...teardownFailures] : teardownFailures;
    throw new AggregateError(failures, 'Export-memory fixture teardown failed; any earlier failure is retained',
      { cause: failures[0] });
  }
  if (originalFailure) throw originalFailure.error;
});
