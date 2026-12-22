// resolveLibraryWorkspace — which workspace the Library shows (epic #2082).
//
// The Library shows exactly one workspace (decisions/2026-12-04-ca-library-
// workspace-bound.md ruling 1). This pure helper answers WHICH one; it never
// writes the workspaces store (FR-003: the Library must not change the active
// workspace by itself).
//
//   - a requested/active id that is in the list -> that workspace;
//   - an id that is NOT in the list -> unknown, with the id, and no fallback
//     (US-7, FR-012/FR-013: ids are matched exactly, never repaired);
//   - no id (null or '') -> the is_default workspace, else the first one,
//     the same order as DefaultWorkspaceRedirect (US-6), archived ones
//     skipped;
//   - no workspaces at all -> null (the plain "No workspace yet" state).

import type { Workspace } from '@/lib/api'

export interface LibraryWorkspaceResolution {
  /** The workspace the Library must show; null for the empty state or an unknown id. */
  workspaceId: string | null
  /** True when the requested id is not in the list: nothing may switch. */
  unknown: boolean
  /** The id that could not be found; set only when `unknown` is true. */
  requestedId?: string
}

/**
 * The fallback workspace when none is requested: is_default, then the first.
 * Archived workspaces are known (a link may name one) but never the fallback.
 */
export function defaultLibraryWorkspaceId(workspaces: readonly Workspace[]): string | null {
  const open = workspaces.filter((w) => w.status !== 'archived')
  return (open.find((w) => w.is_default) ?? open[0])?.id ?? null
}

export function resolveLibraryWorkspace(
  requestedWorkspaceId: string | null | undefined,
  workspaces: readonly Workspace[],
): LibraryWorkspaceResolution {
  if (requestedWorkspaceId) {
    if (workspaces.some((w) => w.id === requestedWorkspaceId)) {
      return { workspaceId: requestedWorkspaceId, unknown: false }
    }
    return { workspaceId: null, unknown: true, requestedId: requestedWorkspaceId }
  }
  return { workspaceId: defaultLibraryWorkspaceId(workspaces), unknown: false }
}
