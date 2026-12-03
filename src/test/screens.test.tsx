import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { transportG1 } from '../../tests/helpers/settings-gate-g1'
import * as React from 'react'
import type { JSX } from 'react'

// jsdom doesn't implement scrollTo — mock it globally so ChatScreen useEffect doesn't throw
beforeEach(() => {
  HTMLElement.prototype.scrollTo = vi.fn()
  transportG1()
})
afterEach(() => { vi.unstubAllGlobals() })

// test_screen_empty_states (integration)
// Traces to: wave0-brand-design-spec.md Scenario: Each non-chat screen renders empty state (US-4 AC2, FR-009)

// Mock the API module so queries don't make real network requests
import { emptyHistoryPage, type HistoryReadPort } from '../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchGatewayStatus: vi.fn().mockResolvedValue({ online: true, agent_count: 0, channel_count: 0, daily_cost: 0, version: '0.1.0' }),
    fetchTasks: vi.fn().mockResolvedValue([]),
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
    fetchMcpServers: vi.fn().mockResolvedValue([]),
    fetchProviders: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
  }
})

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/mock-avatar.svg' }))

// react-shiki ships a ./style.css side-effect import that Node ESM cannot load.
// Mock the whole module so the Chat screen test can import the route without error.
vi.mock('react-shiki', () => {
  return {
    ShikiHighlighter: ({ children }: { children?: React.ReactNode }) =>
      React.createElement('pre', {}, children ?? null),
    createJavaScriptRegexEngine: () => ({}),
  }
})

// react-shiki ships a CSS file that jsdom cannot handle (Unknown file extension ".css").
// Mock the entire shiki-highlighter wrapper so its transitive CSS import never fires
// when ChatScreen is loaded via @/routes/_app/index in the Chat screen describe block.
vi.mock('@/components/chat/shiki-highlighter', () => ({
  SyntaxHighlighter: () => null,
  CopyCodeHeader: () => null,
}))

// Wave C fix: ChatScreen uses AssistantUI hooks and primitives that require an
// AuiProvider runtime context. OmnipusRuntimeProvider is too heavy for unit tests
// (it opens a WebSocket connection). Mock @assistant-ui/react so all primitives
// render their children and hooks return minimal stubs. AuiIf is mocked to always
// render its children — matching the empty-state path where thread.isEmpty is true.
vi.mock('@assistant-ui/react', async () => {
  const React = await import('react')
  const passthrough = ({ children }: { children?: React.ReactNode }) =>
    React.createElement(React.Fragment, null, children ?? null)
  const passthroughFwd = React.forwardRef(
    ({ children, ...rest }: Record<string, unknown>) => {
      void rest
      return React.createElement(React.Fragment, null, children as React.ReactNode ?? null)
    }
  )
  return {
    // Primitives — render children as-is
    ThreadPrimitive: {
      Root: passthrough,
      Viewport: passthrough,
      Messages: () => React.createElement(React.Fragment, null, null),
    },
    MessagePrimitive: {
      Root: passthrough,
      Parts: () => React.createElement(React.Fragment, null, null),
    },
    MessagePartPrimitive: {
      InProgress: () => null,
    },
    ComposerPrimitive: {
      Root: passthrough,
      Input: passthroughFwd,
      Send: passthroughFwd,
      AddAttachment: passthroughFwd,
      Attachments: () => null,
    },
    AttachmentPrimitive: {
      Root: passthrough,
      Name: () => null,
      Remove: passthroughFwd,
      Thumb: () => null,
    },
    ActionBarPrimitive: {
      Root: passthrough,
      Copy: passthrough,
    },
    // AuiIf: always render children (covers the empty-state path where thread.isEmpty === true)
    AuiIf: ({ children }: { children?: React.ReactNode }) =>
      React.createElement(React.Fragment, null, children ?? null),
    // Hook stubs
    useComposerRuntime: () => ({
      send: vi.fn(),
      setText: vi.fn(),
      getText: vi.fn(),
      getState: () => ({ text: '' }),
      addAttachment: vi.fn(),
      subscribe: vi.fn(() => vi.fn()),
    }),
    useMessage: () => ({
      content: [],
      role: 'assistant',
      status: { type: 'complete' },
      isCopied: false,
    }),
    makeAssistantToolUI: vi.fn(),
    useAssistantToolUI: vi.fn(),
    AssistantRuntimeProvider: passthrough,
  }
})

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
}

// Settings FR-014 needs the real leave-blocker registration. A real memory
// router provides that context for every screen, including real NotFound links.
async function renderScreen(ui: React.ReactElement) {
  const client = makeClient()
  const root = createRootRoute({ component: () => ui })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load() })
  return render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
}

// The "Agents screen — empty state" describe was removed with the screen
// itself — omnipus-system-agent FR-108 retires the Agents management screen
// and routes (WU-11); the branded 404 that replaces it is pinned by
// src/routes/_app/-wu11-retired-routes.test.tsx.

describe('Skills screen — empty state', () => {
  let SkillsScreen: () => JSX.Element

  beforeAll(async () => {
    // The skills route lazy-loads its screen; import the screen module
    // directly so the test renders real content (not the Suspense fallback).
    // Skills & Tools redesign FR-065: at its landing the /skills route renders
    // the new Skills & Tools page (SkillsToolsPage), so that page is the screen
    // whose empty state this describe pins.
    const pageModules = import.meta.glob<Record<string, unknown>>(['/src/components/skills/SkillsToolsPage.tsx'])
    expect(
      Object.keys(pageModules),
      'BLOCKED: SkillsToolsPage is not implemented — required by skills-tools-redesign-spec FR-065',
    ).toContain('/src/components/skills/SkillsToolsPage.tsx')
    const mod = (await pageModules['/src/components/skills/SkillsToolsPage.tsx']()) as Record<string, unknown>
    SkillsScreen = mod.SkillsToolsPage as () => JSX.Element
  }, 60_000)

  it('renders "Skills & Tools" as h1 heading', async () => {
    await renderScreen(<SkillsScreen />)
    // FR-028 puts the "Unverified skills" block first on the Skills tab, so a second
    // heading now also contains "skills": the query names the level-1 heading and
    // pins its whole text ("Skills & Tools", sidebar and FR-065).
    const heading = screen.getByRole('heading', { level: 1 })
    expect(heading).toHaveTextContent(/^Skills & Tools$/)
  })
})

describe('Settings screen — empty state', () => {
  let SettingsScreen: () => JSX.Element

  beforeAll(async () => {
    // The settings route now lazy-loads its screen; import the screen module
    // directly so the test renders real content (not the Suspense fallback).
    const mod = await import('@/components/screens/SettingsScreen')
    SettingsScreen = mod.SettingsScreen as () => JSX.Element
  }, 60_000)

  // Oracle ruling: team-lead, 2026-11-24, part 34 Q1 A — exact accessible
  // title, no heading level. Neither current Settings spec nor wave0 FR-009
  // specifies H1; the shared header's level is outside Settings #1519 scope.
  it('renders the exact accessible "Settings" heading', async () => {
    await renderScreen(<SettingsScreen />)
    expect(screen.getByRole('heading', { name: 'Settings' })).toHaveTextContent(/^Settings$/)
  })
})

// test_chat_empty_state (integration)
// Traces to: wave0-brand-design-spec.md Scenario: Chat empty state shows mascot (US-4 AC4, FR-010)
//
// IA reframe (Sprint 4): the chat empty state is no longer at "/" (which now
// redirects into the default workspace's Chat tab). It is rendered by
// ChatScreen — the workspace's front view. We exercise ChatScreen directly.
describe('Chat screen — empty state', () => {
  let ChatScreen: () => JSX.Element

  beforeAll(async () => {
    const mod = await import('@/components/chat/ChatScreen')
    ChatScreen = mod.ChatScreen as unknown as () => JSX.Element
  }, 60_000)

  it('renders "Welcome to omnipus.ai" heading (gold .ai split into its own span)', async () => {
    await renderScreen(<ChatScreen />)
    // M4: the heading now composes "Welcome to " with the shared <Wordmark>
    // component, which nests "omnipus" one level deeper (inside its own
    // <span>) than the old hand-rolled markup did — getByText's default
    // matcher only reads an element's OWN direct text nodes, so a plain
    // /Welcome to omnipus/ text query no longer finds a single matching
    // element even though the rendered text is unchanged. Assert on the
    // heading's full (recursive) textContent instead, plus confirm the
    // split-span brand survived the Wordmark adoption (".ai" still renders
    // in its own Forge Gold span, not flattened into a single text node).
    const heading = screen.getByRole('heading', { level: 1 })
    expect(heading.textContent).toMatch(/Welcome to omnipus\.ai/)
    expect(heading.querySelector('span')).not.toBeNull()
  })

  it('renders prompt to select an agent (no active agent in empty state)', async () => {
    // Note: Spec says "Your agents are standing by" but implementation intentionally shows
    // "Select an agent in the sidebar list to get started." — the agent list is in the sidebar.
    await renderScreen(<ChatScreen />)
    expect(screen.getByText(/Select an agent/i)).toBeTruthy()
  })

  it('renders the brand mark image with alt text', async () => {
    await renderScreen(<ChatScreen />)
    const img = screen.queryByRole('img', { name: /omnipus\.ai mark/i })
    expect(img).not.toBeNull()
  })
})

// test_404_page (integration)
// Traces to: wave0-brand-design-spec.md Scenario: Unknown route shows branded 404 (FR-008)
describe('404 NotFound page — branded empty state', () => {
  let NotFoundPage: () => JSX.Element

  beforeAll(async () => {
    const mod = await import('@/routes/__root')
    NotFoundPage = mod.Route.options.notFoundComponent as () => JSX.Element
  }, 60_000)

  it('renders 404 heading', async () => {
    await renderScreen(<NotFoundPage />)
    expect(screen.getByText('404')).toBeTruthy()
  })

  it('renders "drifted into the deep" copy', async () => {
    await renderScreen(<NotFoundPage />)
    expect(screen.getByText(/drifted into the deep/i)).toBeTruthy()
  })

  it('renders a link back to Chat (/)', async () => {
    await renderScreen(<NotFoundPage />)
    const link = screen.queryByText(/Back to Chat/i)
    expect(link).not.toBeNull()
  })
})
