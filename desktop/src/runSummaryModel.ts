import { toolName, type CapabilityReport, type CapabilityTool, type RowText } from './capabilities'
import type { Definition, NodeDef } from './editor/types'
import { verificationOf, type Verification } from './agentVerification'
import { settingsTool } from './settings/agentConfig'
import type { AgentRow, AgentSettings, RepositoryEntry } from './types'

// F2.14 requirement 11: the confirmation summary New run shows before an Agent graph starts.
// Pure: it joins the graph document, the engine's capability report, main's agent settings
// (names and set/not set only, ADR-0062) and the repository list. It decides nothing about
// whether the run may start; the engine checks every start again (ADR-0060 decision 4).

/** One Agent node: the distinct adapters it may run (several for a loop with tiers, in tier order), its workspace as written, the listed repository whose root equals it, and its isolation. */
export interface SummaryNode {
  node: string
  adapters: string[]
  workspace: string
  listed: RepositoryEntry | null
  isolation: 'shared' | 'worktree'
}

/** One adapter the graph names: its name, the engine's report row, main's row (environment names) and the badge source. */
export interface SummaryAdapter {
  id: string
  name: RowText['name']
  /** The report row as Settings shows it; null when the report was not read or has no row for the id. */
  tool: CapabilityTool | null
  /** Main's row for the adapter; null when main's view was not read or the table has no such adapter. */
  row: AgentRow | null
  verification: Verification
  nodes: string[]
}

export interface RunSummaryModel {
  adapters: SummaryAdapter[]
  nodes: SummaryNode[]
}

/** The adapters of the loop's tiers (F1.6b), else the one of the config; the engine accepts only one of the two. */
function adaptersOf(n: NodeDef): string[] {
  const tiers = n.loop?.tiers ?? []
  if (tiers.length > 0) return [...new Set(tiers.map((t) => t.adapter))]
  return [typeof n.config?.adapter === 'string' ? n.config.adapter : '']
}

/** The Agent nodes of the document, in file order. */
export function summaryNodes(def: Definition | null, repos: readonly RepositoryEntry[]): SummaryNode[] {
  return Object.entries(def?.nodes ?? {})
    .filter(([, n]) => n.type === 'agent')
    .map(([node, n]) => {
      const workspace = typeof n.config?.workspace === 'string' ? n.config.workspace : ''
      const listed = workspace === '' ? null : (repos.find((r) => r.path === workspace) ?? null)
      return { node, adapters: adaptersOf(n), workspace, listed, isolation: n.config?.isolation === 'worktree' ? 'worktree' : 'shared' }
    })
}

/** The catalogue's product name, else the table's display name, else the id as received (as Settings, Agents names a card). */
function nameOf(id: string, row: AgentRow | null): RowText['name'] {
  const known = toolName(id)
  return 'key' in known || !row ? known : { raw: row.display }
}

function summaryAdapter(id: string, nodes: string[], report: CapabilityReport | null, settings: AgentSettings | null): SummaryAdapter {
  const reported = report?.tools.find((t) => t.id === id)
  const row = settings?.adapters.find((a) => a.id === id) ?? null
  return { id, name: nameOf(id, row), tool: reported ? settingsTool(reported) : null, row, verification: verificationOf(id), nodes }
}

/** The summary: one entry per distinct adapter, sorted by id as the engine's refusals are, and every Agent node. */
export function runSummary(def: Definition | null, report: CapabilityReport | null, settings: AgentSettings | null, repos: readonly RepositoryEntry[]): RunSummaryModel {
  const nodes = summaryNodes(def, repos)
  const byAdapter = new Map<string, string[]>()
  for (const n of nodes) for (const a of n.adapters) byAdapter.set(a, [...(byAdapter.get(a) ?? []), n.node])
  const ids = [...byAdapter.keys()].sort()
  return { adapters: ids.map((id) => summaryAdapter(id, byAdapter.get(id)!, report, settings)), nodes }
}

/** The version to show: only an available adapter row's version; null otherwise (the status is shown instead). */
export function shownVersion(tool: CapabilityTool | null): string | null {
  return tool && tool.kind === 'agent_adapter' && tool.status === 'available' && tool.version !== '' ? tool.version : null
}
