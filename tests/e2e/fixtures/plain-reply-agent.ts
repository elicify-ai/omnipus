import { randomUUID } from 'node:crypto';
import { expect, type Page } from '@playwright/test';
import { Agent, AgentToolsResponse, ToolRegistryEntry, Workspace } from '../../../src/lib/api/generated/schemas';
import type { AgentCreateRequestMain, WorkspaceCreateRequest } from '../../../src/lib/api/generated/openapi-types';
import { e2eAgentModelFields } from './e2e-agent-model';
import { freshChat, originOf } from './session-setup';

// The settings contract fixes these two permissions. They are not tool grants
// for the skills or tools they discover.
const fixedTools = ['Skill', 'ToolSearch'];

async function settings(page: Page, pathname: string, data?: AgentCreateRequestMain | WorkspaceCreateRequest): Promise<unknown> {
  const origin = originOf(page);
  const csrf = (await page.context().cookies(origin)).find(cookie => cookie.name === 'csrf' || cookie.name === '__Host-csrf');
  const res = await page.request.fetch(`${origin}/api/v1/${pathname}`, {
    method: data ? 'POST' : 'GET',
    headers: csrf ? { 'X-CSRF-Token': csrf.value } : {},
    data,
  });
  const body = await res.text();
  expect(res.status(), `Plain-reply setup: ${data ? 'POST' : 'GET'} ${pathname}: ${body}`).toBe(data ? 201 : 200);
  return JSON.parse(body);
}

export async function createPlainReplyAgent(page: Page) {
  const catalog = ToolRegistryEntry.array().parse(await settings(page, 'tools'));
  expect(catalog.filter(tool => tool.permission_fixed).map(tool => tool.name).sort(),
    'Plain-reply setup: only the two documented tool permissions may be fixed').toEqual(fixedTools);
  const policies: Record<string, 'allow' | 'deny'> = {};
  for (const tool of catalog) {
    if (tool.source === 'builtin') policies[tool.name] = tool.permission_fixed ? 'allow' : 'deny';
  }

  const name = `Plain reply ${randomUUID()}`;
  const agent = Agent.parse(await settings(page, 'agents', {
    type: 'Main', name, soul: 'Answer the user directly in text.',
    ...e2eAgentModelFields('live'),
    skills: [],
    tools_cfg: { builtin: { policies }, mcp: { servers: [] } },
  }));
  expect(agent.warning, 'Plain-reply setup: agent settings must be active').toBeUndefined();
  expect(agent.skills ?? [], 'Plain-reply setup: no assigned skills').toEqual([]);

  // A new workspace also prevents project skills from joining the agent's tool surface.
  const workspace = Workspace.parse(await settings(page, 'workspaces', { name, core_team: [agent.id] }));
  const resolved = AgentToolsResponse.parse(await settings(page, `agents/${agent.id}/tools`));
  expect(resolved.config.mcp?.servers ?? [], 'Plain-reply setup: no assigned tool servers').toEqual([]);
  expect(resolved.skill_entries, 'Plain-reply setup: no resolved skills, including project skills').toEqual([]);
  const configured: Record<string, unknown> = resolved.config.builtin?.policies ?? {};
  const overrides = new Set(resolved.override_names);
  expect(Object.entries(policies).filter(([key, value]) => configured[key] !== value || (value === 'deny' && !overrides.has(key))),
    'Plain-reply setup: every configurable builtin must have an explicit Deny').toEqual([]);
  expect(resolved.tools.filter(tool => tool.effective_policy !== 'deny')
    .map(tool => `${tool.name}:${tool.effective_policy}`).sort(),
  'Plain-reply setup: expected effective Deny for every tool except Skill and ToolSearch').toEqual(['Skill:allow', 'ToolSearch:allow']);
  const attachedTools = new Set(resolved.tools.map(tool => tool.name));
  expect(catalog.filter(tool => tool.source === 'mcp' && attachedTools.has(tool.name)).map(tool => tool.name),
    'Plain-reply setup: no connected server tools in this agent registry').toEqual([]);

  // Refresh the sidebar after API writes so it sees the new workspace and roster.
  await page.reload();
  return () => freshChat(page, agent.name, workspace.name);
}
