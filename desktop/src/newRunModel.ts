import { rowText, statusOf, type CapabilityResult, type CapabilityTool } from './capabilities'
import type { Definition, Op } from './editor/types'
import type { MessageKey } from './i18n'
import type { PreflightState } from './preflight'
import type { Diagnostic, RepositoryEntry, ValidationResult, WorkspaceState } from './types'

// F2.5e: New run with preflight. Pure views of what the engine answered: the
// graph document (its declared inputs, node kinds and the Agent `isolation`
// setting as written in the file), the engine's validation and the capability
// report. Nothing here validates the graph or decides whether a run may start;
// `preflightState` (the engine's status) does that, and the engine checks again
// when the run starts.

/**
 * One declared graph input, shown as one field. `targets` are the nodes it is bound to;
 * `neededBy` are those whose bound input port is declared required, as written in the
 * file. The engine decides what that means for an optional graph input; the field only says so.
 */
export interface InputField {
  name: string
  type: string
  required: boolean
  targets: string[]
  neededBy: string[]
}

function boundPorts(def: Definition, name: string): { node: string; required: boolean }[] {
  return (def.graph_input_bindings ?? [])
    .filter((b) => b.from === `inputs.${name}`)
    .map((b) => {
      const [node = b.to, , port = ''] = b.to.split('.')
      return { node, required: def.nodes[node]?.inputs?.[port]?.required === true }
    })
}

export function inputFields(def: Definition | null): InputField[] {
  if (!def) return []
  return Object.entries(def.inputs ?? {}).map(([name, port]) => {
    const bound = boundPorts(def, name)
    return { name, type: port.type, required: port.required === true, targets: [...new Set(bound.map((b) => b.node))], neededBy: [...new Set(bound.filter((b) => b.required).map((b) => b.node))] }
  })
}

/** The `name=value` lines the run is started with; empty fields are left out. */
export function inputLines(fields: InputField[], values: Readonly<Record<string, string>>): string[] {
  return fields.flatMap((f) => {
    const v = values[f.name] ?? ''
    return v === '' ? [] : [`${f.name}=${v}`]
  })
}

/** Node count and node kinds in file order, as received. */
export function graphShape(def: Definition): { nodes: number; types: string[] } {
  const nodes = Object.values(def.nodes ?? {})
  return { nodes: nodes.length, types: [...new Set(nodes.map((n) => n.type))] }
}

/** Agent nodes and how many of them ask for their own worktree (`config.isolation: worktree`, F3.1). */
export function agentWorkspace(def: Definition | null): { agents: number; isolated: number } {
  const agents = Object.values(def?.nodes ?? {}).filter((n) => n.type === 'agent')
  return { agents: agents.length, isolated: agents.filter((n) => n.config?.isolation === 'worktree').length }
}

export type Tone = 'ok' | 'warn' | 'bad' | 'pending' | 'idle'

/** One preflight row: a glyph tone, a title and a one-line detail (both message keys with parameters, or raw text). */
export interface Check {
  id: 'graph' | 'agent' | 'inputs' | 'workspace' | `count:${string}`
  tone: Tone
  title: MessageKey
  titleParams?: Record<string, string | number>
  detail?: { key: MessageKey; params?: Record<string, string | number> } | { raw: string; mono?: boolean }
}

export interface PreflightFacts {
  chosen: boolean
  validating: boolean
  validation: ValidationResult | null
  /** The validation request itself failed (engine unreachable, grant gone). */
  validationError: string | null
  def: Definition | null
  /** null: not asked (no Agent node); 'loading': asked, no answer yet. */
  capabilities: CapabilityResult | 'loading' | null
  values: Readonly<Record<string, string>>
}

const count = (ds: Diagnostic[], severity: string) => ds.filter((d) => d.severity === severity).length

function graphCheck(f: PreflightFacts): Check {
  if (!f.chosen) return { id: 'graph', tone: 'idle', title: 'newrun.check.graph.none', detail: { key: 'newrun.check.graph.noneDetail' } }
  if (f.validating) return { id: 'graph', tone: 'pending', title: 'newrun.check.graph.checking' }
  if (!f.validation) return { id: 'graph', tone: 'bad', title: 'newrun.check.graph.failed', detail: { raw: f.validationError ?? '' } }
  const params = { errors: count(f.validation.diagnostics, 'error'), warnings: count(f.validation.diagnostics, 'warning') }
  if (f.validation.status !== 'valid') return { id: 'graph', tone: 'bad', title: 'newrun.check.graph.invalid', detail: { key: 'newrun.check.graph.counts', params } }
  return { id: 'graph', tone: 'ok', title: 'newrun.check.graph.valid', detail: { key: 'newrun.check.graph.counts', params } }
}

function agentCheck(caps: PreflightFacts['capabilities']): Check {
  if (caps === 'loading' || caps === null) return { id: 'agent', tone: 'pending', title: 'newrun.check.codex.checking' }
  if (caps.kind !== 'ok') return { id: 'agent', tone: 'warn', title: 'newrun.check.codex.unknown', detail: { key: 'newrun.check.codex.unknownDetail' } }
  const codex: CapabilityTool | undefined = statusOf(caps.report, 'codex')
  if (codex?.status === 'available') return { id: 'agent', tone: 'ok', title: 'newrun.check.codex.found', detail: codex.version ? { raw: `codex ${codex.version}`, mono: true } : undefined }
  if (!codex) return { id: 'agent', tone: 'warn', title: 'newrun.check.codex.notReady', detail: { key: 'cap.meaning.unknown' } }
  return { id: 'agent', tone: 'warn', title: 'newrun.check.codex.notReady', detail: { key: rowText(codex).meaning } }
}

function inputsCheck(def: Definition, values: PreflightFacts['values']): Check | null {
  const required = inputFields(def).filter((i) => i.required)
  if (required.length === 0) return null
  const filled = required.filter((i) => (values[i.name] ?? '') !== '').length
  const detail = { key: 'newrun.check.inputs.count' as const, params: { filled, required: required.length } }
  if (filled === required.length) return { id: 'inputs', tone: 'ok', title: 'newrun.check.inputs.filled', detail }
  return { id: 'inputs', tone: 'warn', title: 'newrun.check.inputs.missing', titleParams: { count: required.length - filled }, detail }
}

// Shown once the engine accepts the graph. Validation does not check isolation: whether
// `isolation: worktree` applies (a loop Agent node listed in `units`, no uncommitted changes to tracked files; F3.1 requirements 2 and 6) is decided only
// when the run starts. So a worktree request is shown as asked for (neutral), never as a
// passed check; the renderer does not judge it.
function workspaceCheck(def: Definition, valid: boolean): Check | null {
  const { agents, isolated } = agentWorkspace(def)
  if (agents === 0 || !valid) return null
  if (isolated === agents) return { id: 'workspace', tone: 'idle', title: 'newrun.check.ws.worktree', detail: { key: 'newrun.check.ws.worktreeDetail' } }
  return { id: 'workspace', tone: 'warn', title: 'newrun.check.ws.shared', detail: { key: 'newrun.check.ws.sharedDetail' } }
}

const UNKNOWN_REASONS = new Map<string, MessageKey>(Object.entries({
  invalid_workspace: 'newrun.check.count.reason.invalid_workspace',
  missing: 'newrun.check.count.reason.missing',
  not_a_repository: 'newrun.check.count.reason.not_a_repository',
  git_unavailable: 'newrun.check.count.reason.git_unavailable',
  timeout: 'newrun.check.count.reason.timeout',
  filter_driver: 'newrun.check.count.reason.filter_driver',
  too_large: 'newrun.check.count.reason.too_large',
  git_failed: 'newrun.check.count.reason.git_failed',
} satisfies Record<string, MessageKey>))

const isCount = (n: unknown): n is number => typeof n === 'number' && Number.isInteger(n) && n >= 0

function countRow(node: string, s: WorkspaceState | undefined): Check | null {
  if (!s) return null
  const id = `count:${node}` as const
  const titleParams = { node }
  if (s.status === 'counted' && isCount(s.modified) && isCount(s.untracked)) {
    if (s.modified === 0 && s.untracked === 0) return { id, tone: 'idle', title: 'newrun.check.count.clean', titleParams }
    return { id, tone: 'warn', title: 'newrun.check.count.counted', titleParams: { node, modified: s.modified, untracked: s.untracked } }
  }
  // Unknown is never shown as a number; a state or reason this version does not know is shown as unknown too.
  const reason = s.status === 'unknown' ? UNKNOWN_REASONS.get(s.reason) : undefined
  return { id, tone: 'idle', title: 'newrun.check.count.unknown', titleParams, detail: { key: reason ?? 'newrun.check.count.reason.other' } }
}

/** One row per node the engine reports a working-tree state for (advisory, never blocks a run, ADR-0073); nothing when absent. */
export function workspaceCountChecks(validation: PreflightFacts['validation']): Check[] {
  if (!validation) return []
  return Object.entries(validation.node_info ?? {}).flatMap(([node, info]) => countRow(node, info?.workspace_state) ?? [])
}

/** The preflight rows, in the artboard's order: graph, agent CLI, inputs, workspace, uncommitted-file counts. */
export function preflightChecks(f: PreflightFacts): Check[] {
  const graph = graphCheck(f)
  if (!f.chosen || f.validating) return [graph]
  // Accepted by the engine, but its document could not be read: the inputs, node kinds and Agent rows are unknown, never "fine".
  if (!f.def) return f.validation?.status === 'valid' ? [graph, { id: 'inputs', tone: 'warn', title: 'newrun.check.inputs.unreadable', detail: { key: 'newrun.check.inputs.unreadableDetail' } }] : [graph]
  const agents = agentWorkspace(f.def).agents > 0
  return [graph, agents ? agentCheck(f.capabilities) : null, inputsCheck(f.def, f.values), workspaceCheck(f.def, f.validation?.status === 'valid')].filter((c): c is Check => c !== null).concat(f.validation?.status === 'valid' ? workspaceCountChecks(f.validation) : [])
}

/** Three separate groups: rows that passed, warnings (rows and engine warnings) and rows that failed. Neutral and pending rows count in none. */
export function tally(checks: Check[], diagnostics: Diagnostic[]): { passed: number; warnings: number; failed: number } {
  return {
    passed: checks.filter((c) => c.tone === 'ok').length,
    warnings: checks.filter((c) => c.tone === 'warn').length + count(diagnostics, 'warning'),
    failed: checks.filter((c) => c.tone === 'bad').length,
  }
}

/** The large line under "Preflight". */
export function headline(state: PreflightState, f: Pick<PreflightFacts, 'chosen' | 'validating' | 'validation'>, warnings: number, errors: number): { key: MessageKey; params?: Record<string, number> } {
  if (!f.chosen) return { key: 'newrun.head.choose' }
  if (f.validating) return { key: 'newrun.head.checking' }
  if (!f.validation) return { key: 'newrun.head.unchecked' }
  if (state === 'blocked') return errors > 0 ? { key: 'newrun.head.blockedBy', params: { count: errors } } : { key: 'newrun.head.blocked' }
  return warnings > 0 ? { key: 'newrun.head.warnings', params: { count: warnings } } : { key: 'newrun.head.ready' }
}

// F2.13 slice D3: the Agent workspace of each node against the repository list, and the
// one-line changes a person has picked but not saved. Pure: nothing here reads or writes a
// file. A workspace is compared with a listed canonical root by exact string equality; the
// renderer never normalises or derives a path.

/** One Agent node: its `workspace` string as written ('' when empty or not a string) and the listed entry whose root equals it. */
export interface AgentRepoRow {
  node: string
  workspace: string
  listed: RepositoryEntry | null
}

export function agentRepoRows(def: Definition | null, repos: readonly RepositoryEntry[]): AgentRepoRow[] {
  return Object.entries(def?.nodes ?? {})
    .filter(([, n]) => n.type === 'agent')
    .map(([node, n]) => {
      const workspace = typeof n.config?.workspace === 'string' ? n.config.workspace : ''
      return { node, workspace, listed: workspace === '' ? null : (repos.find((r) => r.path === workspace) ?? null) }
    })
}

/** A pending change: `nodes.<node>.config.workspace` from `from` to the canonical root `to`. */
export interface PendingChange {
  node: string
  from: string
  to: string
}

/** The pending picks that still apply to the document, in node order. A pick for a node that is gone, or already equal, is dropped. */
export function pendingChanges(rows: readonly AgentRepoRow[], pending: Readonly<Record<string, string>>): PendingChange[] {
  return rows.flatMap((r) => {
    const to = pending[r.node]
    return to === undefined || to === r.workspace ? [] : [{ node: r.node, from: r.workspace, to }]
  })
}

/** Exactly one `set_config` per pending node. */
export const pendingOps = (changes: readonly PendingChange[]): Op[] => changes.map((c) => ({ op: 'set_config', node: c.node, path: ['workspace'], value: c.to }))

/** Keeps the picks that still change an Agent node of the document: a node that is gone, or whose workspace already equals the pick, drops it. */
export function prunePending(def: Definition | null, pending: Readonly<Record<string, string>>): Record<string, string> {
  const current = new Map(agentRepoRows(def, []).map((r) => [r.node, r.workspace]))
  return Object.fromEntries(Object.entries(pending).filter(([node, to]) => current.has(node) && current.get(node) !== to))
}

/** The one question behind both "Run is disabled" and the pending block: does any pick still change the document? */
export const hasPending = (def: Definition | null, pending: Readonly<Record<string, string>>): boolean => pendingChanges(agentRepoRows(def, []), pending).length > 0

/**
 * F2.14 requirement 9: the Agent nodes whose `workspace` is empty or not a listed root, in node
 * order. Each one blocks Start on New run. Until the list has been read once (`null`) no node
 * can be matched, so every Agent node is returned. The engine checks every start again (9a).
 */
export const unlistedAgentNodes = (def: Definition | null, repos: readonly RepositoryEntry[] | null): string[] =>
  agentRepoRows(def, repos ?? [])
    .filter((r) => r.listed === null)
    .map((r) => r.node)
