import { useCallback, useEffect, useRef, useState } from 'react'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type {
  PanelContentProps,
  PanelContext,
  WorkspacePanelContext,
} from '@/components/panel-shell/types'
import { LibraryExplorer, type LibraryAddress } from './LibraryExplorer'
import { usePlainLibraryWorkspaceResolution } from './useLibraryWorkspaceResolution'

export interface LibraryPanelProps {
  shellProps?: PanelContentProps
}

function asWorkspaceContext(context: PanelContext | null): WorkspacePanelContext | null {
  return context !== null && context.sessionId === undefined ? context : null
}

function asLibraryAddress(context: WorkspacePanelContext): LibraryAddress {
  return {
    workspaceId: context.workspaceId,
    path: context.path,
  }
}

/**
 * The Library content shared by the docked shell and its chrome-less route.
 *
 * Both presentations drive the explorer in its ADDRESSED mode, so the docked
 * Library opens at the path it was given (a chat link, "Open in Library" on a
 * sent file or on a saved mail attachment) instead of the workspace root
 * (chat-links spec FR-007, BS-1.17). Docked, every `openPanel('library', …)`
 * re-addresses the explorer — `panelIntentRevision` is part of the key — so a
 * second click on the same link brings the user back to that file even after
 * they browsed elsewhere. The explorer's own navigation is reported back
 * through `onAddressChange` and stays local until the next supplied context.
 *
 * #2082: a context that names no workspace opens the active workspace, else
 * the default, else the first (FR-003) — resolved here so the explorer is
 * mounted on that workspace, and never written into the workspaces store
 * (the Library does not choose the chat). Until the list answers, the
 * explorer gets no workspace and shows its own loading or error state.
 */
export function LibraryPanel({ shellProps }: LibraryPanelProps = {}) {
  const activePanel = useUiStore((state) => state.activePanel)
  const panelIntentRevision = useUiStore((state) => state.panelIntentRevision)
  const fullscreen = shellProps?.presentation === 'fullscreen'
  const suppliedContext = asWorkspaceContext(
    shellProps?.context ?? (activePanel?.id === 'library' ? activePanel.context : null),
  )
  const [currentContext, setCurrentContext] = useState<WorkspacePanelContext>(() =>
    suppliedContext ?? {},
  )
  const suppliedKey = suppliedContext
    ? JSON.stringify([fullscreen ? 0 : panelIntentRevision, suppliedContext.workspaceId, suppliedContext.path])
    : ''
  const activeWorkspaceId = useWorkspacesStore((state) => state.activeWorkspaceId)
  const needsResolution = suppliedContext !== null && !suppliedContext.workspaceId && activeWorkspaceId === null
  const workspaceList = usePlainLibraryWorkspaceResolution(null, { enabled: needsResolution })
  const resolvedWorkspaceId =
    activeWorkspaceId ??
    (needsResolution && workspaceList.status === 'ready' ? workspaceList.resolution.workspaceId ?? undefined : undefined)
  const lastSuppliedKeyRef = useRef(suppliedKey)
  // The open the current context came from, applied in the SAME update as the
  // context, so the explorer receives the new address and its refresh key in
  // one render (its refresh-on-open reads the address it was opened on).
  const [appliedRevision, setAppliedRevision] = useState(panelIntentRevision)

  useEffect(() => {
    if (!suppliedContext) return
    if (lastSuppliedKeyRef.current === suppliedKey) return
    lastSuppliedKeyRef.current = suppliedKey
    setCurrentContext(suppliedContext)
    setAppliedRevision(panelIntentRevision)
  }, [suppliedContext, suppliedKey, panelIntentRevision])

  const getExpandContext = useCallback(() => currentContext, [currentContext])
  useEffect(() => {
    const register = shellProps?.registerExpandContext
    if (!register) return undefined
    register(getExpandContext)
    return () => register(null)
  }, [getExpandContext, shellProps?.registerExpandContext])

  if (!suppliedContext) return null
  if (shellProps?.presentation === 'docked' && activePanel?.id !== 'library') return null

  const updateAddress = (next: LibraryAddress) => setCurrentContext({
    workspaceId: next.workspaceId,
    path: next.path,
  })
  const shownAddress: LibraryAddress = {
    ...asLibraryAddress(currentContext),
    workspaceId: currentContext.workspaceId ?? resolvedWorkspaceId,
  }
  const mountWorkspaceId = suppliedContext.workspaceId ?? resolvedWorkspaceId
  const explorer = fullscreen
    ? (
        <LibraryExplorer
          address={shownAddress}
          onAddressChange={updateAddress}
          layout="split"
          className="h-full"
        />
      )
    : (
        <LibraryExplorer
          key={mountWorkspaceId ?? 'unresolved'}
          initialWorkspaceId={mountWorkspaceId}
          address={shownAddress}
          onAddressChange={updateAddress}
          // Every openPanel refreshes the Library data before "not found" is
          // decided (UAT R2: a file an agent just wrote).
          refreshKey={appliedRevision}
          onWorkspaceChange={(workspaceId) => {
            setCurrentContext((current) => ({
              ...current,
              workspaceId: workspaceId ?? undefined,
            }))
          }}
          onSelectionChange={({ path }) => {
            setCurrentContext((current) => ({
              ...current,
              path: path ?? undefined,
            }))
          }}
        />
      )
  const Root = shellProps ? 'div' : 'aside'

  return (
    <Root
      data-testid={shellProps?.presentation === 'fullscreen' ? 'library-panel-fullscreen' : 'library-panel-docked'}
      aria-label="Library panel"
      className="flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden bg-[var(--color-surface-0)]"
    >
      {explorer}
    </Root>
  )
}
