#!/usr/bin/env python3
"""OMNI2470 diagnostic-only instrumentation for the two target Vitest files.

Run with python3 -I on a DISPOSABLE HOSTED COPY only:
  python3 -I apply-2470-diag.py <disposable-copy>
  python3 -I apply-2470-diag.py --check <copy-or-checkout>   # read-only anchor check

It patches only:
  src/components/chat/composer/ModelPicker.delivery-and-recovery.test.tsx
  src/components/chat/createImageDeniedCall.test.tsx

It does not touch product files, does not run tests, and refuses already
patched files or anchor mismatches.  The original asynchronous wait calls,
assertions, error messages and failures stay in place; instrumentation only
observes them (and never logs textContent, input values or error message text).
"""
from pathlib import Path
import os
import sys

PICKER_REL = "src/components/chat/composer/ModelPicker.delivery-and-recovery.test.tsx"
PICTURE_REL = "src/components/chat/createImageDeniedCall.test.tsx"
MARKER = "OMNI2470"

COMMON = r'''// ==== OMNI2470 diagnostic instrumentation (test-only; disposable copy) ====
type OmniDiagNode = Record<string, unknown>
const OMNI2470_SELECTOR = '[role="listbox"], [data-testid="composer-model-selector"], [data-testid="virtualized-message-list"], [data-created-image-list], [data-active-session-id], [data-testid="create-image-line"], [data-testid="create-image-announcement"], [data-testid="streaming-message-anchor"], [data-testid="assistant-message"], [data-radix-popper-content-wrapper], [aria-label="Select model"]'
const diagState = {
  active: false,
  area: '',
  control: '',
  startAt: 0,
  nextId: 1,
  ids: new WeakMap<Element, number>(),
  observer: null as MutationObserver | null,
  focusIn: null as ((event: Event) => void) | null,
  focusOut: null as ((event: Event) => void) | null,
  probeMounts: 0,
  probeCleanups: 0,
  replaySameDom: false,
  lastProbe: null as OmniDiagNode | null,
  timeline: new Map<number, { kind: string; added: number[]; removed: number[] }>(),
  waits: [] as OmniDiagNode[],
  failures: [] as OmniDiagNode[],
}
function diagId(element: Element | null | undefined): number | null {
  if (!element) return null
  let id = diagState.ids.get(element)
  if (id === undefined) {
    id = diagState.nextId++
    diagState.ids.set(element, id)
  }
  return id
}
function diagT(): number {
  return Math.round((performance.now() - diagState.startAt) * 10) / 10
}
function diagDesc(element: Element | null | undefined): OmniDiagNode | null {
  if (!element) return null
  const attr = (name: string) => element.getAttribute(name)
  return {
    nodeId: diagId(element),
    tag: element.tagName.toLowerCase(),
    connected: element.isConnected,
    testid: attr('data-testid'),
    role: attr('role'),
    ariaLabel: attr('aria-label'),
    ariaExpanded: attr('aria-expanded'),
    ariaControls: attr('aria-controls'),
    domId: attr('id'),
    cmdkList: element.hasAttribute('cmdk-list'),
    srOnly: element.classList.contains('sr-only'),
    popperWrapper: element.hasAttribute('data-radix-popper-content-wrapper'),
    parent: element.parentElement
      ? element.parentElement.tagName.toLowerCase()
        + (element.parentElement.getAttribute('data-testid') ? '[testid=' + element.parentElement.getAttribute('data-testid') + ']' : '')
      : null,
  }
}
function diagOwner(element: Element): OmniDiagNode {
  const trigger = document.querySelector<HTMLElement>('[data-testid="composer-model-selector"]')
  const controls = trigger?.getAttribute('aria-controls') ?? null
  const chain: string[] = []
  for (let parent = element.parentElement, depth = 0; parent && depth < 8; parent = parent.parentElement, depth++) {
    const label = parent.getAttribute('aria-label')
    const testid = parent.getAttribute('data-testid')
    const role = parent.getAttribute('role')
    const marker = parent.hasAttribute('data-radix-popper-content-wrapper') ? '[popper-wrapper]' : ''
    chain.push(parent.tagName.toLowerCase()
      + (role ? '[role=' + role + ']' : '')
      + (testid ? '[testid=' + testid + ']' : '')
      + (label ? '[label=' + label + ']' : '') + marker)
  }
  return {
    domIdMatchesTriggerControls: !!element.getAttribute('id') && element.getAttribute('id') === controls,
    triggerControls: controls,
    insideSelectModelPopover: !!element.closest('[aria-label="Select model"]'),
    insideSlashMenu: element.id === 'composer-slash-menu',
    chain,
  }
}
function diagKind(element: Element): string | null {
  if (element.matches('[role="listbox"]')) return 'listbox'
  if (element.matches('[data-testid="composer-model-selector"]')) return 'trigger'
  if (element.matches('[data-testid="virtualized-message-list"]')) return 'messageList'
  if (element.matches('[data-created-image-list]')) return 'createdImageList'
  if (element.matches('[data-active-session-id]')) return 'chatRoot'
  if (element.matches('[data-testid="create-image-line"]')) return 'line'
  if (element.matches('[data-testid="create-image-announcement"]')) return 'announcement'
  if (element.matches('[data-testid="streaming-message-anchor"]')) return 'streamingAnchor'
  if (element.matches('[data-testid="assistant-message"]')) return 'assistantMessage'
  if (element.matches('[data-radix-popper-content-wrapper]')) return 'popperWrapper'
  if (element.matches('[aria-label="Select model"]')) return 'popoverContent'
  return null
}
function diagProbeDom(): OmniDiagNode {
  const root = document.querySelector('[data-active-session-id]')
  const list = document.querySelector('[data-testid="virtualized-message-list"]')
  return { chatRootId: diagId(root), listId: diagId(list), chatRootConnected: !!root?.isConnected, listConnected: !!list?.isConnected }
}
function diagSnapshot(): OmniDiagNode {
  const q = (selector: string) => document.querySelector<HTMLElement>(selector)
  const qa = (selector: string) => Array.from(document.querySelectorAll<HTMLElement>(selector))
  const trigger = q('[data-testid="composer-model-selector"]')
  const active = document.activeElement instanceof Element ? document.activeElement : null
  const chatRoot = q('[data-active-session-id]')
  const lines = qa('[data-testid="create-image-line"]')
  const announcements = qa('[data-testid="create-image-announcement"]')
  return {
    trigger: diagDesc(trigger),
    active: diagDesc(active),
    chatRoot: { nodeId: diagId(chatRoot), connected: !!chatRoot?.isConnected },
    messageLists: qa('[data-testid="virtualized-message-list"]').map((el) => ({ nodeId: diagId(el), connected: el.isConnected })),
    createdImageLists: qa('[data-created-image-list]').map((el) => ({ nodeId: diagId(el), connected: el.isConnected })),
    listboxes: qa('[role="listbox"]').map((el) => ({ ...diagDesc(el), owner: diagOwner(el) })),
    lines: lines.map((el) => diagDesc(el)),
    lineCount: lines.length,
    announcements: announcements.map((el) => diagDesc(el)),
    announcementChildCount: announcements.reduce((sum, el) => sum + el.children.length, 0),
    assistantMessages: qa('[data-testid="assistant-message"]').map((el) => diagDesc(el)),
    streamingAnchors: qa('[data-testid="streaming-message-anchor"]').map((el) => diagDesc(el)),
    probe: {
      mounts: diagState.probeMounts,
      cleanups: diagState.probeCleanups,
      replaySameDom: diagState.replaySameDom,
      last: diagState.lastProbe,
    },
  }
}
function diagTimeline(): OmniDiagNode[] {
  return Array.from(diagState.timeline.entries()).map(([nodeId, entry]) => ({
    nodeId, kind: entry.kind, added: entry.added, removed: entry.removed,
  }))
}
function diagLog(event: string, fields: OmniDiagNode = {}): void {
  if (!diagState.active) return
  try {
    console.info('OMNI2470 ' + JSON.stringify({
      area: diagState.area, control: diagState.control, event, t: diagT(), ...fields,
    }))
  } catch {}
}
function diagError(error: unknown): OmniDiagNode {
  const name = error instanceof Error ? error.name : typeof error
  const message = error instanceof Error ? error.message : ''
  return {
    name,
    messageLength: message.length,
    notVisible: /not visible/i.test(message),
    notInDocument: /not in the document/i.test(message),
    multipleElements: /Found multiple elements/i.test(message),
    unableToFind: /Unable to find/i.test(message),
    timeout: /timed out|timeout/i.test(message),
  }
}
function diagObserveTree(node: Node, event: 'dom.add' | 'dom.remove'): void {
  if (!(node instanceof Element)) return
  const found: Element[] = []
  if (diagKind(node)) found.push(node)
  node.querySelectorAll(OMNI2470_SELECTOR).forEach((el) => { if (diagKind(el)) found.push(el) })
  for (const element of found) {
    const kind = diagKind(element) ?? 'other'
    const nodeId = diagId(element)
    if (nodeId === null) continue
    const entry = diagState.timeline.get(nodeId) ?? { kind, added: [], removed: [] }
    if (event === 'dom.add') entry.added.push(diagT())
    else entry.removed.push(diagT())
    diagState.timeline.set(nodeId, entry)
    diagLog(event, {
      kind,
      node: diagDesc(element),
      owner: kind === 'listbox' ? diagOwner(element) : undefined,
    })
  }
}
function diagStart(area: string, control: string): void {
  if (diagState.active) diagStop()
  diagState.active = true
  diagState.area = area
  diagState.control = control
  diagState.startAt = performance.now()
  diagState.nextId = 1
  diagState.ids = new WeakMap<Element, number>()
  diagState.timeline = new Map()
  diagState.waits = []
  diagState.failures = []
  diagState.probeMounts = 0
  diagState.probeCleanups = 0
  diagState.replaySameDom = false
  diagState.lastProbe = null
  if (typeof MutationObserver !== 'undefined' && document.body) {
    diagState.observer = new MutationObserver((records) => {
      if (!diagState.active) return
      for (const record of records) {
        if (record.type === 'childList') {
          record.addedNodes.forEach((node) => diagObserveTree(node, 'dom.add'))
          record.removedNodes.forEach((node) => diagObserveTree(node, 'dom.remove'))
        } else if (record.type === 'attributes' && record.target instanceof Element) {
          const kind = diagKind(record.target)
          if (kind === 'trigger' || kind === 'listbox' || kind === 'popoverContent') {
            const attr = record.attributeName ?? ''
            const value = ['role', 'aria-label', 'aria-expanded', 'aria-controls', 'id', 'data-testid'].includes(attr)
              ? record.target.getAttribute(attr) : null
            diagLog('dom.attr', { kind, attr, value, node: diagDesc(record.target) })
          }
        }
      }
    })
    diagState.observer.observe(document.body, {
      childList: true, subtree: true, attributes: true,
      attributeFilter: ['role', 'aria-label', 'aria-expanded', 'aria-controls', 'id', 'data-testid'],
    })
  }
  const onFocus = (event: Event) => {
    const target = event.target instanceof Element ? event.target : null
    const active = document.activeElement instanceof Element ? document.activeElement : null
    diagLog('focus.' + event.type, {
      target: diagDesc(target),
      active: diagDesc(active),
      activeIsChatInput: active?.getAttribute('data-testid') === 'chat-input',
      activeInPopover: !!active?.closest('[aria-label="Select model"], [role="listbox"]'),
    })
  }
  diagState.focusIn = onFocus
  diagState.focusOut = onFocus
  document.addEventListener('focusin', onFocus, true)
  document.addEventListener('focusout', onFocus, true)
  diagLog('start', { snapshot: diagSnapshot() })
}
function diagStop(): void {
  diagState.active = false
  try { diagState.observer?.disconnect() } catch {}
  diagState.observer = null
  if (diagState.focusIn) { try { document.removeEventListener('focusin', diagState.focusIn, true) } catch {} }
  if (diagState.focusOut) { try { document.removeEventListener('focusout', diagState.focusOut, true) } catch {} }
  diagState.focusIn = null
  diagState.focusOut = null
}
async function diagLater(label: string): Promise<void> {
  const startedAt = performance.now()
  for (const targetMs of [0, 50, 250]) {
    try {
      const waitMs = targetMs - (performance.now() - startedAt)
      if (waitMs > 0) await new Promise<void>((resolve) => setTimeout(resolve, waitMs))
      diagLog('later', { label, atTargetMs: targetMs, snapshot: diagSnapshot() })
    } catch {}
  }
}
function diagFinish(extra: OmniDiagNode = {}): void {
  if (!diagState.active) return
  try {
    diagLog('summary', {
      snapshot: diagSnapshot(),
      waits: diagState.waits,
      failures: diagState.failures,
      timeline: diagTimeline(),
      ...extra,
    })
  } catch {}
  diagStop()
}
function DiagEffectProbe(): null {
  React.useEffect(() => {
    if (!diagState.active) return
    diagState.probeMounts++
    const dom = diagProbeDom()
    if (diagState.probeCleanups >= 1 && diagState.lastProbe
      && Number(diagState.lastProbe.chatRootId) === Number(dom.chatRootId)
      && Number(diagState.lastProbe.listId) === Number(dom.listId) && !!dom.chatRootConnected) {
      diagState.replaySameDom = true
    }
    diagState.lastProbe = dom
    diagLog('tree.effect.mount', { probe: diagState.probeMounts, ...dom })
    return () => {
      if (!diagState.active) return
      diagState.probeCleanups++
      const domAtCleanup = diagProbeDom()
      diagState.lastProbe = domAtCleanup
      diagLog('tree.effect.cleanup', { probe: diagState.probeCleanups, ...domAtCleanup })
    }
  }, [])
  return null
}
// ==== end OMNI2470 common diagnostic block ====
'''

PICKER_EXTRA = r'''
function diagPickerFound(found: Element): OmniDiagNode {
  return { ...diagDesc(found), owner: diagOwner(found) }
}
'''

PICTURE_EXTRA = r'''
function diagPictureTextFound(found: Element, text: string): OmniDiagNode {
  const announcement = document.querySelector('[data-testid="create-image-announcement"]')
  const lineNodes = Array.from(document.querySelectorAll('[data-testid="create-image-line"]'))
  const containsExact = (root: Element | null): boolean => {
    if (!root) return false
    if (root.textContent === text) return true
    return Array.from(root.querySelectorAll('*')).some((node) => node.children.length === 0 && node.textContent === text)
  }
  const ownerLine = found.closest('[data-testid="create-image-line"]')
  return {
    found: diagDesc(found),
    inAnnouncement: !!found.closest('[data-testid="create-image-announcement"]'),
    inLine: !!ownerLine,
    inAssistant: !!found.closest('[data-testid="assistant-message"]'),
    inStreamingAnchor: !!found.closest('[data-testid="streaming-message-anchor"]'),
    announcementExactText: containsExact(announcement),
    lineCount: lineNodes.length,
    lineIds: lineNodes.map((node) => diagId(node)),
    ownerLineId: ownerLine ? diagId(ownerLine) : null,
  }
}
async function diagFindByText(label: string, text: string): Promise<HTMLElement> {
  diagLog('picture.wait.start', { label, snapshot: diagSnapshot() })
  try {
    const found = await screen.findByText(text, { exact: true })
    const info = { label, found: diagPictureTextFound(found, text), snapshot: diagSnapshot() }
    diagState.waits.push(info)
    diagLog('picture.wait.return', info)
    return found
  } catch (error) {
    const info = { label, error: diagError(error), snapshot: diagSnapshot() }
    diagState.failures.push({ where: 'findByText', ...info })
    diagLog('picture.wait.failure', info)
    throw error
  }
}
async function diagRunPictureControl(name: string, body: () => Promise<void>): Promise<void> {
  diagStart('picture', name)
  let failure: unknown = null
  try {
    await body()
  } catch (error) {
    failure = error
    const info = { error: diagError(error), snapshot: diagSnapshot() }
    diagState.failures.push({ where: 'control', ...info })
    diagLog('picture.control.failure', info)
    throw error
  } finally {
    try {
      if (failure !== null) await diagLater('picture.after-failure')
      diagFinish({ failure: failure === null ? null : diagError(failure) })
    } catch {}
  }
}
'''

PICKER_RENDER_OLD = """    return <QueryClientProvider client={client}>
      <AssistantRuntimeProvider runtime={runtime}><ChatScreen /><ToastContainer /></AssistantRuntimeProvider>
    </QueryClientProvider>"""
PICKER_RENDER_NEW = """    return <QueryClientProvider client={client}>
      <DiagEffectProbe />
      <AssistantRuntimeProvider runtime={runtime}><ChatScreen /><ToastContainer /></AssistantRuntimeProvider>
    </QueryClientProvider>"""

PICKER_TEST_OLD = """  it('does not make a Default row before the agent list is ready or when it fails', async () => {
    const pending = deferred<Response>()
    agentsReply = () => pending.promise
    providersReply = () => Response.json([{ ...providers[0], models: [MODEL_B] }])
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'pending')
    fireEvent.click(selector())
    try {
      expect(await screen.findByRole('listbox'), 'the model picker really is open while agents load').toBeVisible()
      expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
    } finally {
      await act(async () => pending.resolve(failedList()))
    }
    await expectQuery('agents', 'error')
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
  })"""

PICKER_TEST_NEW = """  it('does not make a Default row before the agent list is ready or when it fails', async () => {
    diagStart('picker', 'does not make a Default row before the agent list is ready or when it fails')
    let diagOutcome: unknown = null
    try {
      const pending = deferred<Response>()
      agentsReply = () => pending.promise
      providersReply = () => Response.json([{ ...providers[0], models: [MODEL_B] }])
      await openPage(SESSION_A, { agents: false })
      await expectQuery('agents', 'pending')
      diagLog('picker.before-click', { snapshot: diagSnapshot() })
      fireEvent.click(selector())
      diagLog('picker.after-click', { snapshot: diagSnapshot() })
      let diagFailure: unknown = null
      try {
        let found: HTMLElement | null = null
        try {
          found = await screen.findByRole('listbox')
          const info = { label: 'picker.findByRole', found: found ? diagPickerFound(found) : null, snapshot: diagSnapshot() }
          diagState.waits.push(info)
          diagLog('picker.findByRole.return', info)
          expect(found, 'the model picker really is open while agents load').toBeVisible()
        } catch (error) {
          const info = { label: 'picker.findByRole', error: diagError(error), found: found ? diagPickerFound(found) : null, snapshot: diagSnapshot() }
          diagState.failures.push({ where: 'picker.findByRole', ...info })
          diagLog('picker.assert.failure', info)
          throw error
        }
        expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
      } catch (error) {
        diagFailure = error
        throw error
      } finally {
        await act(async () => pending.resolve(failedList()))
        if (diagFailure !== null) await diagLater('picker.after-finally')
      }
      await expectQuery('agents', 'error')
      expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
      expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
    } catch (error) {
      diagOutcome = error
      throw error
    } finally {
      diagFinish({ failure: diagOutcome === null ? null : diagError(diagOutcome) })
    }
  })"""

PICTURE_PROVIDERS_OLD = """    <QueryClientProvider client={queryClientRef.current}>
      <OmnipusRuntimeProvider>{children}</OmnipusRuntimeProvider>
    </QueryClientProvider>"""
PICTURE_PROVIDERS_NEW = """    <QueryClientProvider client={queryClientRef.current}>
      <OmnipusRuntimeProvider><DiagEffectProbe />{children}</OmnipusRuntimeProvider>
    </QueryClientProvider>"""

PICTURE_ONLY_LINE_OLD = """function onlyOutcomeLine(message = 'exactly one picture outcome line'): HTMLElement {
  const shown = lines()
  expect(shown, message).toHaveLength(1)
  const [line] = shown
  if (!line) throw new Error(message)
  return line
}"""
PICTURE_ONLY_LINE_NEW = """function onlyOutcomeLine(message = 'exactly one picture outcome line'): HTMLElement {
  const shown = lines()
  if (diagState.active) {
    diagLog('picture.onlyOutcomeLine', {
      message,
      lineCount: shown.length,
      lineIds: shown.map((node) => diagId(node)),
      snapshot: diagSnapshot(),
    })
  }
  try {
    expect(shown, message).toHaveLength(1)
    const [line] = shown
    if (!line) throw new Error(message)
    return line
  } catch (error) {
    if (diagState.active) {
      const info = { where: 'onlyOutcomeLine', message, error: diagError(error), snapshot: diagSnapshot() }
      diagState.failures.push(info)
      diagLog('picture.onlyOutcomeLine.failure', info)
    }
    throw error
  }
}"""

PICTURE_STOP_OLD = """  it('control: Stop while the picture is being made still says it may be charged', async () => {
    const callId = 'call-stopped-while-making'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, null, 'cancelled'),
      ])
      await screen.findByText(STOPPED_TEXT, { exact: true })
    })
    const line = onlyOutcomeLine()
    expect(within(line).getByText(STOPPED_TEXT, { exact: true })).toBeVisible()
    expect(line.textContent ?? '').toContain('may still be charged')
    expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
  })"""
PICTURE_STOP_NEW = """  it('control: Stop while the picture is being made still says it may be charged', async () => {
    await diagRunPictureControl('stop', async () => {
      const callId = 'call-stopped-while-making'
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame(callId),
          resultFrame(callId, null, 'cancelled'),
        ])
        await diagFindByText('stop', STOPPED_TEXT)
      })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(STOPPED_TEXT, { exact: true })).toBeVisible()
      expect(line.textContent ?? '').toContain('may still be charged')
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })"""

PICTURE_BROKEN_OLD = """  it('control: a broken picture result still shows "I couldn\\'t read the picture result."', async () => {
    const callId = 'call-broken-picture-result'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, '{"truncated":', 'error'),
      ])
      await screen.findByText(UNREADABLE_TEXT, { exact: true })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })"""
PICTURE_BROKEN_NEW = """  it('control: a broken picture result still shows "I couldn\\'t read the picture result."', async () => {
    await diagRunPictureControl('broken-picture', async () => {
      const callId = 'call-broken-picture-result'
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame(callId),
          resultFrame(callId, '{"truncated":', 'error'),
        ])
        await diagFindByText('broken-picture', UNREADABLE_TEXT)
        const line = onlyOutcomeLine()
        expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
        expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
      })
    })
  })"""

PICTURE_NOTRUN_OLD = """  it('control: "Not run" in the middle of a result is not a refusal sentence', async () => {
    const callId = 'call-mid-sentence-not-run'
    const resultText = 'The queue log says the job did Not run during this attempt.'
    seedSession(streamingTurn(), true)
    await withVirtualizerMetrics(async () => {
      await mount()
      sendFrames([
        startFrame(callId),
        resultFrame(callId, resultText, 'error'),
      ])
      await screen.findByText(UNREADABLE_TEXT, { exact: true })
    })
    const line = onlyOutcomeLine()
    expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
    expect(document.body.textContent ?? '', 'the mid-sentence result is not shown as a refusal').not.toContain(resultText)
    expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
  })"""
PICTURE_NOTRUN_NEW = """  it('control: "Not run" in the middle of a result is not a refusal sentence', async () => {
    await diagRunPictureControl('not-run-middle', async () => {
      const callId = 'call-mid-sentence-not-run'
      const resultText = 'The queue log says the job did Not run during this attempt.'
      seedSession(streamingTurn(), true)
      await withVirtualizerMetrics(async () => {
        await mount()
        sendFrames([
          startFrame(callId),
          resultFrame(callId, resultText, 'error'),
        ])
        await diagFindByText('not-run-middle', UNREADABLE_TEXT)
      })
      const line = onlyOutcomeLine()
      expect(within(line).getByText(UNREADABLE_TEXT, { exact: true })).toBeVisible()
      expect(document.body.textContent ?? '', 'the mid-sentence result is not shown as a refusal').not.toContain(resultText)
      expect(line.querySelectorAll('button, a[href]')).toHaveLength(0)
    })
  })"""


def replace_once(text: str, old: str, new: str, label: str) -> str:
    count = text.count(old)
    if count != 1:
        raise RuntimeError(f"anchor mismatch for {label}: expected 1 occurrence, found {count}")
    return text.replace(old, new, 1)


def is_under(path: Path, root: Path) -> bool:
    try:
        path.relative_to(root)
        return True
    except ValueError:
        return False


def patch_picker(text: str) -> str:
    text = replace_once(
        text,
        "import userEvent from '@testing-library/user-event'\n",
        "import userEvent from '@testing-library/user-event'\nimport * as React from 'react'\n",
        "picker react import",
    )
    anchor = "const NEW_SESSION = 'model-box-file-or-first-send'\n"
    text = replace_once(
        text,
        anchor,
        COMMON + PICKER_EXTRA + "\n" + anchor,
        "picker common block",
    )
    text = replace_once(text, PICKER_RENDER_OLD, PICKER_RENDER_NEW, "picker render probe")
    text = replace_once(text, PICKER_TEST_OLD, PICKER_TEST_NEW, "picker failing test")
    return text


def patch_picture(text: str) -> str:
    anchor = "const SID = 'sess_create_image_denied'\n"
    text = replace_once(
        text,
        anchor,
        COMMON + PICTURE_EXTRA + "\n" + anchor,
        "picture common block",
    )
    text = replace_once(text, PICTURE_PROVIDERS_OLD, PICTURE_PROVIDERS_NEW, "picture providers probe")
    text = replace_once(text, PICTURE_ONLY_LINE_OLD, PICTURE_ONLY_LINE_NEW, "picture onlyOutcomeLine")
    text = replace_once(text, PICTURE_STOP_OLD, PICTURE_STOP_NEW, "picture Stop control")
    text = replace_once(text, PICTURE_BROKEN_OLD, PICTURE_BROKEN_NEW, "picture broken control")
    text = replace_once(text, PICTURE_NOTRUN_OLD, PICTURE_NOTRUN_NEW, "picture not-run control")
    return text


def main(argv: list[str]) -> int:
    check_only = False
    args = [a for a in argv[1:] if a != "--check"]
    if "--check" in argv[1:]:
        check_only = True
    if len(args) != 1:
        print("usage: apply-2470-diag.py [--check] <disposable-copy>", file=sys.stderr)
        return 2
    root = Path(args[0]).resolve()
    if not root.is_dir():
        print(f"not a directory: {root}", file=sys.stderr)
        return 2
    if not check_only and (os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or not os.environ.get("RUNNER_TEMP") or not is_under(root, Path(os.environ["RUNNER_TEMP"]).resolve()) or not root.parent.name.startswith("chat-order.") or not root.name.startswith("omnipus-")):
        print(f"refusing to modify source repo path: {root}", file=sys.stderr)
        return 2
    picker_path = root / PICKER_REL
    picture_path = root / PICTURE_REL
    for path in (picker_path, picture_path):
        if not path.is_file():
            print(f"missing target file: {path}", file=sys.stderr)
            return 2
    picker_old = picker_path.read_text(encoding="utf-8")
    picture_old = picture_path.read_text(encoding="utf-8")
    if MARKER in picker_old or MARKER in picture_old:
        print("target already contains OMNI2470 instrumentation; use a fresh copy", file=sys.stderr)
        return 3
    try:
        picker_new = patch_picker(picker_old)
        picture_new = patch_picture(picture_old)
    except RuntimeError as error:
        print(f"patch refused: {error}", file=sys.stderr)
        return 4
    if check_only:
        print(f"anchor-ok {PICKER_REL}")
        print(f"anchor-ok {PICTURE_REL}")
        return 0
    picker_path.write_text(picker_new, encoding="utf-8")
    picture_path.write_text(picture_new, encoding="utf-8")
    print(f"patched {PICKER_REL} ({len(picker_new)} bytes)")
    print(f"patched {PICTURE_REL} ({len(picture_new)} bytes)")
    print("run only the two target Vitest files, one at a time; read lines starting with OMNI2470")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
