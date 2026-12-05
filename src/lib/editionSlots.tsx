// Edition mount slots: two empty extension points in existing screens.
//
// A build can add UI to the Connectors screen and to an agent's Tools &
// Permissions without changing either screen's file: it puts a module at
// src/editions/<name>/slots.tsx that exports the components to mount. The
// modules are found at build time. This repository has no src/editions/
// directory, so both slots render nothing and the screens are exactly as
// they are without them.
import type { ComponentType } from 'react'
import { ErrorBoundary } from '@/components/shared/ErrorBoundary'
import type { AgentToolsCfg } from '@/lib/api'

/**
 * Props of the Tools & Permissions slot: the same inputs as the MCP server
 * picker it sits beside, so a component mounted there reads and changes the
 * agent's MCP server bindings through the same handler.
 */
export interface ToolsAndPermissionsSlotProps {
  agentId: string | null
  mcpConfig: AgentToolsCfg['mcp']
  onMcpChange: (mcp: NonNullable<AgentToolsCfg['mcp']>) => void
  disabled: boolean
}

/** What a module at src/editions/<name>/slots.tsx may export. */
export interface EditionSlotModule {
  connectorsScreen?: ComponentType
  toolsAndPermissions?: ComponentType<ToolsAndPermissionsSlotProps>
}

export interface EditionSlots {
  ConnectorsScreenSlot: ComponentType
  ToolsAndPermissionsSlot: ComponentType<ToolsAndPermissionsSlotProps>
}

// Each mounted component gets its own error boundary: one that throws renders
// nothing in its place and is logged once, and the host screen and the slot's
// other components stay mounted. The fallback is an empty fragment, not null,
// because ErrorBoundary shows its own error panel when the fallback is null.
// The Tools & Permissions boundaries are keyed on the agent, so a component
// that threw for one agent is mounted afresh for the next.
const renderNothing = <></>

/**
 * Builds the two slots from a map of edition modules, mounting their
 * components in path order. With no module, or none exporting a slot's
 * component, that slot renders nothing. A component that throws renders
 * nothing.
 */
export function createEditionSlots(modules: Record<string, EditionSlotModule>): EditionSlots {
  const ordered = Object.keys(modules).sort().map((path) => modules[path])
  const connectorsScreen = ordered.flatMap((m) => (m.connectorsScreen ? [m.connectorsScreen] : []))
  const toolsAndPermissions = ordered.flatMap((m) => (m.toolsAndPermissions ? [m.toolsAndPermissions] : []))

  function ConnectorsScreenSlot() {
    if (connectorsScreen.length === 0) return null
    return (
      <>
        {connectorsScreen.map((Mounted, i) => (
          <ErrorBoundary key={i} fallback={renderNothing}>
            <Mounted />
          </ErrorBoundary>
        ))}
      </>
    )
  }

  function ToolsAndPermissionsSlot(props: ToolsAndPermissionsSlotProps) {
    if (toolsAndPermissions.length === 0) return null
    return (
      <>
        {toolsAndPermissions.map((Mounted, i) => (
          <ErrorBoundary key={`${i}:${props.agentId}`} fallback={renderNothing}>
            <Mounted {...props} />
          </ErrorBoundary>
        ))}
      </>
    )
  }

  return { ConnectorsScreenSlot, ToolsAndPermissionsSlot }
}

const editionModules = import.meta.glob<EditionSlotModule>('/src/editions/*/slots.tsx', { eager: true })

export const { ConnectorsScreenSlot, ToolsAndPermissionsSlot } = createEditionSlots(editionModules)
