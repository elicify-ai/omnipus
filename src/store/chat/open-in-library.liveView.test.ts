// An open_in_library request while the live browser view is open in this tab
// (#2334): the view is not replaced. The chat gets the existing "Open in
// Library" notice and the polite announcement says the agent wants to show the
// file; Open in that notice then opens the Library at the file. Without the
// live view the Library opens by itself, as before.
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { createElement } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { LibraryOpenNotice } from '@/components/chat/LibraryOpenNotice'
import { workspacesQueryKeys, type Workspace } from '@/lib/api'
import { queryClient as appQueryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { registerChatView } from '@/store/chatView'
import { resetLibraryOpenState, useLibraryOpenStore } from '@/store/chat/libraryOpen'
import { emptySessionState } from '@/store/chat/session'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'

const SESSION = 'sess-1'
const FIRST = '0123456789abcdef0123456789abcdef'
const SECOND = 'fedcba9876543210fedcba9876543210'
const LIVE_VIEW = { id: 'browser', context: { sessionId: SESSION, agentId: 'mia' } } as const

function requestFile(path: string, requestId: string) {
  useChatStore.getState().handleFrame({
    type: 'open_in_library',
    session_id: SESSION,
    call_id: `call-${requestId}`,
    request_id: requestId,
    workspace_id: 'W',
    path,
  } as never)
}

function openLiveView() {
  useUiStore.getState().openPanel('browser', { ...LIVE_VIEW.context })
  expect(useUiStore.getState().activePanel).toEqual(LIVE_VIEW)
}

let releaseView: (() => void) | undefined

beforeEach(() => {
  useUiStore.getState().closePanel()
  resetLibraryOpenState()
  useSessionStore.getState().setActiveSession(SESSION, 'mia')
  useChatStore.setState({ sessionsById: { [SESSION]: emptySessionState() } })
  appQueryClient.setQueryData(
    workspacesQueryKeys.list({ status: 'active' }),
    [{ id: 'W', name: 'Workspace', is_default: false }] as Workspace[],
  )
  releaseView = registerChatView(SESSION, 'W')
})

afterEach(() => {
  cleanup()
  releaseView?.()
  releaseView = undefined
  useUiStore.getState().closePanel()
  resetLibraryOpenState()
})

describe('open_in_library while the live browser view is open (#2334)', () => {
  it('keeps the live view and its context, and leaves the notice and announcement for the file', () => {
    openLiveView()

    requestFile('notes/plan.md', FIRST)

    expect(useUiStore.getState().activePanel).toEqual(LIVE_VIEW)
    expect(useLibraryOpenStore.getState().notices[SESSION]).toEqual({
      workspaceId: 'W',
      path: 'notes/plan.md',
      requestId: FIRST,
    })
    expect(useLibraryOpenStore.getState().announcement?.text).toBe('The agent wants to show you plan.md')
  })

  it('keeps the live view when a second file follows, and the notice is the newer one', () => {
    openLiveView()

    requestFile('notes/plan.md', FIRST)
    requestFile('notes/meetings.md', SECOND)

    expect(useUiStore.getState().activePanel).toEqual(LIVE_VIEW)
    expect(useLibraryOpenStore.getState().notices[SESSION]).toEqual({
      workspaceId: 'W',
      path: 'notes/meetings.md',
      requestId: SECOND,
    })
    expect(useLibraryOpenStore.getState().announcement?.text).toBe('The agent wants to show you meetings.md')
  })

  it('opens the Library at the file when Open is pressed in the notice', () => {
    openLiveView()
    requestFile('notes/plan.md', FIRST)
    render(createElement(LibraryOpenNotice, { sessionId: SESSION }))
    expect(screen.getByTestId('library-open-notice')).toHaveTextContent('The agent wants to show you plan.md')
    expect(screen.getByTestId('library-open-announcer').textContent).toBe('The agent wants to show you plan.md')
    expect(useUiStore.getState().activePanel).toEqual(LIVE_VIEW)

    fireEvent.click(screen.getByRole('button', { name: 'Open plan.md in Library' }))

    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'W', path: 'notes/plan.md' },
    })
    expect(screen.queryByTestId('library-open-notice')).toBeNull()
  })
})

describe('open_in_library without the live browser view (#2334)', () => {
  function expectLibraryOpenedAtPlan() {
    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'W', path: 'notes/plan.md' },
    })
    expect(useLibraryOpenStore.getState().notices[SESSION]).toBeUndefined()
    expect(useLibraryOpenStore.getState().announcement?.text).toBe('Opened plan.md in Library')
  }

  it('opens the Library when no panel is open', () => {
    expect(useUiStore.getState().activePanel).toBeNull()

    requestFile('notes/plan.md', FIRST)

    expectLibraryOpenedAtPlan()
  })

  it('opens the Library in place of another open panel, the calendar', () => {
    useUiStore.getState().openPanel('calendar', { workspaceId: 'W' })
    expect(useUiStore.getState().activePanel?.id).toBe('calendar')

    requestFile('notes/plan.md', FIRST)

    expectLibraryOpenedAtPlan()
  })

  it('opens the Library when the live view was closed before the request arrived', () => {
    openLiveView()
    useUiStore.getState().closePanel()

    requestFile('notes/plan.md', FIRST)

    expectLibraryOpenedAtPlan()
  })
})
