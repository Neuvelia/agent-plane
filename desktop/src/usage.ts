import type { NodeView, RunView } from './reducer'
import type { GraphSummary } from './types'

// Token usage and cost as usage_recorded events state them (ADR-0107, F3.10a).
// This is the one place the desktop adds them up, by the same rules as the CLI
// (internal/app/usage): unknown stays undefined, never 0; a total that leaves
// out an unknown call is incomplete; costs are added as decimals and only
// within one node.

/** What one Agent call recorded; an absent member is unknown. */
export interface CallUsage {
  inputTokens?: number
  outputTokens?: number
  cost?: string
  currency?: string
}

export interface TokenTotal {
  /** Absent when no call recorded the count. */
  total?: number
  incomplete: boolean
}

export interface CostTotal {
  /** A plain decimal; absent when no call recorded a cost or the costs are not added. */
  total?: string
  currency?: string
  /** The record does not prove one adapter, node run and currency. */
  notAdded: boolean
  incomplete: boolean
}

/** One Agent call: an attempt of a loop, or a node run without a loop. */
export interface UsageCall {
  key: string
  nodeRunId: string
  /** Attempt number; absent outside a loop. */
  number?: number
  /** A call of a node run that a resume replaced. */
  earlier: boolean
  usage: CallUsage
  /** The tier's adapter; absent without tiers. */
  adapter?: string
}

export interface NodeUsage {
  calls: UsageCall[]
  input: TokenTotal
  output: TokenTotal
  cost: CostTotal
}

export type RunUsage = { kind: 'unknown' } | { kind: 'notApplicable' } | { kind: 'tokens'; input: TokenTotal; output: TokenTotal }

const MAX_TOKENS = 2 ** 40
const MAX_COST_BYTES = 32
const MAX_COST = 1e9

const tokens = (v: unknown): number | undefined => (typeof v === 'number' && Number.isInteger(v) && v >= 0 && v <= MAX_TOKENS ? v : undefined)

/** Reads a usage_recorded payload; a member outside the event's bounds is unknown. */
export function readUsage(p: Record<string, unknown>): CallUsage {
  const raw = p.provider_cost
  const cost = typeof raw === 'string' && raw.length <= MAX_COST_BYTES && /^\d+(\.\d+)?$/.test(raw) && Number(raw) <= MAX_COST ? raw : undefined
  const currency = cost !== undefined && typeof p.currency === 'string' && /^[A-Za-z]{3,8}$/.test(p.currency) ? p.currency : undefined
  return { inputTokens: tokens(p.input_tokens), outputTokens: tokens(p.output_tokens), cost, currency }
}

/** Whether a call recorded any number; without one there is nothing to show for it. */
export function reported(usage: CallUsage | undefined): usage is CallUsage {
  return usage?.inputTokens !== undefined || usage?.outputTokens !== undefined || usage?.cost !== undefined
}

function sumTokens(calls: readonly UsageCall[], of: (u: CallUsage) => number | undefined, partial: boolean): TokenTotal {
  const known = calls.flatMap((c) => of(c.usage) ?? [])
  return { total: known.length > 0 ? known.reduce((a, b) => a + b, 0) : undefined, incomplete: partial || known.length < calls.length }
}

/** Adds plain non-negative decimals exactly, as integers of the longest fraction. */
export function addDecimals(amounts: readonly string[]): string {
  const parts = amounts.map((a) => a.split('.'))
  const scale = Math.max(0, ...parts.map(([, fraction = '']) => fraction.length))
  const sum = parts.reduce((total, [whole, fraction = '']) => total + BigInt(whole + fraction.padEnd(scale, '0')), BigInt(0))
  const digits = sum.toString().padStart(scale + 1, '0')
  return scale === 0 ? digits : `${digits.slice(0, -scale)}.${digits.slice(-scale)}`
}

function sumCost(calls: readonly UsageCall[], partial: boolean): CostTotal {
  const priced = calls.filter((c) => c.usage.cost !== undefined)
  const cost: CostTotal = { notAdded: false, incomplete: partial || priced.length < calls.length }
  const first = priced[0]
  if (!first) return cost
  // One call needs no proof; more need one node run, one tier adapter and one currency code.
  const currency = first.usage.currency?.toUpperCase()
  const addable = priced.every((c) => currency !== undefined && c.usage.currency?.toUpperCase() === currency && c.nodeRunId === first.nodeRunId && c.adapter === first.adapter)
  if (priced.length > 1 && !addable) return { ...cost, notAdded: true }
  return { ...cost, total: addDecimals(priced.map((c) => c.usage.cost!)), currency }
}

/** The calls of an Agent node. `loop` says that the graph gives it attempts. */
function callsOf(node: NodeView, loop: boolean): UsageCall[] {
  if (loop) {
    const last = node.nodeRuns?.at(-1)?.id
    return node.attempts.map((a) => ({
      key: a.id,
      nodeRunId: a.nodeRunId ?? '',
      number: a.number,
      earlier: last !== undefined && a.nodeRunId !== last,
      usage: a.usage ?? {},
      adapter: a.tier?.adapter,
    }))
  }
  const runs = node.nodeRuns ?? []
  return runs.map((r, i) => ({ key: r.id, nodeRunId: r.id, earlier: i < runs.length - 1, usage: r.usage ?? {} }))
}

/** The calls that recorded usage, for a node whose graph is not known. */
function recordedCalls(node: NodeView): UsageCall[] {
  return [...callsOf(node, true), ...callsOf(node, false)].filter((c) => reported(c.usage))
}

function totals(calls: UsageCall[], partial: boolean): NodeUsage {
  return { calls, input: sumTokens(calls, (u) => u.inputTokens, partial), output: sumTokens(calls, (u) => u.outputTokens, partial), cost: sumCost(calls, partial) }
}

// A summary without nodes is that of a graph snapshot the engine could not read.
const readable = (graph: GraphSummary) => graph.nodes.length > 0

function callsIn(node: NodeView, graph: GraphSummary): UsageCall[] {
  if (!readable(graph)) return recordedCalls(node)
  const spec = graph.nodes.find((n) => n.id === node.id)
  return spec?.type === 'agent' ? callsOf(node, spec.max_attempts !== undefined) : []
}

/** The usage of one node; undefined when it made no Agent call or the graph is not there yet. */
export function nodeUsage(node: NodeView, graph: GraphSummary | null): NodeUsage | undefined {
  if (!graph) return undefined
  const calls = callsIn(node, graph)
  return calls.length > 0 ? totals(calls, !readable(graph)) : undefined
}

/** The tokens of a whole run. There is no run cost: costs of different nodes are not added. */
export function runUsage(run: RunView, graph: GraphSummary | null): RunUsage {
  if (!graph) return { kind: 'unknown' }
  if (readable(graph) && !graph.nodes.some((n) => n.type === 'agent')) return { kind: 'notApplicable' }
  const calls = Object.values(run.nodes).flatMap((n) => callsIn(n, graph))
  if (calls.length === 0) return { kind: 'unknown' }
  const { input, output } = totals(calls, !readable(graph))
  return { kind: 'tokens', input, output }
}
