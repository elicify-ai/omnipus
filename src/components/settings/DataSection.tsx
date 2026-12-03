import { useState, useEffect, useRef } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ReadErrorCallout } from './ReadErrorCallout'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { Database, Trash } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { Separator } from '@/components/ui/separator'
import {
  fetchStorageStats,
  clearAllSessions,
  getErrorMessage,
} from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { settingsRow } from './settingsSections'
import { useReturnFocus } from './useReturnFocus'
import { currentIdentityMode } from '@/lib/api/identityMode'
import type { ExportImportSearch } from '@/routes/_app/export-import'

// The two addresses of B7S-01. `scope=everything` (Export with Everything
// chosen) and `mode=replace` (Import with Replace pre-chosen, founder Q126 B,
// a front-end default only per the CA) join the /export-import address
// validator with FE1's route change in #1094; until then the route type knows
// neither, so both are typed through the route's own search type here.
const BACKUP_SEARCH = { wizard: 'export', step: 'choose', scope: 'everything' } as unknown as ExportImportSearch
const RESTORE_SEARCH = { wizard: 'import', mode: 'replace' } as unknown as ExportImportSearch

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

export function DataSection() {
  // FR-069: focus returns to the control that opened the dialog.
  const clearFocus = useReturnFocus()
  const { addToast } = useUiStore()
  const queryClient = useQueryClient()
  const [clearConfirmOpen, setClearConfirmOpen] = useState(false)
  const navigate = useNavigate()
  // Backup and restore (founder Q109 A, #1094 B7S-01/02): self-hosted only.
  const selfHosted = currentIdentityMode() === 'local'

  const {
    data: stats,
    isLoading: statsLoading,
    isError: statsError,
    error: statsReadError,
    refetch: refetchStats,
    isFetching: statsFetching,
  } = useQuery({
    queryKey: ['storage-stats'],
    queryFn: fetchStorageStats,
  })

  // Task 3 fix: fetchStorageStats()'s `warnings` field (non-fatal per-agent
  // collection errors — the stats are still a PARTIAL result) was previously
  // discarded. Apply the same warnings→toast treatment already established
  // in this file for clearAllSessions' onSuccess below. This is a query (not
  // a mutation), so it's driven by an effect with a ref-guard: warnings are
  // re-delivered on every successful refetch (staleTime refresh, window
  // refocus, etc) and we only want to toast once per distinct warning set,
  // not spam the user on every background refetch.
  const lastStorageWarningsRef = useRef<string | null>(null)
  useEffect(() => {
    const warnings = stats?.warnings
    if (!warnings || warnings.length === 0) {
      lastStorageWarningsRef.current = null
      return
    }
    const key = warnings.join('\n')
    if (lastStorageWarningsRef.current === key) return
    lastStorageWarningsRef.current = key
    addToast({
      message: `Storage stats may be incomplete — ${warnings.length} store${warnings.length === 1 ? '' : 's'} could not be read. See logs for details.`,
      variant: 'warning',
    })
  }, [stats?.warnings, addToast])

  const { mutate: doClearSessions, isPending: isClearing } = useMutation({
    mutationFn: clearAllSessions,
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: ['storage-stats'] })
      if (res.warnings && res.warnings.length > 0) {
        addToast({
          message: `Chat history was cleared, but ${res.warnings.length} could not be removed. The gateway log names them.`,
          variant: 'warning',
        })
      } else {
        addToast({ message: 'All chat history was cleared.', variant: 'success' })
      }
      setClearConfirmOpen(false)
    },
    onError: (err: unknown) => addToast({ message: getErrorMessage(err, 'Clear failed'), variant: 'error' }),
  })

  return (
    <div className="space-y-[var(--space-4)]" {...settingsRow('Storage')}>
      <div className="flex items-center justify-between">
        <div>
          <h3 className="font-headline font-bold text-base text-[var(--color-secondary)]">Storage</h3>
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
            What Omnipus stores on this computer.
          </p>
        </div>
      </div>

      {/* Storage stats */}
      <section className="space-y-[var(--space-2)]">
        {/* FR-066: the counts show their own error; retention still saves. */}
        {statsError && (
          <ReadErrorCallout
            title="Failed to load the storage counts"
            error={statsReadError}
            onRetry={() => void refetchStats()}
            retrying={statsFetching}
            blocksSaving={false}
            data-testid="storage-stats-load-error"
          />
        )}
        {/* B7S-07 (grill B7-11): the loading line covers only the storage
            counts; the rest of the section does not wait for them. */}
        {statsLoading && <p role="status" className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">Loading storage…</p>}
        <div className="grid grid-cols-3 gap-[var(--space-2-5)]">
          <StatBox
            icon={<Database size={16} />}
            label="Workspace"
            value={stats ? formatBytes(stats.workspace_size_bytes) : '—'}
          />
          <StatBox
            label="Sessions"
            value={stats?.session_count.toString() ?? '—'}
          />
          <StatBox
            label="Memory entries"
            value={stats?.memory_entry_count.toString() ?? '—'}
          />
        </div>
      </section>

      {/* Backup and restore (founder Q109 A, #1094 B7S-01, CA F1): two buttons
          that only open Export with Everything chosen, or Import. No route,
          request or state of their own. */}
      {selfHosted && (
        <>
          <Separator />
          <section className="space-y-[var(--space-2-5)]" {...settingsRow('Backup and restore')}>
            <div>
              <h3 className="font-headline font-bold text-base text-[var(--color-secondary)]">Backup and restore</h3>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">
                Save your agents, workspaces, skills, MCP servers, memory and files to one file, or restore them from one. The file holds no stored keys, passwords or sign-ins. Text you wrote, such as instructions, notes and files, is copied as it is, so a key pasted into it goes too. This file is not a complete copy of the install. For a complete copy, stop Omnipus, then copy the data folder and any key file or channel database that is kept somewhere else. The steps are in Backup and restore in the Docker guide.
              </p>
            </div>
            <div className="flex flex-wrap gap-[var(--space-2)]">
              <Button
                variant="outline"
                size="sm"
                onClick={() => void navigate({ to: '/export-import', search: BACKUP_SEARCH })}
              >
                Back up everything
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void navigate({ to: '/export-import', search: RESTORE_SEARCH })}
              >
                Restore from a backup
              </Button>
            </div>
          </section>
        </>
      )}

      <Separator />

      {/* Danger zone */}
      <section className="space-y-[var(--space-2-5)]">
        <h3 className="text-[length:var(--type-utility-xs-size)] font-semibold text-[var(--color-error)] uppercase tracking-wider">Danger Zone</h3>
        <Card className="border-[var(--color-error)]/30 p-[var(--space-3)] flex items-center justify-between" {...settingsRow('Clear all chat history')}>
          <div>
            <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">Chat history</p>
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Deletes every chat transcript. This cannot be undone.</p>
          </div>
          <Button
            variant="outline"
            size="sm"
            className="h-8 shrink-0 gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] border-[var(--color-error)]/40 hover:bg-[var(--color-error)]/10"
            onClick={() => setClearConfirmOpen(true)}
          >
            <Trash size={12} className="shrink-0" />
            Clear all chat history
          </Button>
        </Card>
      </section>

      {/* Clear sessions confirmation */}
      <Dialog open={clearConfirmOpen} onOpenChange={setClearConfirmOpen}>
        <DialogContent className="max-w-sm" onOpenAutoFocus={clearFocus.onOpenAutoFocus} onCloseAutoFocus={clearFocus.onCloseAutoFocus}>
          <DialogHeader>
            <DialogTitle className="font-headline text-base">Clear all chat history?</DialogTitle>
          </DialogHeader>
          <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)] py-[var(--space-2)]">
            Every chat transcript is deleted. This cannot be undone.
          </p>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setClearConfirmOpen(false)}>Cancel</Button>
            <Button
              size="sm"
              variant="destructive"
              onClick={() => doClearSessions()}
              disabled={isClearing}
            >
              {isClearing ? 'Clearing...' : 'Clear all'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function StatBox({
  label,
  value,
  icon,
}: {
  label: string
  value: string
  icon?: React.ReactNode
}) {
  return (
    <Card className="p-[var(--space-2-5)]">
      {icon && <div className="text-[var(--color-muted)] mb-[var(--space-1)]">{icon}</div>}
      <div className="font-headline font-bold text-base text-[var(--color-secondary)]">{value}</div>
      <div className="text-[length:var(--type-caption-size)] text-[var(--color-muted)] mt-[var(--space-0-5)]">{label}</div>
    </Card>
  )
}
