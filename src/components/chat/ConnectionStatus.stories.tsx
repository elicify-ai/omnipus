import type { Meta, StoryObj } from '@storybook/react-vite'
import {
  AssistantConnectionStatus,
  CHAT_CONNECTION_TEXT,
  type ChatConnectionState,
  UserMessageDeliveryStatus,
} from './ConnectionStatus'
import { SystemLine } from './SystemLine'
import { carrierToSystemLine } from '@/lib/system-line-adapter'

// The chat's connection line is one SystemLine per state (ChatNoticeLines).
function ConnectionLine({ state }: { state: ChatConnectionState }) {
  const line = carrierToSystemLine({ type: 'connection_line', state, text: CHAT_CONNECTION_TEXT[state] })
  if (!line) return null
  return (
    <SystemLine
      line={line}
      provenance="history"
      button={state === 'back' ? undefined : { label: 'Try again', onClick: () => {} }}
      testId="connection-status-line"
    />
  )
}

const meta = {
  title: 'Chat/Connection status',
  component: UserMessageDeliveryStatus,
  args: { state: 'queued', agentName: 'Mia', latest: true },
} satisfies Meta<typeof UserMessageDeliveryStatus>

export default meta
type Story = StoryObj<typeof meta>

export const Queued: Story = {}
export const Received: Story = { args: { state: 'received' } }
export const Working: Story = { args: { state: 'working' } }
export const Failed: Story = { args: { state: 'failed' } }
export const UnsavedChat: Story = { args: { state: 'unsaved' } }

export const PausedAnswer: Story = {
  render: () => <AssistantConnectionStatus state="paused" agentName="Mia" />,
}

export const UnfinishedAnswer: Story = {
  render: () => <AssistantConnectionStatus state="unfinished" agentName="Mia" />,
}

export const DeviceOffline: Story = {
  render: () => <ConnectionLine state="offline" />,
}

export const OmnipusUnreachable: Story = {
  render: () => <ConnectionLine state="unreachable" />,
}

export const StoppedTrying: Story = {
  render: () => <ConnectionLine state="gave_up" />,
}

export const StoppedTryingOffline: Story = {
  render: () => <ConnectionLine state="gave_up_offline" />,
}

export const CaughtUp: Story = {
  render: () => <ConnectionLine state="back" />,
}
