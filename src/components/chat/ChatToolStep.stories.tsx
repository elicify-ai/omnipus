import '@/styles/globals.css'
import type { Meta, StoryObj } from '@storybook/react-vite'
import type { ToolCall } from '@/lib/api'
import { groupToolSteps, stepCallSpan } from './tools/ChatToolStep'
import { GenericToolCall } from './tools/GenericToolCall'

/** #2313: the Step line of a reply at Normal, with the real compact rows. No play(), like the tool blocks. */
const meta = {
  title: 'Chat/Step',
  parameters: { layout: 'padded' },
} satisfies Meta
export default meta
type Story = StoryObj

const call = (id: string, tool: string, fields: Partial<ToolCall>): ToolCall => ({ id, tool, params: {}, status: 'success', ...fields })

const READ = call('read', 'list_skills', {
  activity_description: 'Read the list of imported documents', started_at: '2026-12-29T10:00:00.000Z', duration_ms: 1400,
})
const MOVE = call('move', 'recall_memory', {
  activity_description: 'Move the imported documents under the client project', started_at: '2026-12-29T10:00:01.500Z', duration_ms: 4700,
})

function Step({ calls }: { calls: ToolCall[] }) {
  return <>{groupToolSteps([calls.map((item) => ({
    key: item.id,
    node: (
      <GenericToolCall
        toolName={item.tool} args={item.params} result={item.result} error={item.error} isError={item.status === 'error'}
        status={item.status === 'running' ? { type: 'running' }
          : item.status === 'cancelled' ? { type: 'incomplete', reason: 'cancelled' } : { type: 'complete' }}
      />
    ),
    call: {
      tool: item.tool, activityDescription: item.activity_description, span: stepCallSpan(item), result: item.result,
      error: item.error, running: item.status === 'running', failed: item.status === 'error',
    },
  }))])[0]}</>
}

export const Running: Story = {
  render: () => <Step calls={[READ, { ...MOVE, status: 'running', duration_ms: undefined }]} />,
}

export const Finished: Story = { render: () => <Step calls={[READ, MOVE]} /> }

export const Failed: Story = {
  render: () => <Step calls={[READ, { ...MOVE, status: 'error', error: 'The client project folder is missing.' }]} />,
}

export const Stopped: Story = { render: () => <Step calls={[READ, { ...MOVE, status: 'cancelled' }]} /> }

export const OlderChat: Story = {
  render: () => <Step calls={[call('read', 'list_skills', {}), call('move', 'recall_memory', {})]} />,
}
