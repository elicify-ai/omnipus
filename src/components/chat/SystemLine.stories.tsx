import '@/styles/globals.css'
import type { Meta, StoryObj } from '@storybook/react-vite'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { RoomWorkingLines } from '@/components/rooms/RoomWorkingLines'
import { useConnectionStore } from '@/store/connection'
import { ChatColumn } from './ChatColumn'
import { ChatNoticeLines } from './ConnectionStatus'
import { DelegationEventLine } from './DelegationEventLine'
import { GoalOutcomeRow } from './GoalOutcomeRow'
import { HelperEventRow } from './HelperEventRow'
import { ProviderRetryIndicator } from './ProviderRetryIndicator'
import { RateLimitIndicator } from './RateLimitIndicator'
import { SystemLine } from './SystemLine'
import { VirtualSystemMessageRow } from './SystemMessageRows'

const meta = { title: 'Chat/System line', parameters: { layout: 'fullscreen' } } satisfies Meta
export default meta
type Story = StoryObj<typeof meta>

const rows = ['The provider could not answer.', 'Your message is still available.', 'The provider could not answer.', 'Your message is still available.', 'Check the connection and then try once more.']
const longText = 'The migration plan is drafted, every table has a rollback step, and the archive retention and audit export questions are ready for you to review before any work begins. '
const nowrapWord = 'LongResourceIdentifier'.repeat(7)

export const Layout: Story = {
  render: () => (
    <ChatColumn inset={false}>
      {[1, 2, 5].flatMap((count) => [false, true].map((withAction) => {
        const id = `layout-${count}-${withAction ? 'action' : 'plain'}`
        return (
          <SystemLine
            key={id}
            line={{
              line_id: id,
              line_type: 'error',
              min_level: 'normal',
              text: rows.slice(0, count).join('\n'),
              action: withAction ? { kind: 'switch_model', label: 'Switch model', session_id: 'sample-chat' } : undefined,
            }}
            provenance="history"
            testId={id}
            textTestId={`${id}-text`}
            textLayout="wrap"
            onAction={() => {}}
          />
        )
      }))}
      <SystemLine
        line={{ line_id: 'natural-wrap', line_type: 'error', min_level: 'normal', text: longText.repeat(2).trim() }}
        provenance="history"
        testId="natural-wrap"
        textTestId="natural-wrap-text"
        button={{ label: 'Generate again', onClick: () => {}, tooltip: 'This may repeat work from the previous answer.' }}
      />
      <SystemLine
        line={{ line_id: 'long-word', line_type: 'info', min_level: 'normal', text: nowrapWord }}
        provenance="history"
        testId="long-word"
        textTestId="long-word-text"
        textLayout="wrap"
        button={{ label: 'Open settings', href: '#settings', onClick: () => {} }}
      />
    </ChatColumn>
  ),
}

function RhythmFixture() {
  const [picked, setPicked] = useState('None')
  return (
    <ChatColumn inset={false}>
      {/* Keep the same narrow sentence column even in the desktop viewport. */}
      <div className="mx-auto w-full max-w-72">
        <SystemLine
          line={{ line_id: 'wrap-action', line_type: 'info', min_level: 'normal', text: 'Connection lost.\nThe model could not keep working.' }}
          provenance="history"
          testId="wrap-action"
          textLayout="wrap"
          button={{ label: 'Open settings', href: '#settings', onClick: () => setPicked('Settings') }}
        />
        {['Upper', 'Lower'].map((name) => (
          <SystemLine
            key={name}
            line={{ line_id: name, line_type: 'error', min_level: 'normal', text: 'Connection lost.' }}
            provenance="history"
            testId={`neighbor-${name}`}
            button={{ label: 'Try again', onClick: () => setPicked(name) }}
          />
        ))}
        <output data-testid="picked-action">{picked}</output>
      </div>
    </ChatColumn>
  )
}

export const Rhythm: Story = { render: () => <RhythmFixture /> }

function CallersFixture() {
  const [dismissed, setDismissed] = useState(false)
  const [sentAt] = useState(() => Date.now())
  const timestamp = new Date(sentAt).toISOString()
  useEffect(() => {
    const { isConnected, reconnectPhase } = useConnectionStore.getState()
    useConnectionStore.setState({ isConnected: false, reconnectPhase: 'gave_up' })
    return () => useConnectionStore.setState({ isConnected, reconnectPhase })
  }, [])
  return (
    <ChatColumn inset={false}>
      {!dismissed && <RateLimitIndicator scope="agent" resource="tool_call" policyRule="hourly" tool={nowrapWord} retryAfterSeconds={90} onDismiss={() => setDismissed(true)} />}
      <ChatNoticeLines />
      <ProviderRetryIndicator provider="Example model provider" model="sample-model" attempt={2} maxAttempts={6} errorCode="rate_limited" sentAt={timestamp} receivedAt={timestamp} retryAt={new Date(sentAt + 90_000).toISOString()} />
      <DelegationEventLine event={{ id: 'delegation', sessionId: 'parent', kind: 'finished', at: sentAt, agentName: 'Mia', title: longText.trim(), childSessionId: 'helper' }} />
      <HelperEventRow messageId="helper" event={{ kind: 'finished', text: longText.repeat(2).trim(), helper_session_id: 'helper', created_at: timestamp }} />
      <GoalOutcomeRow outcome={{ goal_id: 'goal', goal_text: longText, ending: 'rounds_exhausted', rounds_used: 20, max_rounds: 20, ended_at: timestamp, judge_reason: longText }} />
      <VirtualSystemMessageRow message={{ id: 'system', agentId: 'mia', role: 'system', content: `${longText.trim()}\n${nowrapWord}`, timestamp, status: 'done' }} />
      <RoomWorkingLines roomId="room" workspace={undefined} groupCards={new Set()} agentName={() => 'Research assistant for archive and retention review'} memberStates={{ mia: { agent_id: 'mia', request_id: 'request', state: 'interrupted' }, jim: { agent_id: 'jim', request_id: 'other', state: 'working' } }} />
    </ChatColumn>
  )
}

const router = createRouter({ routeTree: createRootRoute({ component: CallersFixture }), history: createMemoryHistory({ initialEntries: ['/'] }) })
export const Callers: Story = { render: () => <RouterProvider router={router} /> }
