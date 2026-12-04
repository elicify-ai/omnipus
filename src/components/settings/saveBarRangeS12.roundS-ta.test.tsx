/**
 * RS-LOW (S-12) — the Save bar's own range message keeps the empty case
 * (Settings #1519 lane B test author; closes CHECK round S row RS-LOW item
 * 2; FR-013 / D-1 row 1: an emptied whole-number field says "This cannot be
 * empty." before its range). The retention field carries its own validate,
 * so the existing S-12 case never reaches the SECOND site of the message —
 * useSaveBar::rangeMessage, the fallback for min/max fields without a
 * validate — and that site can lose the empty case unseen.
 *
 * The hook is driven through its public surface (setDraft + message) with a
 * synthetic min/max field and no validate, so exactly the fallback runs.
 * Gap closure over release code — a red run against the release is NOT the
 * expected result here.
 */
import { useEffect, type ReactElement } from 'react'
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { SettingsShellContext, type SettingsShellApi } from './SettingsShellContext'
import { useSaveBar, type SaveBarField, type SaveHandler } from './useSaveBar'

function shell(): SettingsShellApi {
  return {
    announce: () => {}, setDraftCount: () => {}, offerRestart: () => {}, refreshPendingRestart: () => {},
    requestPassword: async () => null, saveBarVisible: false, setSaveBarVisible: () => {},
  }
}

// A min/max field with NO validate: the only shape that reaches rangeMessage.
const NUMBER_FIELD: SaveBarField = {
  key: 'probe.days',
  label: 'Probe days',
  value: 5,
  kind: 'number',
  min: 1,
  max: 365,
}

/** Renders nothing visible; hands the hook's CURRENT surface to the test. */
function HookProbe({ onReady, onSave }: {
  onReady: (ret: ReturnType<typeof useSaveBar>) => void
  onSave: SaveHandler
}): ReactElement {
  const ret = useSaveBar({ section: 'probe', fields: [NUMBER_FIELD], onSave })
  // Hand the LATEST return on every render: setDraft re-renders the hook, and
  // the test must read message()/invalidKeys from the new state, not from the
  // mount-time closure.
  useEffect(() => { onReady(ret) })
  return (
    <SettingsShellContext.Provider value={shell()}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <div data-testid="s12-probe" />
      </QueryClientProvider>
    </SettingsShellContext.Provider>
  )
}

async function mountProbe() {
  const onSave = (async () => ({ })) as unknown as SaveHandler
  const latest: { ret: ReturnType<typeof useSaveBar> | null } = { ret: null }
  render(<HookProbe onReady={(r) => { latest.ret = r }} onSave={onSave} />)
  await screen.findByTestId('s12-probe')
  // The hook's per-render closures (message is rebuilt every render and
  // closes over that render's invalid map) mean the MOUNT-time return would
  // answer forever with the mount-time state. The test must call through the
  // LATEST return, so the probe hands a getter, not a snapshot.
  return () => latest.ret!
}

describe('useSaveBar rangeMessage — RS-LOW S-12 second site', () => {
  it('an emptied whole-number field says This cannot be empty before the range', async () => {
    const current = await mountProbe()
    expect(current().message('probe.days'), 'instrument: the saved value 5 is in range').toBeUndefined()
    await act(async () => { current().setDraft('probe.days', '') })
    expect(current().message('probe.days')?.text,
      'S-12: the second site of the message keeps the empty case before the range')
      .toBe('This cannot be empty. Enter a whole number from 1 to 365.')
    expect(current().invalidKeys, 'S-12: the emptied field blocks the save').toContain('probe.days')
  })

  it('a filled but out-of-range value says only the range, never the empty case', async () => {
    const current = await mountProbe()
    await act(async () => { current().setDraft('probe.days', 0) })
    expect(current().message('probe.days')?.text,
      'S-12: out of range is the range message alone — the empty case names empty values only')
      .toBe('Enter a whole number from 1 to 365.')
  })
})
