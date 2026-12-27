import type { CapabilityReport, CapabilityTool } from '../capabilities'
import type { MessageKey } from '../i18n'
import type { AgentChangeResult, AgentRow, AgentSettings, EngineRestartResult } from '../types'
import { agentRows } from './agentOrder'

// Settings, Agents (F2.14 requirements 1 to 6): the pure rules that join main's
// agent settings (`agents.json` and the engine's adapter table, ADR-0062) with
// the engine's capability report (`GET /capabilities`). Nothing here decides
// whether an adapter runs: the status always comes from the engine.

/** One card of the Agents pane: the engine's report row and, for an adapter of the table, its settings. */
export interface AgentLine {
  id: string
  tool?: CapabilityTool
  config?: AgentRow
}

/**
 * The report row as Settings shows it for an adapter of the table. The engine
 * reports an adapter it was started without as the plain agent CLI
 * (`detected_no_adapter` or `missing`, `internal/capability`); for a row the
 * person can configure here that is the engine's `not_configured` adapter row
 * (`no_binary_configured`, or `found_on_path` when the CLI was found).
 */
export function settingsTool(tool: CapabilityTool): CapabilityTool {
  if (tool.kind !== 'agent_cli') return tool
  if (tool.status !== 'detected_no_adapter' && tool.status !== 'missing') return tool
  const reason = tool.status === 'detected_no_adapter' ? 'found_on_path' : 'no_binary_configured'
  return { ...tool, kind: 'agent_adapter', status: 'not_configured', version: '', reason }
}

/**
 * The cards in order: every adapter of the engine's table in the table's order
 * (requirement 1), then the report's other agent rows in the order `agentRows`
 * gives. Without a table (not read, or the read failed) only the report's rows
 * are shown, as before F2.14.
 */
export function agentLines(settings: AgentSettings | null, report: CapabilityReport | null): AgentLine[] {
  const reported = report ? agentRows(report) : []
  const table = settings?.adapters ?? []
  const fromTable = table.map((config) => {
    const tool = reported.find((t) => t.id === config.id)
    return { id: config.id, config, tool: tool && settingsTool(tool) }
  })
  const rest = reported.filter((t) => !table.some((c) => c.id === t.id)).map((tool) => ({ id: tool.id, tool }))
  return [...fromTable, ...rest]
}

/** What a row action tells the person when it did not save. */
export type RowFailure = 'invalid' | 'not_saved' | 'unknown_adapter' | 'not_found'

/** The field a failed change was about, so the notice can name it. */
export type RowAction = 'binary' | 'model' | 'names'

/** What a restart, or a save that tried one, tells the person. `pending` is read from main's view instead. */
export type RestartNotice = 'applied' | 'failed' | 'runs_active' | 'busy' | 'unknown'

/** The outcome of a change: nothing to say (cancelled dialog), a row failure, or a restart notice. */
export type ChangeOutcome = { kind: 'none' } | { kind: 'row'; failure: RowFailure } | { kind: 'saved'; restart: RestartNotice | null }

/** Maps main's change result; a call that threw (null) did not save, as far as the person can tell. */
export function changeOutcome(result: AgentChangeResult | null): ChangeOutcome {
  if (!result) return { kind: 'row', failure: 'not_saved' }
  if (result.ok) return { kind: 'saved', restart: result.applied === 'restarted' ? 'applied' : result.applied === 'failed' ? 'failed' : null }
  if (result.reason === 'cancelled') return { kind: 'none' }
  if (result.reason === 'invalid' || result.reason === 'not_saved' || result.reason === 'not_found') return { kind: 'row', failure: result.reason }
  return { kind: 'row', failure: 'unknown_adapter' }
}

/** Maps main's restart answer; a call that threw is a failed restart. */
export function restartOutcome(result: EngineRestartResult | null): RestartNotice {
  if (!result) return 'failed'
  return result.ok ? 'applied' : result.reason
}

export const RESTART_TEXT: Record<RestartNotice, MessageKey> = {
  applied: 'settings.agents.restart.applied',
  failed: 'settings.agents.restart.failed',
  runs_active: 'settings.agents.restart.runsActive',
  busy: 'settings.agents.restart.busy',
  unknown: 'settings.agents.restart.unknown',
}

export const FAILURE_TEXT: Record<RowAction, Record<RowFailure, MessageKey>> = {
  binary: { invalid: 'settings.agents.invalid.binary', not_saved: 'settings.agents.notSaved', unknown_adapter: 'settings.agents.unknownAdapter', not_found: 'settings.agents.notFound' },
  model: { invalid: 'settings.agents.invalid.model', not_saved: 'settings.agents.notSaved', unknown_adapter: 'settings.agents.unknownAdapter', not_found: 'settings.agents.notFound' },
  names: { invalid: 'settings.agents.invalid.names', not_saved: 'settings.agents.notSaved', unknown_adapter: 'settings.agents.unknownAdapter', not_found: 'settings.agents.notFound' },
}

/** Agents run on Linux and macOS only. */
export const agentsRunOn = (os: string) => os === 'linux' || os === 'darwin'

/**
 * "Connect" (F2.14 requirement 1a, ADR-0088): the engine saw the agent's program on this computer, nothing is
 * chosen for it yet, and agents run on this system.
 */
export function canConnect(line: AgentLine, os: string): boolean {
  return agentsRunOn(os) && line.tool?.reason === 'found_on_path' && line.config?.source === 'none'
}

/**
 * The keys an agent still needs, each entry a list of names of which any one is enough: the provider's names
 * when none of them is set, and every extra name that is not set.
 */
export function missingKeys(row: AgentRow): string[][] {
  const set = new Set(row.env.filter((e) => e.set).map((e) => e.name))
  const providers = row.providerNames ?? []
  const signIn = providers.length > 0 && !providers.some((n) => set.has(n)) ? [providers] : []
  return [...signIn, ...row.extraNames.filter((n) => !set.has(n) && !providers.includes(n)).map((n) => [n])]
}

/** The pane-level notice about the table and the file, most severe first. */
export function tableNotice(settings: AgentSettings): MessageKey | null {
  if (settings.catalogue === 'failed') return 'settings.agents.tableFailed'
  if (settings.catalogue === 'unread') return 'settings.agents.tableUnread'
  return settings.ignored ? 'settings.agents.ignored' : null
}
