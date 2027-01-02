/**
 * AutoApproveAskList — the collapsed "Always asks when set to Ask" list on the
 * Auto-approve card (SecuritySection.tsx::AutoApproveControl).
 *
 * It names exactly the tools the server labels `asks` or `asks_in_chats`
 * (ToolRegistryEntry.auto_approve): they change the setup, destroy something
 * or send an email, so they ask even with Auto-approve on. There is no second
 * list in the app. The heading names a condition, because a tool set to Allow
 * never asks.
 *
 * The tools are read when the list is opened, not with the page.
 */
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { fetchRegistryTools, type RegistryTool } from '@/lib/api'
import { humanizeToolName } from '@/lib/humanizeToolName'
import { ReadErrorCallout } from './ReadErrorCallout'

export function AutoApproveAskList({ defaultOpen = false }: { defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen)

  return (
    <div
      className="rounded-md border border-[var(--color-border)] overflow-hidden"
      data-testid="auto-approve-ask-list"
    >
      <DisclosureRow
        expanded={open}
        onExpandedChange={setOpen}
        expandable
        caretSize={12}
        data-testid="auto-approve-ask-list-trigger"
        className="w-full rounded-none px-[var(--space-2-5)] py-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] pointer-coarse:min-h-[var(--target-touch-minimum)]"
      >
        <span>Always asks when set to Ask</span>
        <span className="flex-1" aria-hidden="true" />
        <span className="text-[var(--color-muted)]">{open ? 'Hide list' : 'Show list'}</span>
      </DisclosureRow>

      {open && (
        <div className="px-[var(--space-2-5)] pb-[var(--space-2-5)] pt-[var(--space-1)] border-t border-[var(--color-border)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          <AskingTools />
        </div>
      )}
    </div>
  )
}

function AskingTools() {
  const { data, isLoading, isError, error, refetch, isFetching } = useQuery({
    queryKey: ['registry-tools'],
    queryFn: fetchRegistryTools,
  })

  if (isLoading) return <p role="status">Loading the list…</p>
  if (isError || !data) {
    return (
      <ReadErrorCallout
        title="The list could not be loaded"
        error={error}
        onRetry={() => void refetch()}
        retrying={isFetching}
        blocksSaving={false}
        data-testid="auto-approve-ask-list-error"
      />
    )
  }

  const asking = data
    .filter((tool) => tool.auto_approve === 'asks' || tool.auto_approve === 'asks_in_chats')
    .sort((a, b) => a.name.localeCompare(b.name))
  if (asking.length === 0) return <p>No tool always asks.</p>
  return (
    <ul className="list-disc list-inside space-y-[var(--space-1)]" data-testid="auto-approve-ask-list-content">
      {asking.map((tool) => (
        <li key={tool.name} className="wrap-anywhere">
          <AskingToolName tool={tool} />
          {tool.auto_approve === 'asks_in_chats' && ', in chats'}
        </li>
      ))}
    </ul>
  )
}

/** A connected service's action keeps its full name: that name also says which service it is. */
function AskingToolName({ tool }: { tool: RegistryTool }) {
  const raw = <span className="font-mono">{tool.name}</span>
  if (tool.source === 'mcp') return raw
  return <>{humanizeToolName(tool.name)} ({raw})</>
}
