import { describe, it, expect } from 'vitest'
import { render } from '@testing-library/react'
import {
  ConnectorsScreenSlot,
  ToolsAndPermissionsSlot,
  createEditionSlots,
  type ToolsAndPermissionsSlotProps,
} from './editionSlots'

const toolsProps: ToolsAndPermissionsSlotProps = {
  agentId: 'mia',
  mcpConfig: { servers: [] },
  onMcpChange: () => {},
  disabled: false,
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
})
