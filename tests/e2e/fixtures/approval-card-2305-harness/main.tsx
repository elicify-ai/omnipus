// Test harness for tests/e2e/approval-card-2305.spec.ts: the REAL approval
// panel and approval store from this checkout's src/, with one synthetic
// approval frame per scene. Only the frame contents are made up.
import { createRoot } from 'react-dom/client'
import { ToolApprovalThreadTail } from '@/components/agents/ToolApprovalPanel'
import { useToolApprovalStore } from '@/store/toolApproval'
import { useSessionStore } from '@/store/session'
import '@/styles/globals.css'

declare global {
  interface Window {
    __buildId: string
  }
}

declare const __HARNESS_BUILD_ID__: string
window.__buildId = __HARNESS_BUILD_ID__

const TARGETS = Array.from(
  { length: 10 },
  (_, i) => `/srv/customer-archive/2025/quarter-${i + 1}/exports-and-reports`,
)

const LONG_COMMAND = Array.from({ length: 60 }, (_, i) =>
  i < 10
    ? `rm -rf ${TARGETS[i]}`
    : i === 58
      ? 'git reset --hard'
      : i === 59
        ? 'git clean -fd'
        : `echo "cleaned step ${i + 1}"`,
).join('\n')

const LONG_NOTE = [
  'This deletes outside the workspace, for good:',
  'Deleting these folders cannot be undone.',
  'Every folder below is removed from disk with everything inside it.',
  'No copy is kept by Omnipus or by the workspace.',
  'Check that no needed report or export lives in the folders below.',
  'The command then resets and cleans git work in the workspace.',
  'The reset discards staged and unstaged changes that were not committed.',
  'The clean removes untracked files from the working tree.',
  'Both git steps run after the folders above have been deleted.',
  'The server asks for approval before running this command.',
  'Each target below is one folder this command removes:',
  ...TARGETS.map((target) => `${target} (with everything in it)`),
  'This git command can throw work away for good: git reset --hard',
  'This git command can throw work away for good: git clean -fd',
].join('\n')

const SHORT_COMMAND = 'rm -rf /srv/old /srv/tmp && git reset --hard'
const SHORT_NOTE = [
  'This command deletes:',
  '/srv/old (with everything in it)',
  '/srv/tmp (with everything in it)',
  'It also throws away git work: git reset --hard',
].join('\n')

type SceneFrame = Record<string, unknown>

const ONCE = { offered_actions: ['allow_once', 'deny', 'cancel'], allow_durations: [] }

function frameFor(scene: string): SceneFrame {
  if (scene === 'destructive-long') {
    return {
      tool_name: 'bash',
      args: { command: LONG_COMMAND, adr092_kind: 'destructive', note: LONG_NOTE },
      segments: [
        {
          segment_index: 0,
          command_text: `rm -rf ${TARGETS[0]}`,
          resolved_binary: '/bin/rm',
          args: ['-rf', TARGETS[0]],
          classification: 'write',
          path: TARGETS[0],
          network_required: false,
          prefix_available: false,
        },
        {
          segment_index: 1,
          command_text: 'git reset --hard',
          resolved_binary: '/usr/bin/git',
          args: ['reset', '--hard'],
          classification: 'none',
          network_required: false,
          prefix_available: false,
        },
        {
          segment_index: 2,
          command_text: 'git clean -fd',
          resolved_binary: '/usr/bin/git',
          args: ['clean', '-fd'],
          classification: 'none',
          network_required: false,
          prefix_available: false,
        },
      ],
      ...ONCE,
    }
  }
  if (scene === 'destructive-short') {
    return {
      tool_name: 'bash',
      args: { command: SHORT_COMMAND, adr092_kind: 'destructive', note: SHORT_NOTE },
      ...ONCE,
    }
  }
  if (scene === 'ordinary') {
    return {
      tool_name: 'bash',
      args: { command: 'ls -la /srv/customer-archive/2025/quarter-1/exports-and-reports' },
      offered_actions: ['allow_once', 'allow_for', 'deny', 'cancel'],
      allow_durations: ['1h', '3h', '1d'],
      expires_in_ms: 600000,
    }
  }
  if (scene === 'skill') {
    return {
      tool_name: 'load_skill',
      args: { name: 'pdf' },
      skill: {
        key: 'pdf',
        name: 'pdf',
        display_name: 'PDF',
        revision: 'a'.repeat(64),
        unverified: false,
        open_checks: ['permission'],
      },
      offered_actions: ['approve_version', 'approve_version_allow_for', 'deny', 'cancel'],
      allow_durations: ['1h', '3h', '1d'],
    }
  }
  throw new Error(`unknown scene: ${scene}`)
}

const scene = new URLSearchParams(location.search).get('scene') ?? 'destructive-long'
useSessionStore.setState({ activeSessionId: 'run-chat', activeAgentId: 'mia' } as never)
useToolApprovalStore.getState().enqueue({
  type: 'tool_approval_required',
  approval_id: 'a1',
  tool_call_id: 'c1',
  turn_id: 't1',
  session_id: 'run-chat',
  root_session_id: 'run-chat',
  agent_id: 'mia',
  acting_agent_name: 'Mia',
  ...frameFor(scene),
} as never)

function App() {
  return (
    <div className="flex h-dvh flex-col overflow-hidden" data-scene={scene}>
      <div className="flex min-h-0 flex-1 flex-col" data-active-session-id="run-chat">
        <div
          className="flex-1 overflow-y-auto overscroll-contain pt-[var(--space-3)] pb-[var(--space-2)]"
          role="region"
          aria-label="Conversation history"
        >
          <div className="mx-auto w-full max-w-4xl px-[var(--space-3)]">
            <div className="mb-[var(--space-2)] flex justify-end">
              <p className="max-w-[85%] rounded-2xl bg-[var(--color-surface-2)] px-[var(--space-3)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                Run the command in the workspace.
              </p>
            </div>
            <div className="mb-[var(--space-2)] flex justify-start">
              <p className="max-w-[85%] rounded-2xl bg-[var(--color-surface-1)] px-[var(--space-3)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                Mia is waiting for your decision below.
              </p>
            </div>
          </div>
        </div>
        <ToolApprovalThreadTail />
        <div className="relative w-full">
          <div className="mx-auto w-full max-w-3xl px-[var(--space-3)] pt-[var(--space-2)] pb-[max(var(--space-2),env(safe-area-inset-bottom,var(--space-0)))]">
            <div
              data-testid="composer-card"
              className="rounded-2xl border border-[var(--color-border)] bg-[var(--color-surface-2)] overflow-hidden"
            >
              <div className="flex items-end gap-[var(--space-2)] p-[var(--space-2)]">
                <textarea
                  aria-label="Message input"
                  placeholder="Message Mia…"
                  rows={1}
                  readOnly
                  className="block w-full resize-none bg-transparent px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)] outline-none min-h-[24px] max-h-[200px] leading-6 overflow-hidden"
                />
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

createRoot(document.getElementById('root')!).render(<App />)
