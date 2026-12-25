// Notifications spec §11.2 row "Unavailable linked chat", chat-message look of
// 25 Dec 2026: one red line, both sentences unchanged, Retry calls today's
// workspace re-entry.
import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'

const runWorkspaceEntry = vi.fn()
vi.mock('@/store/session/workspaceEntryFlow', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/store/session/workspaceEntryFlow')>()),
  runWorkspaceEntry: (...args: unknown[]) => runWorkspaceEntry(...args),
}))

import { useUnavailableChatLine } from './UnavailableChatNotice'

type Entry = NonNullable<ReturnType<typeof useSessionStore.getState>['workspaceEntry']>

function seed(entry: Partial<Entry> | null, workspaceId: string | null = 'ws-1') {
  useSessionStore.setState({ workspaceEntry: entry as Entry | null })
  useWorkspacesStore.setState({ activeWorkspaceId: workspaceId } as Partial<ReturnType<typeof useWorkspacesStore.getState>>)
}

afterEach(() => {
  runWorkspaceEntry.mockReset()
  seed(null)
})

describe('useUnavailableChatLine', () => {
  it('gives no line while the chat is available', () => {
    seed({ status: 'ready' } as unknown as Partial<Entry>)
    expect(renderHook(() => useUnavailableChatLine()).result.current).toBeNull()
  })

  it('gives a red line with the linked-chat sentence and Retry for the linked chat', () => {
    seed({ status: 'unavailable', linkedSessionId: 'linked-1' } as Partial<Entry>)
    const { result } = renderHook(() => useUnavailableChatLine())
    expect(result.current?.line.line_type).toBe('error')
    expect(result.current?.line.text).toBe(
      'This linked conversation is unavailable. It may have been deleted or moved. Choose another chat, or Retry to check the link again.',
    )
    expect(result.current?.button?.label).toBe('Retry')
    act(() => result.current?.button?.onClick())
    expect(runWorkspaceEntry).toHaveBeenCalledWith('ws-1', 'linked-1')
  })

  it('gives the short sentence when the chat is unavailable without a link', () => {
    seed({ status: 'unavailable' } as Partial<Entry>)
    const { result } = renderHook(() => useUnavailableChatLine())
    expect(result.current?.line.text).toBe('This chat is unavailable right now')
    act(() => result.current?.button?.onClick())
    expect(runWorkspaceEntry).toHaveBeenCalledWith('ws-1')
  })

  it('gives the restore sentence after a failed attempt', () => {
    seed({ status: 'failed-attempt' } as Partial<Entry>)
    expect(renderHook(() => useUnavailableChatLine()).result.current?.line.text).toBe(
      'Could not restore your last conversation. Retry to try again.',
    )
  })

  it('offers no Retry without a workspace', () => {
    seed({ status: 'unavailable' } as Partial<Entry>, null)
    expect(renderHook(() => useUnavailableChatLine()).result.current?.button).toBeUndefined()
  })
})
