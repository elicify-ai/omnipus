// useExternalServices — the External tools tab's service management (spec
// User Story 8, S-59 to S-63): Add service, and on each service group header
// the on/off switch (acts at once), Test, Edit and Remove; a service that
// cannot connect shows its reason with Retry and Edit. Adding and editing use
// McpServerModal, whose local-program confirm is the S-63 dialog.

import { useId, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleNotch, PencilSimple, PlugsConnected, Plus, Trash } from '@phosphor-icons/react'
import {
  deleteMcpServer, fetchMcpServers, finishMcpServerRemoval, isApiError, MCP_SERVER_CONFIGURED_CODE,
  MCP_SERVER_REMOVAL_UNFINISHED_CODE, testMcpServer, updateMcpServer, type McpServer,
} from '@/lib/api'
import { Button } from '@/components/ui/button'
import { Callout, CalloutActions, CalloutDescription } from '@/components/ui/callout'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { IconButton } from '@/components/ui/icon-button'
import { Switch } from '@/components/ui/switch'
import { parseServerErrorField } from '@/lib/api-error'
import { useDevModeBypassKnown } from '@/hooks/useDevModeBypassKnown'
import { useUiStore } from '@/store/ui'
import { McpServerModal } from './McpServerModal'
import { PROSE_MEASURE } from './skillsToolsModel'

/** The group id the catalog gives a service's tools (skillsToolsModel::toolItems). */
export function serviceGroupId(serverId: string): string {
  return `mcp:${serverId}`
}

const ICON_CLASS = 'h-7 w-7 text-[var(--color-muted)] pointer-coarse:min-h-[var(--target-touch-minimum)] pointer-coarse:min-w-[var(--target-touch-minimum)]'

/**
 * The service switch keeps its small track, and on a touch screen its tap area
 * grows to 44 x 44 around it (the kit's [data-ds-action]::before expander).
 * The kit leaves the spacing to the consumer ("Consumers must leave enough
 * space between controls for these regions not to overlap", library.css), so
 * this header adds space on both sides of the switch on touch only: at a 12 px
 * root the area reaches 8.5 px past the track, and the space here is 16 px to
 * the header button and 12 px to Test. FR-051 (spec line 3158); CA ruling
 * decisions/2026-12-04-ca-2051-s03-s68-readings.md, overlap addendum, option B.
 */
const SWITCH_CLASS = 'pointer-coarse:mx-[var(--space-2)]'

function reasonOf(err: unknown): string {
  if (isApiError(err)) return err.userMessage
  return err instanceof Error ? err.message : String(err)
}

/** For a 5xx the server names what went wrong; the general text would hide it. */
function serverReasonOf(err: unknown): string {
  const named = isApiError(err) && err.isServerError() ? parseServerErrorField(err.body) : undefined
  return (named || reasonOf(err)).replace(/\.+$/, '')
}

const removalTopic = (serverId: string) => `mcp-server-removal:${serverId}`

/** The id is in use again, so an older removal message with Retry must not stay on the screen. */
function closeRemovalMessages({ id }: McpServer): void {
  const { toasts, removeToast } = useUiStore.getState()
  for (const toast of toasts) if (toast.topic === removalTopic(id)) removeToast(toast.id)
}

export function useExternalServices(disabled: boolean) {
  const client = useQueryClient()
  const addToast = useUiStore((s) => s.addToast)
  const { known } = useDevModeBypassKnown()
  const bypassNoteId = useId()
  const writesDisabled = disabled || known
  const describedBy = known ? bypassNoteId : undefined
  const serversQuery = useQuery({ queryKey: ['mcp-servers'], queryFn: fetchMcpServers })
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<McpServer | null>(null)
  const [removing, setRemoving] = useState<McpServer | null>(null)
  const [testing, setTesting] = useState<ReadonlySet<string>>(() => new Set())

  // The older rows stay readable, but a service can have been removed and added again since.
  const rowsDisabled = writesDisabled || serversQuery.isError
  const servers = serversQuery.data ?? []
  const byGroup = new Map(servers.map((server) => [serviceGroupId(server.id), server]))

  // A service change reconnects it on the server, which changes the tool
  // lists every screen reads (mirrors McpServerModal's add/edit refresh).
  const refresh = () => {
    void client.invalidateQueries({ queryKey: ['mcp-servers'] })
    void client.invalidateQueries({ queryKey: ['registry-tools'] })
    void client.invalidateQueries({ queryKey: ['agent-tools'] })
    void client.invalidateQueries({ queryKey: ['tools'] })
  }

  const toggle = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) => updateMcpServer(id, { enabled }),
    onSuccess: refresh,
    onError: (err: unknown, { enabled }) => {
      addToast({ message: `Could not turn the service ${enabled ? 'on' : 'off'}: ${reasonOf(err).replace(/\.+$/, '')}.`, variant: 'error' })
    },
  })

  // The message stays until it is used or closed: the service can be gone from
  // the list already, and then only this message can finish its removal.
  const offerFinish = (server: McpServer, err: unknown) => {
    addToast({
      message: `Removing ${server.name} did not finish: ${serverReasonOf(err)}.`,
      variant: 'error',
      duration: 0,
      topic: removalTopic(server.id),
      action: { label: 'Retry', onClick: () => finish.mutate(server) },
    })
  }

  const remove = useMutation({
    mutationFn: (server: McpServer) => deleteMcpServer(server.id),
    // Not repeated by itself: a failed answer can come after the service is
    // already gone, and each attempt can take over a minute.
    retry: false,
    onSettled: refresh,
    onSuccess: (_answer, server) => {
      addToast({ message: `Removed ${server.name}.`, variant: 'success' })
    },
    onError: (err: unknown, server) => {
      if (isApiError(err) && err.isNotFound()) {
        addToast({ message: `${server.name} was already removed.`, variant: 'success' })
      } else if (isApiError(err) && err.code === MCP_SERVER_REMOVAL_UNFINISHED_CODE) {
        offerFinish(server, err)
      } else {
        // Whether the service is gone is not known here; the list that is read now shows it.
        // No Retry: later it could remove a service that was added again under this id.
        addToast({ message: `Removing ${server.name} did not finish: ${serverReasonOf(err)}.`, variant: 'error' })
      }
    },
  })

  // The message it is started from can be old: a service with this id may have
  // been added since, here, in another tab or by an agent. The server refuses then.
  const finish = useMutation({
    mutationFn: (server: McpServer) => finishMcpServerRemoval(server.id),
    retry: false,
    onSettled: refresh,
    onSuccess: (_answer, server) => {
      addToast({ message: `Removed ${server.name}.`, variant: 'success' })
    },
    onError: (err: unknown, server) => {
      if (isApiError(err) && err.code === MCP_SERVER_CONFIGURED_CODE) {
        addToast({
          message: `Nothing was removed, because ${server.name} is in the list again. To remove it, use its Remove button.`,
          variant: 'default',
        })
        return
      }
      offerFinish(server, err)
    },
  })

  const test = async (server: McpServer) => {
    setTesting((current) => new Set(current).add(server.id))
    try {
      const result = await testMcpServer(server.id)
      refresh()
      if (result.success) {
        const count = result.tool_count ?? 0
        addToast({ message: `${server.name} connected: ${count} tool${count === 1 ? '' : 's'}.`, variant: 'success' })
      } else {
        addToast({ message: `${server.name} did not connect: ${result.message}`, variant: 'error' })
      }
    } catch (err) {
      addToast({ message: `Could not test ${server.name}: ${reasonOf(err).replace(/\.+$/, '')}.`, variant: 'error' })
    } finally {
      setTesting((current) => {
        const next = new Set(current)
        next.delete(server.id)
        return next
      })
    }
  }

  const edit = (server: McpServer | null) => {
    setEditing(server)
    setModalOpen(true)
  }

  const extraGroups = servers.map((server) => ({ id: serviceGroupId(server.id), label: server.id }))

  const controls = (groupId: string): ReactNode => {
    const server = byGroup.get(groupId)
    if (!server) return null
    const on = server.enabled !== false
    const isTesting = testing.has(server.id)
    return (
      <div className="flex min-w-0 max-w-full flex-col items-end">
        <div className="flex shrink-0 items-center gap-[var(--space-1)]">
          {/* UI states, External tools Partial: said in the header, so it shows while the group is closed. */}
          {server.status !== 'connected' && (
            <span className="text-[length:var(--type-caption-size)] text-[var(--color-warning)]">Not connected</span>
          )}
          <Switch
            checked={on}
            disabled={rowsDisabled || toggle.isPending}
            onCheckedChange={(checked) => toggle.mutate({ id: server.id, enabled: checked })}
            aria-label={`${server.name} on`}
            aria-describedby={describedBy}
            data-testid={`service-switch-${server.id}`}
            className={SWITCH_CLASS}
          />
          <IconButton
            aria-label={`Test ${server.name}`}
            aria-describedby={describedBy}
            disabled={rowsDisabled || isTesting}
            onClick={() => void test(server)}
            className={ICON_CLASS}
          >
            {isTesting ? <CircleNotch size={14} className="animate-spin" /> : <PlugsConnected size={14} />}
          </IconButton>
          <IconButton aria-label={`Edit ${server.name}`} aria-describedby={describedBy} disabled={rowsDisabled} onClick={() => edit(server)} className={ICON_CLASS}>
            <PencilSimple size={14} />
          </IconButton>
          <IconButton aria-label={`Remove ${server.name}`} aria-describedby={describedBy} disabled={rowsDisabled} onClick={() => setRemoving(server)} className={ICON_CLASS}>
            <Trash size={14} />
          </IconButton>
        </div>
        {server.command && !server.url && (
          // Keep the live region mounted before testing. Wrap under the controls without widening their row.
          <p
            role="status"
            data-testid={isTesting ? `service-starting-${server.id}` : undefined}
            className="w-0 min-w-full empty:absolute text-right text-[length:var(--type-caption-size)] text-[var(--color-muted)]"
          >
            {isTesting ? 'Starting. The first download can take up to 2 minutes.' : ''}
          </p>
        )}
      </div>
    )
  }

  const notice = (groupId: string): ReactNode => {
    const server = byGroup.get(groupId)
    if (!server || server.status !== 'error') return null
    return (
      <Callout variant="error" className="my-[var(--space-2)]">
        <CalloutDescription className={PROSE_MEASURE}>{server.status_reason ?? `${server.name} cannot connect.`}</CalloutDescription>
        <CalloutActions>
          <Button size="sm" variant="outline" aria-describedby={describedBy} disabled={rowsDisabled || testing.has(server.id)} onClick={() => void test(server)}>Retry</Button>
          <Button size="sm" variant="ghost" aria-describedby={describedBy} disabled={rowsDisabled} onClick={() => edit(server)}>Edit</Button>
        </CalloutActions>
      </Callout>
    )
  }

  const addButton = (
    <Button size="sm" variant="outline" aria-describedby={describedBy} disabled={writesDisabled} className="gap-[var(--space-1)] pointer-coarse:min-h-[var(--target-touch-minimum)]" onClick={() => edit(null)}>
      <Plus size={13} aria-hidden="true" />
      Add service
    </Button>
  )

  const bypassNote = (
    <div id={bypassNoteId} aria-live="polite" className="empty:absolute">
      {known && (
        <p
          data-testid="mcp-bypass-unavailable-note"
          className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] italic"
        >
          Not available while development-mode bypass is active.
        </p>
      )}
    </div>
  )

  const dialogs = (
    <>
      <McpServerModal
        open={modalOpen}
        onOpenChange={(open) => {
          setModalOpen(open)
          if (!open) setEditing(null)
        }}
        initialServer={editing ?? undefined}
        onAdded={closeRemovalMessages}
      />
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(open) => { if (!open) setRemoving(null) }}
        title={removing ? `Remove ${removing.name}?` : 'Remove service?'}
        description="Remove this service? Agents that use it lose its tools."
        confirmLabel="Remove"
        destructive
        onConfirm={() => {
          const server = removing
          setRemoving(null)
          if (server) remove.mutate(server)
        }}
      />
    </>
  )

  return { serversQuery, extraGroups, controls, notice, addButton, bypassNote, dialogs }
}
