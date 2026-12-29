// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { E2E_MODEL } from './e2e-model';
import { PARENT_WAKE_HELPER, PARENT_WAKE_PARTIAL, PARENT_WAKE_TASK, ACTIVITY_HELPERS, activityFocusMatch, activityFocusUserIndex, describeActivityFocusRequest, startParentWakeProvider } from './parent-wake-provider';

const wakeText = `A delegated session handed back (final): ${PARENT_WAKE_HELPER}`;

// The scripted provider must distinguish a genuine matching user message,
// the helper task (which also names HELLO_HELPER), and the actual parent wake.
// A broad prompt substring would let the browser test pass without a hand-back.
describe('parent-wake browser provider', () => {
  // Characterization control for the fixture's existing HTTP error protocol;
  // not a new defect or a claim of independent RED coverage.
  it('reports an unexpected provider route instead of acknowledging it', async () => {
    const provider = await startParentWakeProvider();
    try {
      const response = await fetch(`${provider.url}/unexpected`);
      expect(response.status).toBe(404);
      expect(await response.json()).toEqual({ error: { message: 'unexpected provider route: GET /unexpected' } });
      expect(provider.failures()).toEqual(['unexpected provider route: GET /unexpected']);
    } finally {
      await provider.close();
    }
  });

  it('reports missing delegation permission instead of holding a parent request as the helper', async () => {
    const provider = await startParentWakeProvider();
    try {
      provider.releaseHelper();
      const response = await fetch(`${provider.url}/chat/completions`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model: E2E_MODEL, stream: true, tools: [],
          messages: [{ role: 'user', content: `Delegate: ${PARENT_WAKE_TASK}` }] }),
      });
      expect(response.status).toBe(200);
      expect(await response.text()).toContain('FIXTURE_ERROR: delegate tool was not offered');
      expect(provider.failures()).toEqual(['delegate tool was not offered']);
    } finally {
      await provider.close();
    }
  });

  it('acknowledges genuine matching user text without launching a helper', async () => {
    const provider = await startParentWakeProvider();
    try {
      provider.setAgentId('parent-agent');
      const res = await fetch(`${provider.url}/chat/completions`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model: E2E_MODEL, stream: true,
          tools: [{ type: 'function', function: { name: 'delegate' } }],
          messages: [{ role: 'user', content: wakeText }] }),
      });
      expect(res.status).toBe(200);
      const text = await res.text();
      expect(text).toContain('Recorded your matching sentence.');
      expect(text).not.toContain('tool_calls');
      expect(provider.failures()).toEqual([]);
    } finally {
      await provider.close();
    }
  });

  it('returns the real helper result before the distinct held wake stream', async () => {
    const provider = await startParentWakeProvider();
    try {
      provider.setAgentId('parent-agent');
      const post = (messages: unknown[]) => fetch(`${provider.url}/chat/completions`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model: E2E_MODEL, stream: true,
          tools: [{ type: 'function', function: { name: 'delegate' } }], messages }),
      });
      const control = await post([{ role: 'user', content: wakeText }]);
      expect(control.status).toBe(200);
      expect(await control.text()).toContain('Recorded your matching sentence.');
      const history = [{ role: 'user', content: wakeText }, { role: 'assistant', content: 'Recorded your matching sentence.' }];
      const delegated = await post([...history, { role: 'user', content: `Delegate: ${PARENT_WAKE_TASK}` }]);
      expect(delegated.status).toBe(200);
      expect(await delegated.text()).toContain('parent-wake-delegate');
      const assistantCall = { role: 'assistant', tool_calls: [{ id: 'parent-wake-delegate', type: 'function', function: { name: 'delegate', arguments: '{}' } }] };
      const launched = await post([...history, assistantCall, { role: 'tool', tool_call_id: 'parent-wake-delegate', content: 'started' }]);
      expect(launched.status).toBe(200);
      // Release response gates before reading complete bodies: this test pins
      // routing/content, not elapsed time or the internals of Promise scheduling.
      provider.releaseHelper();
      provider.releaseWake();
      expect(await launched.text()).toContain('Launched');
      const helper = await post([{ role: 'user', content: PARENT_WAKE_TASK }]);
      expect(helper.status).toBe(200);
      const helperText = await helper.text();
      expect(helperText).toContain(PARENT_WAKE_HELPER);
      expect(helperText).not.toContain(PARENT_WAKE_PARTIAL);
      const woken = await post([...history, assistantCall, { role: 'tool', tool_call_id: 'parent-wake-delegate', content: 'started' }, { role: 'user', content: wakeText }]);
      expect(woken.status).toBe(200);
      const wakeReply = await woken.text();
      expect(wakeReply).toContain(PARENT_WAKE_PARTIAL);
      expect(wakeReply).toContain(' and the rest');
      expect(provider.failures()).toEqual([]);
    } finally {
      await provider.close();
    }
  });
});

describe('Activity focus provider launch diagnostics', () => {
  it.each([
    { shape: 'multipart prompt', content: [{ type: 'text', text: ACTIVITY_HELPERS[0].prompt }], agent: true, delegate: true, type: 'array', match: 'yes' },
    { shape: 'missing agent', content: ACTIVITY_HELPERS[0].prompt, agent: false, delegate: true, type: 'string', match: 'yes' },
    { shape: 'missing delegate', content: ACTIVITY_HELPERS[0].prompt, agent: true, delegate: false, type: 'string', match: 'yes' },
  ])('distinguishes $shape in a four-message request', ({ content, agent, delegate, type, match }) => {
    const names = [delegate ? 'delegate' : 'other_tool', ...Array.from({ length: 36 }, (_, i) => `fixture_tool_${i}`)];
    const diagnostic = describeActivityFocusRequest({ model: E2E_MODEL, stream: true,
      tools: names.map((name) => ({ type: 'function', function: { name } })),
      messages: [{ role: 'system', content: 'Fixture instructions.' },
        { role: 'user', content: 'Earlier turn.' }, { role: 'assistant', content: 'Acknowledged.' },
        { role: 'user', content }],
    }, agent);
    expect(diagnostic).toContain(`user_type=${type} user_prefix=${JSON.stringify(ACTIVITY_HELPERS[0].prompt)}`);
    expect(diagnostic).toContain(`delegate_offered=${delegate ? 'yes' : 'no'} agent_id_set=${agent ? 'yes' : 'no'} launch_match=${match}`);
  });
});

describe('Activity focus provider prompt selection', () => {
  it.each([
    ACTIVITY_HELPERS[0].prompt,
    ACTIVITY_HELPERS[0].task,
    `A delegated session handed back (final): ${ACTIVITY_HELPERS[0].result}`,
  ])('finds multipart fixture text before the trailing tool note: %s', (text) => {
    const messages = [
      { role: 'system', content: 'Fixture instructions.' },
      { role: 'user', content: [{ type: 'text', text: text.slice(0, 10) }, { type: 'text', text: text.slice(10) }] },
      { role: 'user', content: '# More tools (load before use)' },
    ];
    expect(activityFocusUserIndex(messages)).toBe(1);
  });
  it.each([ACTIVITY_HELPERS[0].prompt, ACTIVITY_HELPERS[0].task])('selects %s before the injected tool block', (content) => {
    expect(activityFocusUserIndex([
      { role: 'system', content: 'Fixture instructions.' },
      { role: 'user', content },
      { role: 'assistant', content: 'Earlier reply.' },
      { role: 'user', content: '# More tools (load before use)' },
    ])).toBe(1);
  });

  it('matches a launch prompt combined with the gateway tool note in a four-message request', () => {
    const content = `${ACTIVITY_HELPERS[0].prompt}\n\n# More tools (load before use)`;
    expect(activityFocusUserIndex([
      { role: 'system', content: 'Fixture instructions.' },
      { role: 'user', content: 'Earlier turn.' },
      { role: 'assistant', content: 'Acknowledged.' },
      { role: 'user', content },
    ])).toBe(3);
    expect(activityFocusMatch(content)).toEqual({ kind: 'launch', helperIndex: 0 });
  });

  it('prioritizes the child task when the same text also contains a launch prompt', () => {
    const content = `${ACTIVITY_HELPERS[0].prompt}\n${ACTIVITY_HELPERS[1].task}\n\n# More tools (load before use)`;
    expect(activityFocusMatch(content)).toEqual({ kind: 'child', helperIndex: 1 });
  });

  it('selects a newer helper hand-back instead of replaying an older launch', () => {
    expect(activityFocusUserIndex([
      { role: 'user', content: ACTIVITY_HELPERS[0].prompt },
      { role: 'tool', content: 'started' },
      { role: 'user', content: `A delegated session handed back (final): ${ACTIVITY_HELPERS[0].result}` },
      { role: 'user', content: '# More tools (load before use)' },
    ])).toBe(2);
  });
});
