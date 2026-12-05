import { afterEach, describe, it, expect, vi } from 'vitest'
import { render } from '@testing-library/react'
import { useEffect } from 'react'

// logError is a no-op under vitest, so the test replaces it to see each record.
const telemetry = vi.hoisted(() => ({ logError: vi.fn() }))
vi.mock('@/lib/telemetry', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/telemetry')>()),
  logError: telemetry.logError,
}))

import {
  ConnectorsScreenSlot,
  ToolsAndPermissionsSlot,
  createEditionSlots,
  type EditionSlotModule,
  type ToolsAndPermissionsSlotProps,
} from './editionSlots'

const toolsProps: ToolsAndPermissionsSlotProps = {
  agentId: 'mia',
  mcpConfig: { servers: [] },
  onMcpChange: () => {},
  disabled: false,
}

function throwingComponent(): never {
  throw new Error('edition component failed')
}

// The error boundary logs each caught error with this first argument.
function boundaryLogs(spy: { mock: { calls: unknown[][] } }): number {
  return spy.mock.calls.filter((call) => call[0] === '[ErrorBoundary] Caught error:').length
}

afterEach(() => {
  vi.restoreAllMocks()
  telemetry.logError.mockClear()
})

function slotErrorRecord(slot: string, module: string) {
  return { event: 'editionSlotError', slot, module, message: 'edition component failed' }
}

describe('edition slots', () => {
  it('render nothing in this repository, which has no edition modules', () => {
    expect(render(<ConnectorsScreenSlot />).container.innerHTML).toBe('')
    expect(render(<ToolsAndPermissionsSlot {...toolsProps} />).container.innerHTML).toBe('')
  })

  it('render nothing when no module exports a component for the slot', () => {
    const slots = createEditionSlots({ '/src/editions/a/slots.tsx': {} })
    expect(render(<slots.ConnectorsScreenSlot />).container.innerHTML).toBe('')
    expect(render(<slots.ToolsAndPermissionsSlot {...toolsProps} />).container.innerHTML).toBe('')
  })

  it('mount each module\'s components in path order', () => {
    const slots = createEditionSlots({
      '/src/editions/b/slots.tsx': { connectorsScreen: () => <p>second</p> },
      '/src/editions/a/slots.tsx': { connectorsScreen: () => <p>first</p> },
    })
    const { container } = render(<slots.ConnectorsScreenSlot />)
    expect(Array.from(container.querySelectorAll('p')).map((p) => p.textContent)).toEqual(['first', 'second'])
  })

  it('pass the Tools & Permissions props through unchanged', () => {
    let received: ToolsAndPermissionsSlotProps | undefined
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': {
        toolsAndPermissions: (props) => {
          received = props
          return <p>mounted</p>
        },
      },
    })
    const { container } = render(<slots.ToolsAndPermissionsSlot {...toolsProps} />)
    expect(container.textContent).toBe('mounted')
    expect(received).toEqual(toolsProps)
    expect(received?.onMcpChange).toBe(toolsProps.onMcpChange)
  })

  it('render nothing for a Connectors screen component that throws, log it once, and keep the others', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': { connectorsScreen: throwingComponent },
      '/src/editions/b/slots.tsx': { connectorsScreen: () => <p>kept</p> },
    })
    const { container, rerender } = render(<slots.ConnectorsScreenSlot />)
    expect(container.innerHTML).toBe('<p>kept</p>')
    rerender(<slots.ConnectorsScreenSlot />)
    expect(container.innerHTML).toBe('<p>kept</p>')
    expect(boundaryLogs(errors)).toBe(1)
    expect(telemetry.logError.mock.calls).toEqual([[slotErrorRecord('connectorsScreen', '/src/editions/a/slots.tsx')]])
  })

  it('render nothing for a Tools & Permissions component that throws, log it once, and keep the others', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': { toolsAndPermissions: throwingComponent },
      '/src/editions/b/slots.tsx': { toolsAndPermissions: () => <p>kept</p> },
    })
    const { container, rerender } = render(<slots.ToolsAndPermissionsSlot {...toolsProps} />)
    expect(container.innerHTML).toBe('<p>kept</p>')
    rerender(<slots.ToolsAndPermissionsSlot {...toolsProps} disabled />)
    expect(container.innerHTML).toBe('<p>kept</p>')
    expect(boundaryLogs(errors)).toBe(1)
    expect(telemetry.logError.mock.calls).toEqual([[slotErrorRecord('toolsAndPermissions', '/src/editions/a/slots.tsx')]])
  })

  it('mount a Tools & Permissions component afresh for the next agent after it threw for one', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': {
        toolsAndPermissions: ({ agentId }) => {
          if (agentId === 'mia') throw new Error('edition component failed')
          return <p>{agentId}</p>
        },
      },
    })
    const { container, rerender } = render(<slots.ToolsAndPermissionsSlot {...toolsProps} agentId="mia" />)
    expect(container.innerHTML).toBe('')
    rerender(<slots.ToolsAndPermissionsSlot {...toolsProps} agentId="jim" />)
    expect(container.innerHTML).toBe('<p>jim</p>')
  })

  it('contain a component that throws in an effect', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    function ThrowsInEffect() {
      useEffect(() => {
        throw new Error('edition component failed')
      }, [])
      return <p>effect</p>
    }
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': { connectorsScreen: ThrowsInEffect },
      '/src/editions/b/slots.tsx': { connectorsScreen: () => <p>kept</p> },
    })
    const { container } = render(<slots.ConnectorsScreenSlot />)
    expect(container.innerHTML).toBe('<p>kept</p>')
    expect(telemetry.logError).toHaveBeenCalledTimes(1)
  })

  it('warn in development about an export key that is not a slot, and ignore it', () => {
    const warnings = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const misspelt = { connectorScreen: () => <p>misspelt</p> } as unknown as EditionSlotModule
    const slots = createEditionSlots({
      '/src/editions/a/slots.tsx': misspelt,
      '/src/editions/b/slots.tsx': { connectorsScreen: () => <p>kept</p>, toolsAndPermissions: () => null },
    })
    expect(render(<slots.ConnectorsScreenSlot />).container.innerHTML).toBe('<p>kept</p>')
    expect(warnings).toHaveBeenCalledTimes(1)
    expect(String(warnings.mock.calls[0][0])).toContain('/src/editions/a/slots.tsx exports "connectorScreen"')
  })
})
