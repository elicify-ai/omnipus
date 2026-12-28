import type { Meta, StoryObj } from '@storybook/react-vite'
import { expect } from 'storybook/test'
import { ClickRing } from './click-ring'

const ringSelector = '[data-testid="click-ring-surface"] [data-click-ring]'
const meta = {
  title: 'Design System/ClickRing',
  component: ClickRing,
  args: { x: 48, y: 32 },
  parameters: {
    designSystem: {
      motionTargets: [ringSelector],
      forcedColors: { differences: [{ cue: 'border', selector: ringSelector, property: 'borderTopColor', againstSelector: '[data-testid="click-ring-surface"]', againstProperty: 'backgroundColor' }] },
      reflowExemptions: [],
      browserAssertions: [{ selector: ringSelector, attribute: 'aria-hidden', value: 'true' }],
    },
  },
  render: (args) => (
    <div data-testid="click-ring-surface" className="relative h-[var(--space-8)] w-[var(--space-8)] bg-[var(--color-surface-2)]">
      <ClickRing {...args} />
    </div>
  ),
} satisfies Meta<typeof ClickRing>
export default meta
type Story = StoryObj<typeof meta>

export const Default: Story = {
  play: async ({ canvasElement }) => {
    const ring = canvasElement.querySelector<HTMLElement>(ringSelector)
    await expect(ring).not.toBeNull()
    await expect(ring).toHaveAttribute('aria-hidden', 'true')
    await expect(ring!.style.left).toBe('48px')
    await expect(ring!.style.top).toBe('32px')
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    await expect(getComputedStyle(ring!).animationName).toBe(reduced ? 'none' : 'ds-click-ring')
  },
}

export const Corner: Story = { args: { x: 0, y: 0 } }
