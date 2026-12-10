// itemTypeIcon — the one map from a package catalog kind to its icon (#1094 step 4;
// founder 4 Dec 2026 08:21Z: every type label carries its icon next to the word).
// Each icon is the one the app already uses for that thing elsewhere
// (table: FE1 icons-per-type note, 4 Dec 2026). Screen only: the icon is picked
// from the item's `kind`, already in PackageCatalog.items (CA ruling 68 (3)).
// Every export and import screen takes its type icons from here; no screen keeps its own map.
import { Books, Brain, Buildings, FolderOpen, HardDrives, PuzzlePiece, Robot, type Icon } from '@phosphor-icons/react'

const ICONS: ReadonlyMap<string, Icon> = new Map<string, Icon>([
  ['workspace', Buildings], // Sidebar workspace rows, workspace tab bar
  ['agent', Robot], // Settings System agents, the default agent figure
  ['skill', PuzzlePiece], // Skills & Tools
  ['connector', HardDrives], // the MCP Servers tab (PlugsConnected is Connectors, the chat channels)
  ['agent_memory', Brain], // Agent memory and Shared memory alike: the agent Memory switch, Settings Memory & recap
  ['knowledge', Books], // knowledge bases in the Library
  ['work_files', FolderOpen], // the Library entry, where a workspace's files live
])

/** The icon for a catalog kind, or undefined for a kind this build does not know (kind is an open string). */
export function itemTypeIcon(kind: string): Icon | undefined {
  return ICONS.get(kind)
}
