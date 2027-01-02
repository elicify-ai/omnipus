// The app stylesheet: the Storybook one does not scan src/components/browser/,
// so classes used only by the panel would be missing (pointer-events-auto on Retry).
import '@/styles/globals.css'
import type { Meta, StoryObj } from '@storybook/react-vite'
import type { ReactNode } from 'react'
import { BrowserLiveInputsDroppedNotice, BrowserLiveWaitingOverlay } from './BrowserLiveNoticeOverlay'
import { BROWSER_LIVE_NOTICE_TEXT } from './browserLiveNotice'

// The four live view messages (#2334), drawn the way the panel draws them:
// inside a picture-sized frame, with a stand-in picture where one was shown.
function LiveFrame({ picture, children }: { picture: boolean; children: ReactNode }) {
  return (
    <div data-testid="browser-live-notice-frame" className="relative aspect-video w-full overflow-hidden bg-[var(--color-primary)]">
      {picture && <div className="absolute inset-0 bg-[var(--color-surface-2)]" />}
      {children}
    </div>
  )
}

const meta = {
  title: 'Browser/Live view notices',
  component: BrowserLiveWaitingOverlay,
  args: { message: null },
  render: (args) => (
    <LiveFrame picture={false}>
      <BrowserLiveWaitingOverlay {...args} />
    </LiveFrame>
  ),
} satisfies Meta<typeof BrowserLiveWaitingOverlay>

export default meta
type Story = StoryObj<typeof meta>

export const Opening: Story = {}

export const InputsDropped: Story = {
  render: () => (
    <LiveFrame picture>
      <BrowserLiveInputsDroppedNotice />
    </LiveFrame>
  ),
}

export const NotConnected: Story = {
  args: { message: BROWSER_LIVE_NOTICE_TEXT['not-connected'], onRetry: () => {} },
  render: (args) => (
    <LiveFrame picture>
      <BrowserLiveWaitingOverlay {...args} />
    </LiveFrame>
  ),
}

export const Reload: Story = {
  args: { message: BROWSER_LIVE_NOTICE_TEXT.reload },
  render: (args) => (
    <LiveFrame picture>
      <BrowserLiveWaitingOverlay {...args} />
    </LiveFrame>
  ),
}
