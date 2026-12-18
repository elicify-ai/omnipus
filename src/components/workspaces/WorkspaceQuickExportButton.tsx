// WorkspaceQuickExportButton — the outline Export button on a workspace's
// settings tab (spec-b6 B6W-21; FE1, epic #1094 landing 1). It opens the
// export screen as a pick with the workspace preselected (CA ruling 30; the
// screen ticks the workspace's Memory, Knowledge and Work files, ruling 53
// R2). Only in the self-hosted (local) edition, like the agent's Quick Export.
import { useNavigate } from '@tanstack/react-router'
import { Export } from '@phosphor-icons/react'
import { currentIdentityMode } from '@/lib/api/identityMode'
import { Button } from '@/components/ui/button'
import { EXPORT_IMPORT_PATH } from '@/components/export-import/shared'

export interface WorkspaceQuickExportButtonProps {
  workspace: { id: string; name: string }
}

export function WorkspaceQuickExportButton({ workspace }: WorkspaceQuickExportButtonProps) {
  const navigate = useNavigate()
  if (currentIdentityMode() !== 'local') return null
  return (
    <Button
      variant="outline"
      size="sm"
      aria-label={`Export ${workspace.name}`}
      className="gap-[var(--space-1)]"
      onClick={() =>
        void navigate({
          to: EXPORT_IMPORT_PATH,
          search: { wizard: 'export', scope: 'pick', preselect: `workspace:${workspace.id}` },
        })
      }
    >
      <Export size={14} aria-hidden="true" />
      Export
    </Button>
  )
}
