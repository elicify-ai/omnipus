// Edition mount slots: two empty extension points in existing screens.
//
// A build can add UI to the Connectors screen and to an agent's Tools &
// Permissions without changing either screen's file: it puts a module at
// src/editions/<name>/slots.tsx that exports the components to mount under
// these fixed export keys:
//
//   connectorsScreen     mounted on the Connectors screen, above Email
//   toolsAndPermissions  mounted in an agent's Tools & Permissions, after the
//                        MCP server picker, with ToolsAndPermissionsSlotProps
//
// Any other export key is ignored, with a console warning in development. The
// modules are found at build time. This repository has no src/editions/
// directory, so both slots render nothing and the screens are exactly as they
// are without them.
//
// Errors. Each mounted component sits in its own ErrorBoundary. A component
// that throws while rendering, or in an effect or lifecycle method, renders
// nothing in its place; the error is logged once by the boundary and once
// through logError with the slot and the module's path, and the host screen
// and the slot's other components stay mounted. A boundary does not catch an
// error thrown in an event handler or in asynchronous code (a timer, a
// promise, anything after an await), so an edition component handles those
// itself. A module that throws while it loads is not contained at all: the
// modules are imported eagerly, so it stops the app from starting.
import type { ComponentType } from 'react'
import { ErrorBoundary } from '@/components/shared/ErrorBoundary'
import type { AgentToolsCfg } from '@/lib/api'
import { logError } from '@/lib/telemetry'

/**
 * An agent's MCP config, the value the MCP server picker edits. Exported here
 * so an edition module need not import the API module.
 */
export type EditionMcpConfig = NonNullable<AgentToolsCfg['mcp']>

/**
 * Props of the Tools & Permissions slot: the inputs of the MCP server picker
 * it sits beside. The slot is also mounted when the engine's MCP server list
 * fails to load and the picker is replaced by an error, because a component
 * mounted here does not get its content from that list; the same `disabled`
 * and save rules apply.
 */
export interface ToolsAndPermissionsSlotProps { // not-wire-format: React props passed to a compiled-in component, never sent between gateway and SPA
  /** The agent being edited. The slot is not mounted without one. */
  agentId: string
  /** The agent's current MCP config, or undefined when it has none. */
  mcpConfig: EditionMcpConfig | undefined
  /**
   * Replaces the agent's whole MCP config with the value given, as the picker
   * does; it does not merge, so build the new value from `mcpConfig`. The
   * change is saved like a picker edit, and ignored while `disabled`.
   */
  onMcpChange: (mcp: EditionMcpConfig) => void
  /** True until the agent's tools have loaded, or when its MCP servers are not editable. */
  disabled: boolean
}

/** What a module at src/editions/<name>/slots.tsx may export. */
export interface EditionSlotModule { // not-wire-format: shape of a compiled-in module's exports, never sent between gateway and SPA
  connectorsScreen?: ComponentType
  toolsAndPermissions?: ComponentType<ToolsAndPermissionsSlotProps>
}

export interface EditionSlots { // not-wire-format: map of compiled-in components held in memory, never sent between gateway and SPA
  ConnectorsScreenSlot: ComponentType
  ToolsAndPermissionsSlot: ComponentType<ToolsAndPermissionsSlotProps>
}

const slotExportKeys = ['connectorsScreen', 'toolsAndPermissions']

// A boundary's fallback is an empty fragment, not null, because ErrorBoundary
// shows its own error panel when the fallback is null.
const renderNothing = <></>

/**
 * Builds the two slots from a map of edition modules, mounting their
 * components in path order. With no module, or none exporting a slot's
 * component, that slot renders nothing. The Tools & Permissions components
 * are keyed on the agent, so each is mounted afresh when another agent is
 * opened: local state does not carry over between agents, and a component
 * that threw for one agent renders again for the next.
 */
export function createEditionSlots(modules: Record<string, EditionSlotModule>): EditionSlots {
  const paths = Object.keys(modules).sort()
  if (import.meta.env.DEV) {
    for (const path of paths) {
      for (const key of Object.keys(modules[path])) {
        if (!slotExportKeys.includes(key)) {
          console.warn(
            `[editionSlots] ${path} exports "${key}", which is not a slot and is ignored; the slot export keys are ${slotExportKeys.join(' and ')}.`,
          )
        }
      }
    }
  }
  const connectorsScreen = paths.flatMap((path) => {
    const Mounted = modules[path].connectorsScreen
    return Mounted ? [{ path, Mounted }] : []
  })
  const toolsAndPermissions = paths.flatMap((path) => {
    const Mounted = modules[path].toolsAndPermissions
    return Mounted ? [{ path, Mounted }] : []
  })
  const report = (slot: keyof EditionSlotModule, path: string) => (error: Error) =>
    logError({ event: 'editionSlotError', slot, module: path, message: error.message })

  function ConnectorsScreenSlot() {
    if (connectorsScreen.length === 0) return null
    return (
      <>
        {connectorsScreen.map(({ path, Mounted }) => (
          <ErrorBoundary key={path} fallback={renderNothing} onError={report('connectorsScreen', path)}>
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
        {toolsAndPermissions.map(({ path, Mounted }) => (
          <ErrorBoundary
            key={`${path}:${props.agentId}`}
            fallback={renderNothing}
            onError={report('toolsAndPermissions', path)}
          >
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
